package overseer

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// The digest is what makes a decision evidence for one question rather than a
// transferable grant.
func TestPolicyRequestDigestBindsTheQuestion(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	app := filepath.Join(root, "app")
	api := filepath.Join(root, "api")
	for _, dir := range []string{app, api} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll %s: %v", dir, err)
		}
	}
	stageConfig(t,
		projectFixture{title: "App", directory: app, optIn: "true"},
		projectFixture{title: "Api", directory: api, optIn: "true"},
	)

	digestFor := func(t *testing.T, args ...string) string {
		t.Helper()
		stdout, _, err := executePolicy(t, args...)
		if err != nil {
			t.Fatalf("policy returned %v\n%s", err, stdout)
		}
		return decodePolicy(t, stdout).Data.RequestDigest
	}

	baseline := digestFor(t, "--json", "--access", "context", "--plan", "plan-1", "--repository", "app="+app)
	if repeated := digestFor(t, "--json", "--access", "context", "--plan", "plan-1", "--repository", "app="+app); repeated != baseline {
		t.Fatalf("the same question produced two digests: %q and %q", baseline, repeated)
	}
	for name, args := range map[string][]string{
		"another access category": {"--json", "--access", "action", "--plan", "plan-1", "--repository", "app=" + app},
		"another plan":            {"--json", "--access", "context", "--plan", "plan-2", "--repository", "app=" + app},
		"another alias":           {"--json", "--access", "context", "--plan", "plan-1", "--repository", "primary=" + app},
		"a wider repository set":  {"--json", "--access", "context", "--plan", "plan-1", "--repository", "app=" + app, "--repository", "api=" + api},
	} {
		if got := digestFor(t, args...); got == baseline {
			t.Errorf("%s reused the baseline digest %q", name, baseline)
		}
	}
}

// Nothing in the payload may look like something a caller can hold on to. This
// guards the shape against a well-meaning later addition of a TTL or a token.
func TestPolicyPayloadCarriesNoReusableGrant(t *testing.T) {
	requireGit(t)
	app := stageDir(t, "app")
	stageConfig(t, projectFixture{title: "App", directory: app, optIn: "true"})

	stdout, _, err := executePolicy(t, "--json", "--access", "context", "--repository", "app="+app)
	if err != nil {
		t.Fatalf("policy returned %v\n%s", err, stdout)
	}
	var raw struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("decode payload: %v\n%s", err, stdout)
	}
	for _, forbidden := range []string{"expires_at", "expires", "ttl", "token", "lease", "grant", "valid_until"} {
		if _, ok := raw.Data[forbidden]; ok {
			t.Errorf("payload carries %q; a decision is evidence for one request, not a lease", forbidden)
		}
	}
}

func TestPolicyTextModeCarriesTheDecision(t *testing.T) {
	requireGit(t)
	app := stageDir(t, "app")
	stageConfig(t, projectFixture{title: "App", directory: app, optIn: "false"})

	stdout, _, err := executePolicy(t, "--access", "context", "--plan", "plan-1", "--repository", "app="+app)
	// Text and JSON must agree on the exit status, or a shell caller and a
	// script caller would disagree about whether they were authorized.
	requireQuietExit(t, err)

	for _, want := range []string{
		"contract: overseer_policy/1",
		"plan: plan-1",
		"access: context",
		"decision: refused",
		"reason: declined",
		"config_fingerprint: sha256:",
		"request_digest: sha256:",
		"declaration\tApp\t" + app + "\tdeclined",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("text output is missing %q:\n%s", want, stdout)
		}
	}
}

func TestPolicyTextModeExitsZeroWhenAllowed(t *testing.T) {
	requireGit(t)
	app := stageDir(t, "app")
	stageConfig(t, projectFixture{title: "App", directory: app, optIn: "true"})

	stdout, _, err := executePolicy(t, "--access", "context", "--repository", "app="+app)
	if err != nil {
		t.Fatalf("policy returned %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, "decision: allowed") {
		t.Errorf("text output does not report the decision:\n%s", stdout)
	}
}

// A real checkout, resolved through the real Git probe rather than a staged
// directory, so the wiring between the command and the identity resolver is
// exercised end to end at least once.
func TestPolicyAuthorizesARealCheckout(t *testing.T) {
	git := requireGit(t)
	repo := stageDir(t, "checkout")
	runGit(t, git, repo, "init")
	nested := filepath.Join(repo, "services", "api")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("MkdirAll %s: %v", nested, err)
	}
	stageConfig(t, projectFixture{title: "Checkout", directory: repo, optIn: "true"})

	stdout, _, err := executePolicy(t, "--json", "--access", "mutation", "--repository", "repo="+nested)
	if err != nil {
		t.Fatalf("policy returned %v\n%s", err, stdout)
	}
	data := decodePolicy(t, stdout).Data
	if !data.Allowed {
		t.Fatalf("a directory inside an opted-in checkout was refused: %s", data.Summary)
	}
	if len(data.Repositories) != 1 || data.Repositories[0].ResolvedPath == "" {
		t.Fatalf("repositories = %+v, want one resolved repository", data.Repositories)
	}
}

// The family is the authorization surface and nothing else. A leaf that
// appeared here without being named in this list would be a new way to reach
// project or conversation content past the two that were designed for it.
func TestOverseerFamilyRegistersOnlyTheAuthorizationLeaves(t *testing.T) {
	var names []string
	for _, command := range Command().Commands() {
		names = append(names, command.Name())
	}
	if got := strings.Join(names, ","); got != "history,policy" {
		t.Fatalf("overseer leaves = %q, want history,policy", got)
	}
}

// Command builds a fresh tree per call precisely so flag values cannot leak
// from one construction to the next; a package-level singleton would let one
// caller's --json survive into another's invocation.
func TestCommandReturnsAnIndependentTree(t *testing.T) {
	first, second := Command(), Command()
	if first == second {
		t.Fatal("Command returned the same tree twice; flag state would be shared")
	}
	if err := policyLeaf(t, first).Flags().Set("json", "true"); err != nil {
		t.Fatalf("set --json: %v", err)
	}
	if value, _ := policyLeaf(t, second).Flags().GetBool("json"); value {
		t.Fatal("--json leaked from one tree into another")
	}
}

func policyLeaf(t *testing.T, tree *cobra.Command) *cobra.Command {
	t.Helper()
	for _, command := range tree.Commands() {
		if command.Name() == "policy" {
			return command
		}
	}
	t.Fatal("policy leaf is not registered")
	return nil
}

func runGit(t *testing.T, git, dir string, args ...string) {
	t.Helper()
	command := exec.Command(git, append([]string{"-C", dir}, args...)...)
	command.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Agent Mux",
		"GIT_AUTHOR_EMAIL=agentmux@example.invalid",
		"GIT_COMMITTER_NAME=Agent Mux",
		"GIT_COMMITTER_EMAIL=agentmux@example.invalid",
	)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
}
