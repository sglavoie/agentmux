package actions

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/runtimesession"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/internal/transcript"
	"github.com/sglavoie/agentmux/internal/worktree"
)

func reopenWorktree(ctx context.Context, deps Dependencies, request Request) (Result, error) {
	entry, err := resolveWorktree(ctx, deps, request, WorktreeReopen)
	if err != nil {
		return Result{}, err
	}
	if !entry.Exists {
		return Result{}, &Error{Code: "metadata_invalid", Action: WorktreeReopen, Message: "worktree checkout is missing"}
	}
	if _, err := deps.launchRuntime(WorktreeReopen); err != nil {
		return Result{}, err
	}
	project, ok := configuredWorktreeProject(deps.Config, entry)
	if !ok {
		return Result{}, &Error{Code: "not_found", Action: WorktreeReopen, Message: "worktree does not match a configured project"}
	}

	liveProbe := deps.LiveSessions
	if liveProbe == nil {
		liveProbe = func(cfg *config.Config) ([]session.RunningSession, error) {
			if deps.Tmux == nil {
				return nil, fmt.Errorf("tmux server is unavailable")
			}
			panes, err := deps.Tmux.Discover()
			if err != nil {
				return nil, err
			}
			return session.RunningSessionsFromPanes(runtimesession.BackendTmux, panes, cfg), nil
		}
	}
	running, err := liveProbe(deps.Config)
	if err != nil {
		return Result{}, &Error{Code: "probe_unavailable", Action: WorktreeReopen, Message: fmt.Sprintf("checking live sessions: %v", err)}
	}
	matches := make([]session.RunningSession, 0)
	for _, candidate := range running {
		if pathAtOrBelow(entry.Path, candidate.Directory) {
			matches = append(matches, candidate)
		}
	}
	sortLiveSessions(matches)
	requestedSession := strings.TrimSpace(request.Parameters["session"])
	if requestedSession != "" {
		for _, candidate := range matches {
			if liveSessionView(candidate).ID == requestedSession {
				return focusWorktreeSession(candidate)
			}
		}
		return Result{}, &Error{Code: "not_found", Action: WorktreeReopen, Message: fmt.Sprintf("live-session candidate %q was not found", requestedSession), Candidates: liveSessionCandidates(matches)}
	}
	if len(matches) == 1 {
		return focusWorktreeSession(matches[0])
	}
	if len(matches) > 1 {
		return Result{}, &Error{Code: "ambiguous_live_sessions", Action: WorktreeReopen, Message: "multiple live sessions are inside this worktree", Candidates: liveSessionCandidates(matches)}
	}

	indexLoader := deps.TranscriptIndex
	if indexLoader == nil {
		indexLoader = transcript.LoadIndex
	}
	idx, loadWarning := indexLoader()
	if idx == nil {
		if loadWarning == nil {
			loadWarning = errors.New("transcript index loader returned no index")
		}
		return Result{}, &Error{Code: "probe_unavailable", Action: WorktreeReopen, Message: loadWarning.Error()}
	}
	refreshWarning := idx.Refresh(deps.Config, deps.Readers)
	warnings := warningStrings(loadWarning, refreshWarning)
	conversations := make([]transcript.SessionMeta, 0)
	for _, meta := range idx.List(transcript.ListFilter{}) {
		if pathAtOrBelow(entry.Path, meta.CWD) {
			conversations = append(conversations, meta)
		}
	}
	sort.Slice(conversations, func(i, j int) bool { return newerTranscript(conversations[i], conversations[j]) })
	if len(conversations) > 0 {
		return resumeWorktreeConversation(deps, entry, project, conversations[0], warnings)
	}
	return launchFreshWorktree(deps, entry, project, strings.TrimSpace(request.Parameters["profile"]), warnings)
}

// DataContinuationAttach is the continuation a reopen reports when the live
// session runs on a backend with no view of its own: nothing was focused, and
// the caller shows the session by attaching a terminal to it.
const DataContinuationAttach = "attach"

func focusWorktreeSession(running session.RunningSession) (Result, error) {
	data := map[string]any{"continuation": DataContinuationAttach, "session": liveSessionView(running), "backend": string(running.BackendKind())}
	if running.RuntimeSessionID != "" {
		data["runtime_session_id"] = string(running.RuntimeSessionID)
	}
	return Result{Message: "live worktree session is running; attach to view it", Data: data}, nil
}

