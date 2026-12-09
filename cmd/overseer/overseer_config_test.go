package overseer

import (
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/config"
)

func TestPolicyMalformedConfigurationFailsClosed(t *testing.T) {
	path := configPath(t)
	// A quoted boolean is rejected by the TOML decoder itself, which fails the
	// whole load — so no project is authorized rather than some being skipped.
	writeConfigFile(t, path, configProfile+"\n[[projects]]\ntitle = \"App\"\ndirectory = \"/srv/app\"\nprofile = \"work\"\nasl_overseer = \"true\"\n")

	stdout, _, err := executePolicy(t, "--json", "--access", "context", "--repository", "app=/srv/app")
	requireQuietExit(t, err)

	failure := decodeFailure(t, stdout)
	if failure.Code != "config_invalid" {
		t.Fatalf("code = %q, want config_invalid: %s", failure.Code, failure.Message)
	}
	if !strings.Contains(failure.Message, "asl_overseer") {
		t.Errorf("message = %q, want the offending key named", failure.Message)
	}
}

func TestPolicyUnreadableConfigurationFailsClosed(t *testing.T) {
	// TestMain leaves AMX_CONFIG pointing at a file that does not exist, so this
	// case asserts the absent-configuration path without staging anything.
	stdout, _, err := executePolicy(t, "--json", "--access", "context", "--repository", "app=/srv/app")
	requireQuietExit(t, err)

	if failure := decodeFailure(t, stdout); failure.Code != "config_missing" {
		t.Fatalf("code = %q, want config_missing: %s", failure.Code, failure.Message)
	}
}

func TestPolicyRejectsUnsupportedAccessCategory(t *testing.T) {
	stageConfig(t)

	stdout, _, err := executePolicy(t, "--json", "--access", "Context", "--repository", "app=/srv/app")
	requireQuietExit(t, err)

	failure := decodeFailure(t, stdout)
	if failure.Code != "unsupported_access" {
		t.Fatalf("code = %q, want unsupported_access: %s", failure.Code, failure.Message)
	}
	// The refusal names what could have been asked, so a JSON caller can correct
	// itself without a second round trip.
	var offered []string
	for _, candidate := range failure.Candidates {
		offered = append(offered, candidate.ID)
		if candidate.DisplayName == "" {
			t.Errorf("candidate %q carries no description", candidate.ID)
		}
	}
	if got, want := strings.Join(offered, ","), "context,mutation,action"; got != want {
		t.Errorf("candidates = %q, want %q", got, want)
	}
}

func TestPolicyRequiresAnAccessCategory(t *testing.T) {
	stageConfig(t)

	stdout, _, err := executePolicy(t, "--json", "--repository", "app=/srv/app")
	requireQuietExit(t, err)

	failure := decodeFailure(t, stdout)
	if failure.Code != "missing_parameter" {
		t.Fatalf("code = %q, want missing_parameter: %s", failure.Code, failure.Message)
	}
	if len(failure.Parameters) != 1 || failure.Parameters[0].Name != "access" || !failure.Parameters[0].Required {
		t.Fatalf("parameters = %+v, want a required access parameter", failure.Parameters)
	}
}

func TestPolicyRejectsUnsupportedContractVersionBeforeReadingConfiguration(t *testing.T) {
	// No configuration is staged: TestMain's absent path would fail the load, so
	// reaching unsupported_contract_version proves the request is checked first
	// and that an unsupported caller gets the same answer either way.
	stdout, _, err := executePolicy(t, "--json", "--access", "context", "--contract-version", "2", "--repository", "app=/srv/app")
	requireQuietExit(t, err)

	failure := decodeFailure(t, stdout)
	if failure.Code != "unsupported_contract_version" {
		t.Fatalf("code = %q, want unsupported_contract_version: %s", failure.Code, failure.Message)
	}
	if len(failure.Candidates) != 1 || failure.Candidates[0].ID != "1" {
		t.Fatalf("candidates = %+v, want the supported contract version", failure.Candidates)
	}
}

func TestPolicyRejectsRepositorySpecsItCannotTrust(t *testing.T) {
	stageConfig(t)

	for name, spec := range map[string]string{
		"relative path": "app=relative/path",
		"bare relative": "relative/path",
		"empty path":    "app=",
		"empty alias":   "=/srv/app",
	} {
		t.Run(name, func(t *testing.T) {
			stdout, _, err := executePolicy(t, "--json", "--access", "context", "--repository", spec)
			requireQuietExit(t, err)
			if failure := decodeFailure(t, stdout); failure.Code != "invalid_repository" {
				t.Fatalf("code = %q, want invalid_repository: %s", failure.Code, failure.Message)
			}
		})
	}
}

