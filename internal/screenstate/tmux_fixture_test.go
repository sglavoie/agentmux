package screenstate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

// The tmux captures under testdata/tmux were taken with testdata/tmux/capture.sh
// against live panes on a private tmux 3.7c server running the production
// configuration (internal/tmux.Config): Claude Code 2.1.296, codex-cli 0.162.0
// (codex_cleared: 0.162.1) and GitHub Copilot CLI 1.0.95. Each NAME.txt is `capture-pane -p` byte for
// byte — what the tmux backend's Capture and Observe return — NAME.ansi is the
// same screen with `-e`, and NAME.json is the pane geometry and screen mode
// tmux reported for it. None is hand-edited; re-take a capture when a harness
// release moves the copy.
//
// Three later captures feed the probes that read more than a screen. The two
// claude_*_titled ones carry NAME.title, the pane title Claude had set
// (pane_title, which the backend's Observe reads with the screen), and
// codex_cleared carries NAME.all.txt, the screen with its history
// (`capture-pane -p -S - -E -`, the backend's Capture(ExtentAll)), taken from
// codex-cli 0.162.1 after a turn and a /clear.
//
// These captures are the authoritative fixtures for tmux screen observations.
const tmuxFixtureRoot = "testdata/tmux"

// Behaviours the plan requires each backend's fixtures to prove.
const (
	behaviourPrompt     = "prompt"     // sitting at a prompt for the user
	behaviourPermission = "permission" // a tool permission dialog
	behaviourBusy       = "busy"       // a live turn
	behaviourCompletion = "completion" // a finished turn
	behaviourFailure    = "failure"    // interrupted, rejected, or exited
)

type tmuxFixture struct {
	name      string
	harness   string
	behaviour string
	state     State
	tier      Tier
	vetoes    Veto
	cols      int
	rows      int
	alternate bool
}

// tmuxFixtures registers every capture. Nothing discovers fixtures, so
// TestTmuxFixturesAreAllRegistered fails on a file missing from this table.
var tmuxFixtures = []tmuxFixture{
	// Claude Code 2.1.296.
	{"claude_trust_prompt", "claude", behaviourPrompt, Blocked, TierNone, VetoBlockingPrompt | VetoComposerBusy, 120, 36, false},
	{"claude_idle_bare_composer", "claude", behaviourPrompt, Unknown, TierNone, VetoComposerBusy, 120, 36, true},
	{"claude_permission_prompt", "claude", behaviourPermission, Blocked, TierNone, VetoBlockingPrompt | VetoComposerBusy, 120, 36, true},
	{"claude_permission_prompt_narrow", "claude", behaviourPermission, Blocked, TierNone, VetoBlockingPrompt | VetoComposerBusy, 64, 30, true},
	{"claude_working_t0", "claude", behaviourBusy, Working, TierNone, VetoLiveStatusLine, 120, 36, true},
	{"claude_working_t1", "claude", behaviourBusy, Working, TierNone, VetoLiveStatusLine, 120, 36, true},
	{"claude_working_no_timer", "claude", behaviourBusy, Working, TierNone, VetoLiveStatusLine, 120, 36, true},
	{"claude_working_streaming_t0", "claude", behaviourBusy, Terminal, TierQuiescent, 0, 120, 36, true},
	{"claude_working_streaming_t1", "claude", behaviourBusy, Terminal, TierQuiescent, 0, 120, 36, true},
	{"claude_idle_completed_t0", "claude", behaviourCompletion, Terminal, TierQuiescent, 0, 120, 36, true},
	{"claude_idle_completed_t1", "claude", behaviourCompletion, Terminal, TierQuiescent, 0, 120, 36, true},
	{"claude_interrupted", "claude", behaviourFailure, Terminal, TierTerminalExplicit, 0, 120, 36, true},
	{"claude_rejected_tool", "claude", behaviourFailure, Terminal, TierQuiescent, 0, 120, 36, true},
	{"claude_interrupted_restored_input", "claude", behaviourFailure, Unknown, TierNone, VetoComposerBusy, 120, 36, true},
	{"claude_exited_pane_dead", "claude", behaviourFailure, Blocked, TierNone, VetoBlockingPrompt | VetoComposerBusy, 120, 36, false},
	{"claude_working_streaming_titled", "claude", behaviourBusy, Terminal, TierQuiescent, 0, 120, 36, true},
	{"claude_idle_completed_titled", "claude", behaviourCompletion, Terminal, TierQuiescent, 0, 120, 36, true},

	// codex-cli 0.162.0.
	{"codex_trust_prompt", "codex", behaviourPrompt, Unknown, TierNone, VetoComposerBusy, 120, 36, true},
	{"codex_idle_bare_composer", "codex", behaviourPrompt, Unknown, TierNone, 0, 120, 36, true},
	{"codex_permission_prompt", "codex", behaviourPermission, Blocked, TierNone, VetoInterruptHint | VetoLiveStatusLine | VetoBlockingPrompt | VetoComposerBusy, 120, 36, true},
	{"codex_permission_prompt_narrow", "codex", behaviourPermission, Blocked, TierNone, VetoInterruptHint | VetoLiveStatusLine | VetoBlockingPrompt | VetoComposerBusy, 64, 30, true},
	{"codex_working_t0", "codex", behaviourBusy, Working, TierNone, VetoInterruptHint | VetoLiveStatusLine, 120, 36, true},
	{"codex_working_t1", "codex", behaviourBusy, Working, TierNone, VetoInterruptHint | VetoLiveStatusLine, 120, 36, true},
	{"codex_idle_completed_t0", "codex", behaviourCompletion, Terminal, TierTerminalExplicit, 0, 120, 36, true},
	{"codex_idle_completed_t1", "codex", behaviourCompletion, Terminal, TierTerminalExplicit, 0, 120, 36, true},
	{"codex_rejected_command", "codex", behaviourFailure, Terminal, TierTerminalExplicit, 0, 120, 36, true},
	{"codex_cleared", "codex", behaviourPrompt, Unknown, TierNone, 0, 120, 36, true},

	// GitHub Copilot CLI 1.0.95. Its adapter has no Terminal branch: the
	// screen never reports a finished Copilot turn on either backend.
	{"copilot_trust_prompt", "copilot", behaviourPrompt, Blocked, TierNone, VetoBlockingPrompt | VetoComposerBusy, 120, 36, true},
	{"copilot_idle_bare_composer", "copilot", behaviourPrompt, Unknown, TierNone, 0, 120, 36, true},
	{"copilot_permission_prompt", "copilot", behaviourPermission, Blocked, TierNone, VetoBlockingPrompt | VetoComposerBusy, 120, 36, true},
	{"copilot_permission_prompt_narrow", "copilot", behaviourPermission, Blocked, TierNone, VetoBlockingPrompt | VetoComposerBusy, 64, 30, true},
	{"copilot_working_t0", "copilot", behaviourBusy, Working, TierNone, VetoLiveStatusLine, 120, 36, true},
	{"copilot_working_t1", "copilot", behaviourBusy, Working, TierNone, VetoLiveStatusLine, 120, 36, true},
	{"copilot_working_streaming", "copilot", behaviourBusy, Working, TierNone, VetoInterruptHint | VetoLiveStatusLine, 120, 36, true},
	{"copilot_working_interrupt_hint", "copilot", behaviourBusy, Working, TierNone, VetoInterruptHint | VetoLiveStatusLine, 120, 36, true},
	{"copilot_idle_completed_t0", "copilot", behaviourCompletion, Unknown, TierNone, 0, 120, 36, true},
	{"copilot_idle_completed_t1", "copilot", behaviourCompletion, Unknown, TierNone, 0, 120, 36, true},
	{"copilot_interrupted", "copilot", behaviourFailure, Unknown, TierNone, 0, 120, 36, true},
	{"copilot_rejected_command", "copilot", behaviourFailure, Unknown, TierNone, 0, 120, 36, true},
}

