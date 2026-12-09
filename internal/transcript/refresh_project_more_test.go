package transcript

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/harness"
)

func TestRefresh_CodexSharedHomeRealDataStyleSessionVisible(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	home := filepath.Join(tmp, "codex-home")
	const sessionID = "019ed5d2-642f-7ae0-85e0-9eaf5905b272"
	transcriptPath := filepath.Join(home, "sessions", "2026", "06", "17",
		"rollout-2026-06-17T09-30-00-"+sessionID+".jsonl")
	writeTranscript(t, transcriptPath,
		`{"timestamp":"2026-06-17T13:30:01.000Z","type":"session_meta","payload":{"id":"`+sessionID+`","timestamp":"2026-06-17T13:30:00.000Z","cwd":"/tmp/log-scanner"}}`+"\n"+
			`{"timestamp":"2026-06-17T13:30:02.000Z","type":"event_msg","payload":{"type":"user_message","message":"Find missing scanner logs."}}`+"\n"+
			`{"timestamp":"2026-06-17T13:30:03.000Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Found the copied fixture session."}]}}`+"\n")

	cfg := &config.Config{
		Profiles: []config.Account{
			{Name: "work", Harness: harness.Codex, HomeDir: home},
			{Name: "personal", Harness: harness.Codex, HomeDir: home},
		},
		Projects: []config.Session{{
			Title:     "LogScanner",
			Directory: "/tmp/log-scanner",
			Profile:   "personal",
		}},
	}

	idx := newTestIndex(t)
	if err := idx.Refresh(cfg, map[string]Reader{harness.Codex: NewCodexReader()}); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	got, ok := idx.Get(IndexKey(harness.Codex, sessionID))
	if !ok {
		t.Fatalf("real-data-style Codex session %q missing after Refresh", IndexKey(harness.Codex, sessionID))
	}
	if got.Project != "LogScanner" {
		t.Fatalf("Project = %q, want LogScanner", got.Project)
	}
	if got.Profile != "personal" {
		t.Fatalf("Profile = %q, want project default personal", got.Profile)
	}
	if !slices.Equal(got.Profiles, []string{"work", "personal"}) {
		t.Fatalf("Profiles = %v, want [work personal]", got.Profiles)
	}
	for _, profile := range []string{"work", "personal"} {
		matches := idx.List(ListFilter{Profile: []string{profile}})
		if len(matches) != 1 || matches[0].ID != sessionID {
			t.Fatalf("Profile filter %q returned %+v, want copied Codex fixture", profile, matches)
		}
	}
}

// TestRefresh_ExpandsTildeInHomeDir guards the integration between the
// config layer (which stores HomeDir verbatim, with a leading "~") and
// each Reader.Discover (which calls os.ReadDir on the raw value).
// Without tilde expansion in Refresh the per-harness readers silently
// return zero entries because "~/.claude" doesn't exist as a literal path.
func TestRefresh_ExpandsTildeInHomeDir(t *testing.T) {
	t.Parallel()

	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home dir available: %v", err)
	}
	cfg := &config.Config{
		Profiles: []config.Account{{
			Name:    "work",
			Harness: harness.Claude,
			HomeDir: "~/transcript-tilde-test-should-not-exist",
		}},
	}
	var got string
	fr := &fakeReader{
		harness: harness.Claude,
		discover: func(homeDir string, _ DiscoverOptions) ([]SessionMeta, error) {
			got = homeDir
			return nil, nil
		},
	}
	idx := newTestIndex(t)
	if err := idx.Refresh(cfg, map[string]Reader{harness.Claude: fr}); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	want := filepath.Join(home, "transcript-tilde-test-should-not-exist")
	if got != want {
		t.Errorf("Discover received homeDir = %q, want %q", got, want)
	}
}

func requireGit(t *testing.T) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	return git
}

func runGit(t *testing.T, git, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command(git, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Agentmux Test",
		"GIT_AUTHOR_EMAIL=agentmux-test@example.invalid",
		"GIT_COMMITTER_NAME=Agentmux Test",
		"GIT_COMMITTER_EMAIL=agentmux-test@example.invalid",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
