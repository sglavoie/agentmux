package overseer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/cli"
)

// policyEnvelope is the shared schema-v1 success envelope with this command's
// payload decoded into it, which is the shape a JSON caller actually parses.
type policyEnvelope struct {
	SchemaVersion int        `json:"schema_version"`
	Data          policyData `json:"data"`
}

// configProfile is the smallest configuration cli.LoadRunnableConfig accepts:
// one profile, and the [harness_emojis] entry validation requires for every
// harness a profile references.
const configProfile = `[harness_emojis]
claude = "🦊"

[[profiles]]
name = "work"
harness = "claude"
home_dir = "~/.claude-work"
color = "blue"
`

// projectFixture is one [[projects]] entry. optIn is written verbatim, so ""
// means the key is omitted entirely — "never asked", which is not consent.
type projectFixture struct {
	title     string
	directory string
	optIn     string
}

func renderConfig(projects ...projectFixture) string {
	var body strings.Builder
	body.WriteString(configProfile)
	for _, project := range projects {
		fmt.Fprintf(&body, "\n[[projects]]\ntitle = %q\ndirectory = %q\nprofile = \"work\"\n", project.title, project.directory)
		if project.optIn != "" {
			fmt.Fprintf(&body, "asl_overseer = %s\n", project.optIn)
		}
	}
	return body.String()
}

// configPath points this test at its own config file and returns the path, so a
// test can rewrite it between invocations.
func configPath(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("AMX_CONFIG", path)
	return path
}

func writeConfigFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config %s: %v", path, err)
	}
}

func stageConfig(t *testing.T, projects ...projectFixture) string {
	t.Helper()
	path := configPath(t)
	writeConfigFile(t, path, renderConfig(projects...))
	return path
}

// stageDir creates a directory the identity resolver can canonicalize.
func stageDir(t *testing.T, parts ...string) string {
	t.Helper()
	dir := filepath.Join(append([]string{t.TempDir()}, parts...)...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll %s: %v", dir, err)
	}
	return dir
}

// requireGit skips when Git is unavailable. Authorization resolves every
// repository through a Git probe and refuses when it cannot, so without Git
// these fixtures would assert the fail-closed path while claiming to assert the
// decision.
func requireGit(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	return git
}

func executePolicy(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	root := Command()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs(append([]string{"policy"}, args...))
	err := root.Execute()
	return stdout.String(), stderr.String(), err
}

// requireQuietExit asserts the invocation exited nonzero without asking Execute
// to print anything of its own, which is the contract for a command that has
// already written a complete result.
func requireQuietExit(t *testing.T, err error) {
	t.Helper()
	var exit *cli.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("error = %v (%T); want *cli.ExitError", err, err)
	}
	if exit.Code != 1 {
		t.Errorf("exit code = %d, want 1", exit.Code)
	}
	if !exit.Quiet {
		t.Error("exit is not quiet; the structured result would be followed by a redundant stderr line")
	}
}

func decodePolicy(t *testing.T, stdout string) policyEnvelope {
	t.Helper()
	var envelope policyEnvelope
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("decode policy envelope: %v\n%s", err, stdout)
	}
	if envelope.SchemaVersion != cli.JSONSchemaVersion {
		t.Errorf("schema_version = %d, want %d", envelope.SchemaVersion, cli.JSONSchemaVersion)
	}
	return envelope
}

func decodeFailure(t *testing.T, stdout string) cli.JSONError {
	t.Helper()
	var envelope cli.JSONErrorEnvelope
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("decode error envelope: %v\n%s", err, stdout)
	}
	if envelope.SchemaVersion != cli.JSONSchemaVersion {
		t.Errorf("schema_version = %d, want %d", envelope.SchemaVersion, cli.JSONSchemaVersion)
	}
	if strings.Contains(stdout, `"allowed"`) {
		t.Errorf("a failed request emitted a decision:\n%s", stdout)
	}
	return envelope.Error
}

