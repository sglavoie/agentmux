package overseer

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/cli"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/overseerpolicy"
	"github.com/sglavoie/agentmux/internal/transcript"
	"github.com/spf13/cobra"
)

func writeHistory(cmd *cobra.Command, jsonOutput bool, data historyData) error {
	if jsonOutput {
		if err := cli.WriteJSON(cmd, data); err != nil {
			return err
		}
	} else {
		writeHistoryText(cmd, data)
	}
	if !data.Allowed {
		// The answer is complete and already written; the nonzero status is there
		// so a caller that branches on the exit status alone fails closed.
		return &cli.ExitError{Code: 1, Err: errors.New(data.Summary), Quiet: true}
	}
	return nil
}

// planScopedAuthorizer answers the per-conversation question. It holds the
// configuration seam rather than an evaluator, and it decides every conversation
// against configuration read at the moment it is asked.
type planScopedAuthorizer struct {
	// load is the configuration seam. It is called again for every conversation
	// that reaches the policy question, which is what makes an answer here the
	// operator's current answer rather than the one this invocation opened with.
	load func() (*config.Config, error)
	plan string
	// repositories is the plan's whole participating set, re-decided in full
	// before every content open. Authorization is per plan, so a conversation is
	// admitted under the plan's permission and not its own directory's.
	repositories []overseerpolicy.Repository
	// scope is the resolved directory of every repository the plan was
	// authorized for when the request opened. A conversation outside all of them
	// was not asked about. It is only ever a pre-filter: it narrows which
	// conversations reach the policy question and can never admit one, so
	// holding it across the request cannot outlive a withdrawn opt-in.
	scope []string
	// halt latches the first loss of authorization observed inside the request.
	halt *historyHalt
}

// historyHalt is authorization stopping partway through a request: either the
// plan's enrollment no longer holds, or configuration can no longer be read.
//
// It latches. Once set, no further conversation is opened and configuration is
// not read again, so an opt-in that flickers back cannot re-open a request that
// has already been stopped, and a caller cannot be handed evidence from both
// sides of a withdrawal.
type historyHalt struct {
	// reason is the vocabulary the remaining conversations are refused under.
	reason  string
	summary string
	// decision is the refusing decision, present only for a withdrawal.
	decision overseerpolicy.Decision
	// fingerprint is the configuration the withdrawal was observed against.
	fingerprint string
	// err is the configuration failure, present only when configuration could
	// not be read again.
	err error
}

func (a *planScopedAuthorizer) Authorize(directory string) transcript.Admission {
	if a.halt != nil {
		return transcript.Admission{Reason: a.halt.reason, Detail: a.halt.summary}
	}
	resolved, err := resolveDirectory(directory)
	if err != nil {
		return transcript.Admission{Reason: reasonDirectoryUnresolved, Detail: err.Error()}
	}
	// Scope is checked before authorization on purpose. A conversation belonging
	// to some other project is refused as out of scope without the enrollment of
	// that project ever being consulted, so the answer cannot be read as a probe
	// for whether an unrelated directory is opted in.
	if !withinScope(resolved, a.scope) {
		return transcript.Admission{Reason: reasonOutOfScope}
	}
	evaluator, ok := a.currentPolicy()
	if !ok {
		return transcript.Admission{Reason: a.halt.reason, Detail: a.halt.summary}
	}
	decision := evaluator.Evaluate(overseerpolicy.Request{
		Repositories: []overseerpolicy.Repository{{Path: directory}},
	})
	if !decision.Allowed {
		detail := ""
		if denials := decision.Denials(); len(denials) > 0 {
			detail = denials[0].Detail
		}
		return transcript.Admission{Reason: string(decision.Reason), Detail: detail}
	}
	return transcript.Admission{
		Allowed:  true,
		Reason:   string(overseerpolicy.ReasonAllowed),
		Projects: declaredProjects(decision),
	}
}

// currentPolicy rebuilds authorization from the configuration that exists now
// and re-decides the plan's whole participating repository set.
//
// This is the difference between a request that was authorized once and one that
// stays authorized. The evaluator the invocation opened with is a snapshot of
// the declarations as they read before the corpus was walked; replaying it would
// mean an operator who withdraws a project while a request is in flight has
// withdrawn it only for the next request, which is exactly the guarantee this
// surface makes and would not be keeping.
//
// A refusal or an unreadable configuration halts the request rather than
// refusing one conversation, because neither is a statement about the
// conversation in hand: one says the plan may no longer be read for at all, and
// the other says nobody can currently say whether it may.
func (a *planScopedAuthorizer) currentPolicy() (*overseerpolicy.Evaluator, bool) {
	cfg, err := a.load()
	if err != nil {
		a.halt = &historyHalt{
			reason:  reasonPolicyUnavailable,
			summary: fmt.Sprintf("configuration could not be read during the request: %v", err),
			err:     err,
		}
		return nil, false
	}
	evaluator := overseerpolicy.New(cfg.Projects)
	decision := evaluator.Evaluate(overseerpolicy.Request{Plan: a.plan, Repositories: a.repositories})
	if !decision.Allowed {
		a.halt = &historyHalt{
			reason:      reasonPolicyWithdrawn,
			summary:     decision.Summary(),
			decision:    decision,
			fingerprint: evaluator.Fingerprint(),
		}
		return nil, false
	}
	return evaluator, true
}