func TestPolicyRejectsARepeatedAlias(t *testing.T) {
	stageConfig(t)

	stdout, _, err := executePolicy(t, "--json", "--access", "context", "--repository", "app=/srv/one", "--repository", "app=/srv/two")
	requireQuietExit(t, err)

	failure := decodeFailure(t, stdout)
	if failure.Code != "invalid_repository" {
		t.Fatalf("code = %q, want invalid_repository: %s", failure.Code, failure.Message)
	}
	if !strings.Contains(failure.Message, "/srv/one") || !strings.Contains(failure.Message, "/srv/two") {
		t.Errorf("message = %q, want both conflicting paths named", failure.Message)
	}
}

// The alias separator has to survive a path that contains one. Splitting on the
// first `=` unconditionally would turn /srv/a=b into the alias "/srv/a".
func TestParseRepositoriesSplitsAliasFromPath(t *testing.T) {
	for name, testCase := range map[string]struct {
		spec  string
		alias string
		path  string
	}{
		"alias and path":        {spec: "api=/srv/api", alias: "api", path: "/srv/api"},
		"path with =":           {spec: "/srv/a=b", alias: "", path: "/srv/a=b"},
		"alias keeps = in path": {spec: "api=/srv/a=b", alias: "api", path: "/srv/a=b"},
		"bare absolute path":    {spec: "/srv/api", alias: "", path: "/srv/api"},
		"tilde path":            {spec: "~/projects/api", alias: "", path: "~/projects/api"},
		"tilde path with alias": {spec: "api=~/projects/api", alias: "api", path: "~/projects/api"},
	} {
		t.Run(name, func(t *testing.T) {
			repositories, err := parseRepositories([]string{testCase.spec})
			if err != nil {
				t.Fatalf("parseRepositories(%q): %v", testCase.spec, err)
			}
			if repositories[0].Alias != testCase.alias || repositories[0].Path != testCase.path {
				t.Fatalf("parsed %q as %q/%q, want %q/%q", testCase.spec,
					repositories[0].Alias, repositories[0].Path, testCase.alias, testCase.path)
			}
		})
	}
}

// The whole point of the surface: an answer is not a lease. Withdrawing consent
// between two identical questions changes the second answer, and both the
// configuration fingerprint and the request digest say so.
func TestPolicyReadsConfigurationOnEveryRequest(t *testing.T) {
	requireGit(t)
	app := stageDir(t, "app")
	path := configPath(t)
	writeConfigFile(t, path, renderConfig(projectFixture{title: "App", directory: app, optIn: "true"}))

	args := []string{"--json", "--access", "context", "--plan", "plan-1", "--repository", "app=" + app}
	stdout, _, err := executePolicy(t, args...)
	if err != nil {
		t.Fatalf("first invocation returned %v\n%s", err, stdout)
	}
	granted := decodePolicy(t, stdout).Data
	if !granted.Allowed {
		t.Fatalf("first invocation refused: %s", granted.Summary)
	}

	writeConfigFile(t, path, renderConfig(projectFixture{title: "App", directory: app, optIn: "false"}))

	stdout, _, err = executePolicy(t, args...)
	requireQuietExit(t, err)
	withdrawn := decodePolicy(t, stdout).Data
	if withdrawn.Allowed || withdrawn.Reason != "declined" {
		t.Fatalf("second invocation = allowed:%t reason:%s, want a declined refusal", withdrawn.Allowed, withdrawn.Reason)
	}
	if withdrawn.ConfigFingerprint == granted.ConfigFingerprint {
		t.Error("the configuration fingerprint did not move when the opt-in was withdrawn")
	}
	// The digest covers the fingerprint, so the same question asked against
	// different configuration is a different question.
	if withdrawn.RequestDigest == granted.RequestDigest {
		t.Error("the request digest did not move when configuration changed")
	}
}

// A memoized evaluator would answer the second question with the first
// question's configuration, which is exactly the cached permission this surface
// must not have.
func TestPolicyLoadsConfigurationOncePerInvocation(t *testing.T) {
	requireGit(t)
	app := stageDir(t, "app")
	loads := 0
	previous := overseerLoadConfig
	overseerLoadConfig = func() (*config.Config, error) {
		loads++
		return &config.Config{Projects: []config.Session{{
			Title: "App", Directory: app, Profile: "work", ASLOverseer: &[]bool{true}[0],
		}}}, nil
	}
	t.Cleanup(func() { overseerLoadConfig = previous })

	for range 2 {
		if _, _, err := executePolicy(t, "--json", "--access", "context", "--repository", "app="+app); err != nil {
			t.Fatalf("policy returned %v", err)
		}
	}
	if loads != 2 {
		t.Fatalf("configuration was loaded %d times for 2 invocations, want 2", loads)
	}
}
