package overseerpolicy

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/projectresolve"
)

func TestEvaluateRefusesMissingPath(t *testing.T) {
	t.Parallel()

	repo := abs("repos", "app")
	decision := evaluate(t,
		[]config.Session{{Title: "App", Directory: repo, Profile: "work", ASLOverseer: boolPtr(true)}},
		resolving(repoDir(repo, repo)),
		requestFor(filepath.Join(repo, "gone")),
	)
	assertDenied(t, decision, ReasonPathUnresolved)
	if decision.Repositories[0].ResolvedPath != "" {
		t.Error("an unresolved path reported a resolved path")
	}
	if decision.Repositories[0].Detail == "" {
		t.Error("an unresolved path reported no detail")
	}
}

func TestEvaluateRefusesFailedGitIdentityResolution(t *testing.T) {
	t.Parallel()

	repo := abs("repos", "app")
	unknown := abs("worktrees", "app-security")
	// The probe failed, so this directory cannot be shown to be outside the
	// declined repository — it could be a linked worktree of it. Consent for
	// some other project in the config does not answer the question.
	decision := evaluate(t,
		[]config.Session{
			{Title: "App", Directory: repo, Profile: "work", ASLOverseer: boolPtr(false)},
			{Title: "Elsewhere", Directory: abs("repos", "elsewhere"), Profile: "work", ASLOverseer: boolPtr(true)},
		},
		resolving(repoDir(repo, repo)).failing(unknown,
			fmt.Errorf("%w: %s: git rev-parse timed out after 2s", projectresolve.ErrIdentityUnresolved, unknown)),
		requestFor(unknown),
	)
	assertDenied(t, decision, ReasonIdentityUnresolved)
}

func TestEvaluateRefusesUnknownResolverFailures(t *testing.T) {
	t.Parallel()

	repo := abs("repos", "app")
	// An error the resolver did not classify is still a refusal, and lands on
	// the identity side rather than being mistaken for a merely absent path.
	decision := evaluate(t,
		[]config.Session{{Title: "App", Directory: repo, Profile: "work", ASLOverseer: boolPtr(true)}},
		resolving(repoDir(repo, repo)).failing(repo, errors.New("resolver exploded")),
		requestFor(repo),
	)
	assertDenied(t, decision, ReasonIdentityUnresolved)
}

func TestEvaluateAllowsAPlainDirectoryProject(t *testing.T) {
	t.Parallel()

	notes := abs("notes")
	decision := evaluate(t,
		[]config.Session{{Title: "Notes", Directory: notes, Profile: "claude", ASLOverseer: boolPtr(true)}},
		resolving(plainDir(filepath.Join(notes, "inbox"))),
		requestFor(filepath.Join(notes, "inbox")),
	)
	assertAllowed(t, decision)
}

func TestEvaluateWholePlanIsRefusedWhenOneRepositoryIsExcluded(t *testing.T) {
	t.Parallel()

	permitted := abs("repos", "app")
	excluded := abs("repos", "secrets")
	decision := evaluate(t,
		[]config.Session{
			{Title: "App", Directory: permitted, Profile: "work", ASLOverseer: boolPtr(true)},
			{Title: "Secrets", Directory: excluded, Profile: "work", ASLOverseer: boolPtr(false)},
		},
		resolving(repoDir(permitted, permitted), repoDir(excluded, excluded)),
		requestFor(permitted, excluded),
	)
	assertDenied(t, decision, ReasonDeclined)
	// Every repository is still evaluated, so an operator sees which one is
	// permitted and which one refused rather than only the first failure.
	if len(decision.Repositories) != 2 {
		t.Fatalf("evaluated %d repositories, want both", len(decision.Repositories))
	}
	if !decision.Repositories[0].Allowed || decision.Repositories[1].Allowed {
		t.Fatalf("per-repository decisions = %v/%v, want allowed/refused",
			decision.Repositories[0].Allowed, decision.Repositories[1].Allowed)
	}
	denials := decision.Denials()
	if len(denials) != 1 || denials[0].Alias != "repo2" {
		t.Fatalf("Denials() = %#v, want the excluded repository", denials)
	}
	if summary := decision.Summary(); !strings.Contains(summary, "repo2") {
		t.Errorf("Summary() = %q, want the refused alias named", summary)
	}
}