func resumeWorktreeConversation(deps Dependencies, entry worktree.Entry, project config.Session, meta transcript.SessionMeta, warnings []string) (Result, error) {
	identity, err := conversationIdentity(meta, WorktreeReopen)
	if err != nil {
		return Result{}, err
	}
	if err := validateIndexedSource(meta, identity, deps.Readers); err != nil {
		return Result{}, &Error{Code: "probe_unavailable", Action: WorktreeReopen, Message: err.Error()}
	}
	profile := strings.TrimSpace(meta.DisplayProfile())
	account, ok := accountByName(deps.Config, profile)
	if !ok || !strings.EqualFold(account.EffectiveHarness(), identity.Harness) {
		return Result{}, profileRequiredError("the indexed conversation's profile is no longer usable")
	}
	project.Directory = entry.Path
	project.Profile, project.Account = account.Name, account.Name
	rt, err := deps.launchRuntime(WorktreeReopen)
	if err != nil {
		return Result{}, err
	}
	launched, err := session.LaunchContinuityOn(rt, project, account, deps.Config, harness.InvocationResume, identity.SessionID, "")
	if err != nil {
		return Result{}, &Error{Code: "launch_failed", Action: WorktreeReopen, Message: err.Error()}
	}
	return Result{Changed: true, Message: "resumed newest worktree conversation", Data: deps.launchData(map[string]any{
		"continuation": "resumed", "harness": identity.Harness, "session_id": identity.SessionID,
		"warnings": warnings,
	}, launched)}, nil
}

func launchFreshWorktree(deps Dependencies, entry worktree.Entry, project config.Session, replacement string, warnings []string) (Result, error) {
	explicitReplacement := replacement != ""
	profile := replacement
	if profile == "" {
		profile = strings.TrimSpace(entry.Profile)
	}
	if profile == "" {
		profile = project.EffectiveProfile()
	}
	account, ok := accountByName(deps.Config, profile)
	if !ok {
		return Result{}, profileRequiredError("the recorded worktree profile is no longer configured")
	}
	if !explicitReplacement && entry.Harness != "" && !strings.EqualFold(account.EffectiveHarness(), entry.Harness) {
		return Result{}, profileRequiredError(fmt.Sprintf("profile %q now uses %q instead of %q", account.Name, account.EffectiveHarness(), entry.Harness))
	}
	project.Directory = entry.Path
	project.Profile, project.Account = account.Name, account.Name
	rt, err := deps.launchRuntime(WorktreeReopen)
	if err != nil {
		return Result{}, err
	}
	launched, err := session.LaunchOn(rt, project, account, deps.Config, session.LaunchPolicyAlwaysNewInstance)
	if err != nil {
		return Result{}, &Error{Code: "launch_failed", Action: WorktreeReopen, Message: err.Error()}
	}
	return Result{Changed: true, Message: "launched fresh worktree session", Data: deps.launchData(map[string]any{
		"continuation": "fresh", "profile": account.Name, "harness": account.EffectiveHarness(), "warnings": warnings,
	}, launched)}, nil
}

func profileRequiredError(message string) error {
	return &Error{Code: "profile_required", Action: WorktreeReopen, Message: message, MissingParameters: []ParameterSchema{{Name: "profile", Type: "string", Description: "replacement configured profile", Required: true}}}
}

func configuredWorktreeProject(cfg *config.Config, entry worktree.Entry) (config.Session, bool) {
	if cfg == nil {
		return config.Session{}, false
	}
	projects := cfg.Projects
	if len(projects) == 0 {
		projects = cfg.Sessions
	}
	type scored struct {
		project config.Session
		score   int
	}
	var matches []scored
	for _, project := range projects {
		directory := canonicalComparablePath(config.ExpandTilde(project.Directory))
		score := 0
		if entry.SourceRoot != "" && directory == canonicalComparablePath(entry.SourceRoot) {
			score += 2
		}
		if entry.ProjectLabel != "" && project.Title == entry.ProjectLabel {
			score++
		}
		if score > 0 {
			matches = append(matches, scored{project: project, score: score})
		}
	}
	if len(matches) == 0 {
		return config.Session{}, false
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].score > matches[j].score })
	if len(matches) > 1 && matches[0].score == matches[1].score {
		return config.Session{}, false
	}
	return matches[0].project, true
}

func newerTranscript(left, right transcript.SessionMeta) bool {
	if !left.LastAt.Equal(right.LastAt) {
		return left.LastAt.After(right.LastAt)
	}
	if !left.StartedAt.Equal(right.StartedAt) {
		return left.StartedAt.After(right.StartedAt)
	}
	if left.Harness != right.Harness {
		return left.Harness < right.Harness
	}
	return left.ID < right.ID
}