var tmuxFixtureVersions = map[string]string{
	"claude":  "2.1.296",
	"codex":   "0.162.0",
	"copilot": "1.0.95",
}

// tmuxFixtureVersionOf names the captures taken from a later build than the
// rest of their harness's set.
var tmuxFixtureVersionOf = map[string]string{
	"codex_cleared": "0.162.1",
}

func tmuxFixtureVersion(fixture tmuxFixture) string {
	if version, ok := tmuxFixtureVersionOf[fixture.name]; ok {
		return version
	}
	return tmuxFixtureVersions[fixture.harness]
}

// tmuxFixtureExtras names what a capture carries beside its screen: the pane
// title (capture.sh title) or the screen with its history (capture.sh all).
var tmuxFixtureExtras = map[string]string{
	"claude_working_streaming_titled": ".title",
	"claude_idle_completed_titled":    ".title",
	"codex_cleared":                   ".all.txt",
}

// tmuxFixtureMeta is the NAME.json sidecar capture.sh writes from tmux formats.
type tmuxFixtureMeta struct {
	Harness     string `json:"harness"`
	Version     string `json:"version"`
	Tmux        string `json:"tmux"`
	Cols        int    `json:"cols"`
	Rows        int    `json:"rows"`
	AlternateOn int    `json:"alternate_on"`
	Capture     string `json:"capture"`
}

func readTmuxFixture(t *testing.T, name, ext string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(tmuxFixtureRoot, name+ext))
	if err != nil {
		t.Fatalf("read tmux fixture %s%s: %v", name, ext, err)
	}
	return string(data)
}

func classifyFixture(t *testing.T, harnessName, screen string) Observation {
	t.Helper()
	adapter, ok := For(harnessName)
	if !ok {
		t.Fatalf("For(%q) returned no adapter", harnessName)
	}
	return adapter.Classify(screen)
}