// authorizedScope collects the resolved directory of every permitted repository.
// The resolved form is what containment is tested against, so a symlinked plan
// checkout and the real directory a harness recorded compare equal.
func authorizedScope(decision overseerpolicy.Decision) []string {
	scope := make([]string, 0, len(decision.Repositories))
	for _, repository := range decision.Repositories {
		if !repository.Allowed || repository.ResolvedPath == "" {
			continue
		}
		scope = append(scope, repository.ResolvedPath)
	}
	return scope
}

// declaredProjects names the projects the conversation's directory was
// identified as participating in, in configuration order and without
// duplicates. Only an admitted conversation carries them.
func declaredProjects(decision overseerpolicy.Decision) []string {
	var projects []string
	seen := make(map[string]struct{})
	for _, repository := range decision.Repositories {
		for _, declaration := range repository.Declarations {
			title := strings.TrimSpace(declaration.Title)
			if title == "" {
				continue
			}
			if _, duplicate := seen[title]; duplicate {
				continue
			}
			seen[title] = struct{}{}
			projects = append(projects, title)
		}
	}
	return projects
}

// resolveDirectory canonicalizes a working directory the same way the policy
// evaluator canonicalizes a repository path, so the two agree about what one
// directory is.
func resolveDirectory(directory string) (string, error) {
	directory = strings.TrimSpace(directory)
	if directory == "" {
		return "", errors.New("empty working directory")
	}
	expanded := config.ExpandTilde(directory)
	absolute, err := filepath.Abs(expanded)
	if err != nil {
		return "", err
	}
	evaluated, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		// A transcript can outlive the directory it worked in. That is not an
		// error to report to the operator, but it is also not a directory that
		// can be shown to be outside an exclusion, so it fails closed.
		return "", err
	}
	return filepath.Clean(evaluated), nil
}

// withinScope reports whether a resolved directory is one of the scope
// directories or lies beneath one. Comparison is on path boundaries, so
// `/srv/api-internal` is not inside `/srv/api`.
func withinScope(directory string, scope []string) bool {
	for _, root := range scope {
		if directory == root {
			return true
		}
		if strings.HasPrefix(directory, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func normalizeHarnesses(values []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func parseSince(text string) (time.Time, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339, text)
	if err != nil {
		return time.Time{}, fmt.Errorf("--since %q is not an RFC 3339 timestamp", text)
	}
	return parsed, nil
}

// historyRequestDigest names the question this answer belongs to. It binds the
// bounds as well as the plan and the repository set, because an answer taken
// under a 10-message bound is not evidence for a request that asked for 200.
func historyRequestDigest(plan string, repositories []overseerpolicy.Repository, harnesses []string, since time.Time, limits transcript.HistoryLimits, fingerprint string) string {
	sum := sha256.New()
	writeDigestField(sum, historyDigestDomain)
	writeDigestField(sum, historyContractName)
	writeDigestField(sum, strconv.Itoa(historyContractVersion))
	writeDigestField(sum, historyAccess)
	writeDigestField(sum, plan)
	writeDigestField(sum, fingerprint)
	writeDigestField(sum, strconv.Itoa(limits.Conversations))
	writeDigestField(sum, strconv.Itoa(limits.Messages))
	writeDigestField(sum, strconv.Itoa(limits.ExcerptChars))
	sinceField := ""
	if !since.IsZero() {
		sinceField = since.UTC().Format(time.RFC3339)
	}
	writeDigestField(sum, sinceField)
	writeDigestField(sum, strconv.Itoa(len(harnesses)))
	for _, harnessName := range harnesses {
		writeDigestField(sum, harnessName)
	}
	writeDigestField(sum, strconv.Itoa(len(repositories)))
	for _, repository := range repositories {
		writeDigestField(sum, repository.Alias)
		writeDigestField(sum, repository.Path)
	}
	return "sha256:" + hex.EncodeToString(sum.Sum(nil))
}