func TestEvaluateReportsTheFirstRefusalAndCountsTheRest(t *testing.T) {
	t.Parallel()

	first := abs("repos", "first")
	second := abs("repos", "second")
	decision := evaluate(t,
		[]config.Session{{Title: "First", Directory: first, Profile: "work"}},
		resolving(repoDir(first, first), repoDir(second, second)),
		requestFor(first, second),
	)
	assertDenied(t, decision, ReasonUnenrolled)
	if got := len(decision.Denials()); got != 2 {
		t.Fatalf("Denials() returned %d, want both refusals", got)
	}
	if summary := decision.Summary(); !strings.Contains(summary, "+1 more") {
		t.Errorf("Summary() = %q, want the remaining refusal counted", summary)
	}
}

func TestEvaluateRefusesARequestWithNoRepositories(t *testing.T) {
	t.Parallel()

	decision := evaluate(t,
		[]config.Session{{Title: "App", Directory: abs("repos", "app"), Profile: "work", ASLOverseer: boolPtr(true)}},
		resolving(),
		Request{Plan: "plan-1"},
	)
	assertDenied(t, decision, ReasonNoRepositories)
}

func TestEvaluateIgnoresDeclarationsWithoutADirectory(t *testing.T) {
	t.Parallel()

	repo := abs("repos", "app")
	// A project with no directory names no place, so it must not be picked up
	// as governing whatever the process happens to be running in.
	evaluator := newWithIdentityResolver(
		[]config.Session{
			{Title: "Template", Profile: "work", ASLOverseer: boolPtr(false)},
			{Title: "App", Directory: repo, Profile: "work", ASLOverseer: boolPtr(true)},
		},
		resolving(repoDir(repo, repo)),
	)
	if got := len(evaluator.declarations); got != 1 {
		t.Fatalf("kept %d declarations, want only the one with a directory", got)
	}
	assertAllowed(t, evaluator.Evaluate(requestFor(repo)))
}

func TestEvaluateAgainstRealWorktreesAndSymlinks(t *testing.T) {
	t.Parallel()

	git := requireGit(t)
	root := t.TempDir()
	repo := filepath.Join(root, "repo with space")
	linked := filepath.Join(root, "linked worktree")
	if err := os.Mkdir(repo, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	runGit(t, git, repo, "init")
	runGit(t, git, repo, "-c", "commit.gpgsign=false", "commit", "--allow-empty", "--no-verify", "-m", "initial")
	runGit(t, git, repo, "worktree", "add", "-b", "feature/policy", linked)
	nested := filepath.Join(linked, "services", "api")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	symlink := filepath.Join(root, "app link")
	if err := os.Symlink(repo, symlink); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	// The project is declared through a symlink to the main checkout; the plan
	// runs in a subdirectory of a linked worktree. Every hop — `~`-free symlink
	// resolution, the checkout family, and the position inside it — has to hold
	// for the declared answer to reach the plan.
	for name, tc := range map[string]struct {
		optIn      *bool
		wantAllow  bool
		wantReason Reason
	}{
		"opted in": {optIn: boolPtr(true), wantAllow: true, wantReason: ReasonAllowed},
		"declined": {optIn: boolPtr(false), wantReason: ReasonDeclined},
		"omitted":  {optIn: nil, wantReason: ReasonUnenrolled},
	} {
		evaluator := New([]config.Session{{
			Title:       "App",
			Directory:   symlink,
			Profile:     "work",
			ASLOverseer: tc.optIn,
		}})
		decision := evaluator.Evaluate(Request{
			Plan:         "plan-real",
			Repositories: []Repository{{Alias: "app", Path: nested}},
		})
		if decision.Allowed != tc.wantAllow || decision.Reason != tc.wantReason {
			t.Errorf("%s: decision = %v/%s, want %v/%s (%s)",
				name, decision.Allowed, decision.Reason, tc.wantAllow, tc.wantReason, decision.Summary())
		}
	}

	// A directory outside the repository is unconfigured, not inherited.
	outside := filepath.Join(root, "outside")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	evaluator := New([]config.Session{{Title: "App", Directory: symlink, Profile: "work", ASLOverseer: boolPtr(true)}})
	decision := evaluator.Evaluate(Request{
		Plan:         "plan-real",
		Repositories: []Repository{{Alias: "outside", Path: outside}},
	})
	assertDenied(t, decision, ReasonUndeclared)

	// And a path that does not exist is refused before any declaration is
	// consulted.
	missing := evaluator.Evaluate(Request{
		Plan:         "plan-real",
		Repositories: []Repository{{Alias: "gone", Path: filepath.Join(root, "gone")}},
	})
	assertDenied(t, missing, ReasonPathUnresolved)
}

func requireGit(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	return git
}

func runGit(t *testing.T, git, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(git, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Agent Mux",
		"GIT_AUTHOR_EMAIL=agentmux@example.invalid",
		"GIT_COMMITTER_NAME=Agent Mux",
		"GIT_COMMITTER_EMAIL=agentmux@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}