func TestPolicyAllowsOptedInRepository(t *testing.T) {
	requireGit(t)
	app := stageDir(t, "app")
	stageConfig(t, projectFixture{title: "App", directory: app, optIn: "true"})

	stdout, stderr, err := executePolicy(t, "--json", "--access", "context", "--plan", "plan-1", "--repository", "app="+app)
	if err != nil {
		t.Fatalf("policy returned %v\n%s", err, stdout)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	data := decodePolicy(t, stdout).Data

	if data.Contract.Name != contractName || data.Contract.Version != contractVersion {
		t.Errorf("contract = %+v, want %s/%d", data.Contract, contractName, contractVersion)
	}
	if got, want := strings.Join(data.Contract.AccessCategories, ","), "context,mutation,action"; got != want {
		t.Errorf("access_categories = %q, want %q", got, want)
	}
	if !data.Allowed || data.Reason != "allowed" {
		t.Fatalf("decision = allowed:%t reason:%s, want an allowed decision: %s", data.Allowed, data.Reason, data.Summary)
	}
	if data.Plan != "plan-1" || data.Access != "context" {
		t.Errorf("plan/access = %q/%q, want plan-1/context", data.Plan, data.Access)
	}
	if !strings.HasPrefix(data.ConfigFingerprint, "sha256:") || !strings.HasPrefix(data.RequestDigest, "sha256:") {
		t.Errorf("fingerprint %q and digest %q must both be sha256-prefixed", data.ConfigFingerprint, data.RequestDigest)
	}
	if len(data.Repositories) != 1 {
		t.Fatalf("repositories = %d, want 1", len(data.Repositories))
	}
	repository := data.Repositories[0]
	if repository.Alias != "app" || repository.Path != app {
		t.Errorf("repository identity = %q/%q, want app/%s", repository.Alias, repository.Path, app)
	}
	if repository.ResolvedPath == "" {
		t.Error("resolved_path is empty; the canonical identity is part of the answer")
	}
	if len(repository.Declarations) != 1 {
		t.Fatalf("declarations = %+v, want the one applicable project", repository.Declarations)
	}
	declaration := repository.Declarations[0]
	if declaration.Title != "App" || declaration.Profile != "work" || !declaration.Configured || !declaration.OptIn {
		t.Errorf("declaration = %+v, want the opted-in App project under profile work", declaration)
	}
	if declaration.ConfiguredDirectory != app {
		t.Errorf("configured_directory = %q, want %q", declaration.ConfiguredDirectory, app)
	}
}

func TestPolicyRefusalIsADecisionAndExitsNonzero(t *testing.T) {
	requireGit(t)
	app := stageDir(t, "app")
	stageConfig(t, projectFixture{title: "App", directory: app, optIn: "false"})

	stdout, _, err := executePolicy(t, "--json", "--access", "action", "--repository", "app="+app)
	requireQuietExit(t, err)

	// A refusal is a well-formed answer, not a command failure: it travels in
	// the data envelope so the caller gets the reason and the declaration that
	// produced it, rather than an error string.
	data := decodePolicy(t, stdout).Data
	if data.Allowed || data.Reason != "declined" {
		t.Fatalf("decision = allowed:%t reason:%s, want a declined refusal", data.Allowed, data.Reason)
	}
	if len(data.Repositories) != 1 || data.Repositories[0].Allowed {
		t.Fatalf("repositories = %+v, want one refused repository", data.Repositories)
	}
	if !strings.Contains(data.Repositories[0].Detail, app) {
		t.Errorf("detail = %q, want the configured directory %q", data.Repositories[0].Detail, app)
	}
	declaration := data.Repositories[0].Declarations[0]
	if !declaration.Configured || declaration.OptIn {
		t.Errorf("declaration = %+v, want an explicit decline", declaration)
	}
}

func TestPolicyRefusesThePlanWhenAnyRepositoryIsExcluded(t *testing.T) {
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
		projectFixture{title: "Api", directory: api, optIn: "false"},
	)

	stdout, _, err := executePolicy(t, "--json", "--access", "mutation", "--repository", "app="+app, "--repository", "api="+api)
	requireQuietExit(t, err)

	data := decodePolicy(t, stdout).Data
	if data.Allowed {
		t.Fatal("one excluded repository did not deny the plan")
	}
	if data.Reason != "declined" {
		t.Errorf("reason = %s, want declined", data.Reason)
	}
	// Every repository is still reported: the operator needs the whole picture,
	// not just the first thing that refused.
	if len(data.Repositories) != 2 {
		t.Fatalf("repositories = %d, want 2", len(data.Repositories))
	}
	if !data.Repositories[0].Allowed || data.Repositories[1].Allowed {
		t.Errorf("per-repository outcomes = %t/%t, want the opted-in one permitted and the declined one refused",
			data.Repositories[0].Allowed, data.Repositories[1].Allowed)
	}
}

func TestPolicyRefusesUndeclaredAndUnresolvableRepositories(t *testing.T) {
	requireGit(t)
	root := t.TempDir()
	declared := filepath.Join(root, "app")
	undeclared := filepath.Join(root, "elsewhere")
	for _, dir := range []string{declared, undeclared} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll %s: %v", dir, err)
		}
	}
	stageConfig(t, projectFixture{title: "App", directory: declared, optIn: "true"})

	for name, testCase := range map[string]struct {
		path string
		want string
	}{
		"undeclared":      {path: undeclared, want: "undeclared"},
		"path_unresolved": {path: filepath.Join(root, "absent"), want: "path_unresolved"},
	} {
		t.Run(name, func(t *testing.T) {
			stdout, _, err := executePolicy(t, "--json", "--access", "context", "--repository", "repo="+testCase.path)
			requireQuietExit(t, err)
			data := decodePolicy(t, stdout).Data
			if data.Allowed || data.Reason != testCase.want {
				t.Fatalf("decision = allowed:%t reason:%s, want %s", data.Allowed, data.Reason, testCase.want)
			}
		})
	}
}

func TestPolicyRefusesARequestNamingNoRepository(t *testing.T) {
	stageConfig(t)

	stdout, _, err := executePolicy(t, "--json", "--access", "context")
	requireQuietExit(t, err)

	data := decodePolicy(t, stdout).Data
	if data.Allowed || data.Reason != "no_repositories" {
		t.Fatalf("decision = allowed:%t reason:%s, want a no_repositories refusal", data.Allowed, data.Reason)
	}
	// An empty list must marshal as [] rather than null: a caller ranging over
	// the field should find nothing, not fail to find the field.
	if !strings.Contains(stdout, `"repositories":[]`) {
		t.Errorf("repositories did not marshal as an empty array:\n%s", stdout)
	}
}