func TestTmuxFixturesAreAllRegistered(t *testing.T) {
	want := map[string]bool{"capture.sh": true}
	for _, fixture := range tmuxFixtures {
		for _, ext := range []string{".txt", ".ansi", ".json"} {
			want[fixture.name+ext] = true
		}
	}
	for name, ext := range tmuxFixtureExtras {
		want[name+ext] = true
	}
	entries, err := os.ReadDir(tmuxFixtureRoot)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, entry := range entries {
		got[entry.Name()] = true
		if !want[entry.Name()] {
			t.Errorf("%s is committed but no test names it", entry.Name())
		}
	}
	for name := range want {
		if !got[name] {
			t.Errorf("%s is registered but not committed", name)
		}
	}
}

func TestTmuxFixtureClassification(t *testing.T) {
	for _, fixture := range tmuxFixtures {
		t.Run(fixture.name, func(t *testing.T) {
			got := classifyFixture(t, fixture.harness, readTmuxFixture(t, fixture.name, ".txt"))
			if got.State != fixture.state || got.Tier != fixture.tier || got.Vetoes != fixture.vetoes {
				t.Errorf("classified %s/%s/%s, want %s/%s/%s",
					got.State, got.Tier, got.Vetoes, fixture.state, fixture.tier, fixture.vetoes)
			}
			if got.Fingerprint == 0 {
				t.Error("zero fingerprint")
			}
			// Only a screen filed as a finished or failed turn may settle; the
			// streaming pair is the named exception with its own test below.
			settles := fixture.behaviour == behaviourCompletion || fixture.behaviour == behaviourFailure ||
				strings.HasPrefix(fixture.name, "claude_working_streaming")
			if got.SettleableTerminal() && !settles {
				t.Errorf("a %s screen settled as a finished turn", fixture.behaviour)
			}
		})
	}
}

// TestTmuxFixturesCoverEveryBehaviour is the coverage half of the plan's
// claim: all three harnesses, all five behaviours, from real tmux panes.
func TestTmuxFixturesCoverEveryBehaviour(t *testing.T) {
	seen := map[string]bool{}
	for _, fixture := range tmuxFixtures {
		seen[fixture.harness+"/"+fixture.behaviour] = true
	}
	for harnessName := range tmuxFixtureVersions {
		for _, behaviour := range []string{
			behaviourPrompt, behaviourPermission, behaviourBusy, behaviourCompletion, behaviourFailure,
		} {
			if !seen[harnessName+"/"+behaviour] {
				t.Errorf("no tmux capture of a %s %s screen", harnessName, behaviour)
			}
		}
	}
}

// TestTmuxFixtureGeometry holds each capture to the pane tmux said it came
// from: one line per row, no row wider than the pane, and the recorded screen
// mode. All three harnesses draw their TUI on the alternate screen, so these
// captures are alternate-screen reads; Claude's pre-TUI trust dialog and the
// dead pane are the primary-screen ones.
func TestTmuxFixtureGeometry(t *testing.T) {
	alternate, primary := 0, 0
	for _, fixture := range tmuxFixtures {
		t.Run(fixture.name, func(t *testing.T) {
			var meta tmuxFixtureMeta
			if err := json.Unmarshal([]byte(readTmuxFixture(t, fixture.name, ".json")), &meta); err != nil {
				t.Fatalf("sidecar: %v", err)
			}
			if meta.Harness != fixture.harness || meta.Version != tmuxFixtureVersion(fixture) {
				t.Errorf("sidecar says %s %s, want %s %s",
					meta.Harness, meta.Version, fixture.harness, tmuxFixtureVersion(fixture))
			}
			if meta.Capture != "capture-pane -p" || meta.Tmux == "" {
				t.Errorf("sidecar capture=%q tmux=%q", meta.Capture, meta.Tmux)
			}
			if meta.Cols != fixture.cols || meta.Rows != fixture.rows || (meta.AlternateOn == 1) != fixture.alternate {
				t.Errorf("sidecar %dx%d alternate=%d, want %dx%d alternate=%v",
					meta.Cols, meta.Rows, meta.AlternateOn, fixture.cols, fixture.rows, fixture.alternate)
			}
			screen := readTmuxFixture(t, fixture.name, ".txt")
			if rows := strings.Count(screen, "\n"); rows != meta.Rows {
				t.Errorf("capture has %d rows, pane had %d", rows, meta.Rows)
			}
			for i, line := range strings.Split(screen, "\n") {
				if width := runewidth.StringWidth(line); width > meta.Cols {
					t.Errorf("row %d is %d cells wide on a %d-column pane: %q", i, width, meta.Cols, line)
				}
			}
			if fixture.alternate {
				alternate++
			} else {
				primary++
			}
		})
	}
	if alternate == 0 || primary == 0 {
		t.Errorf("captures cover %d alternate-screen and %d primary-screen panes; want both", alternate, primary)
	}
}
