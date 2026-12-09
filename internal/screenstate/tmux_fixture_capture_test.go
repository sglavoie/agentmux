package screenstate

import (
	"reflect"
	"strings"
	"testing"
)

// TestTmuxAnsiCapturesReadLikePlainOnes pins ANSI handling: the styled capture
// of a screen, stripped, is the plain capture of it — same lines, same
// fingerprint, same reading.
func TestTmuxAnsiCapturesReadLikePlainOnes(t *testing.T) {
	styled := 0
	for _, fixture := range tmuxFixtures {
		t.Run(fixture.name, func(t *testing.T) {
			plain := readTmuxFixture(t, fixture.name, ".txt")
			ansi := readTmuxFixture(t, fixture.name, ".ansi")
			if strings.ContainsRune(plain, '\x1b') {
				t.Fatal("the plain capture carries escape sequences")
			}
			if strings.ContainsRune(ansi, '\x1b') {
				styled++
			}
			stripped := StripANSI(ansi)
			if strings.ContainsRune(stripped, '\x1b') {
				t.Fatal("StripANSI left an escape byte behind")
			}
			if !reflect.DeepEqual(NormalizeLines(stripped), NormalizeLines(plain)) {
				t.Error("stripped styled capture differs from the plain capture")
			}
			if Fingerprint(stripped) != Fingerprint(plain) {
				t.Error("fingerprints differ")
			}
			got, want := classifyFixture(t, fixture.harness, stripped), classifyFixture(t, fixture.harness, plain)
			if got != want {
				t.Errorf("stripped capture reads %+v, plain reads %+v", got, want)
			}
		})
	}
	if styled < 20 {
		t.Errorf("only %d styled captures contain escape sequences; the comparison is close to vacuous", styled)
	}
}

func TestStripANSI(t *testing.T) {
	cases := map[string]string{
		"plain text\n":                                        "plain text\n",
		"\x1b[1;31mred\x1b[0m\n":                              "red\n",
		"\x1b[38;2;10;20;30mrgb\x1b[39m":                      "rgb",
		"a\x1b[2Kb\x1b[10;5Hc":                                "abc",
		"\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\": "link",
		"\x1b]0;title\atext":                                  "text",
		"\x1b(Bascii\x1b=":                                    "ascii",
		"\x1bP+q544e\x1b\\after":                              "after",
		"❯ \x1b[7m \x1b[27m":                                  "❯  ",
		"cut\x1b[38;5":                                        "cut",
		"cut\x1b":                                             "cut",
		"cut\x1b]0;never ends":                                "cut",
	}
	for in, want := range cases {
		if got := StripANSI(in); got != want {
			t.Errorf("StripANSI(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestTmuxNarrowCapturesKeepTheirReading is the dimensions and wrapping case:
// the same permission dialog at 120x36 and, after a live resize, at 64x30,
// where each harness re-wraps the option list.
func TestTmuxNarrowCapturesKeepTheirReading(t *testing.T) {
	wrapped := map[string]string{
		// The second option no longer fits on one row and continues on the next.
		"claude":  "   2. Yes, and switch to accept edits (auto-approve file edits\n      and common file commands)",
		"codex":   "  2. Yes, and don't ask again for commands that start with\n     `touch",
		"copilot": "in this directory  │\n│   (/private/tmp/amx-s9/work3)",
	}
	for harnessName, trap := range wrapped {
		t.Run(harnessName, func(t *testing.T) {
			wide := readTmuxFixture(t, harnessName+"_permission_prompt", ".txt")
			narrow := readTmuxFixture(t, harnessName+"_permission_prompt_narrow", ".txt")
			if !strings.Contains(narrow, trap) {
				t.Fatalf("the narrow capture no longer shows the wrapped option %q", trap)
			}
			if strings.Contains(wide, trap) {
				t.Fatal("the wide capture wraps the same way; the pair no longer differs in wrapping")
			}
			got, want := classifyFixture(t, harnessName, narrow), classifyFixture(t, harnessName, wide)
			if got.State != Blocked || got.State != want.State || got.Vetoes != want.Vetoes {
				t.Errorf("narrow reads %s/%s, wide reads %s/%s; want both blocked alike",
					got.State, got.Vetoes, want.State, want.Vetoes)
			}
			if got.Fingerprint == want.Fingerprint {
				t.Error("a re-wrapped screen kept its fingerprint")
			}
		})
	}
}

// TestTmuxFingerprintPairs tests the Layer B claim on tmux output: a live
// screen moves between two captures and an idle one does not.
func TestTmuxFingerprintPairs(t *testing.T) {
	pairs := []struct {
		t0, t1 string
		stable bool
	}{
		{"claude_working_t0", "claude_working_t1", false},
		{"claude_working_streaming_t0", "claude_working_streaming_t1", false},
		{"codex_working_t0", "codex_working_t1", false},
		{"copilot_working_t0", "copilot_working_t1", false},
		{"claude_idle_completed_t0", "claude_idle_completed_t1", true},
		{"codex_idle_completed_t0", "codex_idle_completed_t1", true},
		{"copilot_idle_completed_t0", "copilot_idle_completed_t1", true},
	}
	for _, pair := range pairs {
		a := Fingerprint(readTmuxFixture(t, pair.t0, ".txt"))
		b := Fingerprint(readTmuxFixture(t, pair.t1, ".txt"))
		if (a == b) != pair.stable {
			t.Errorf("%s/%s: fingerprints equal=%v, want stable=%v", pair.t0, pair.t1, a == b, pair.stable)
		}
	}
}

// TestTmuxClaudeSpinnerWithoutTimerIsWorking is the trap claude_working_no_timer
// was kept for: Claude 2.1.296 draws its spinner line with no elapsed timer at
// the start of a turn, over an empty composer.
func TestTmuxClaudeSpinnerWithoutTimerIsWorking(t *testing.T) {
	screen := readTmuxFixture(t, "claude_working_no_timer", ".txt")
	if !strings.Contains(screen, "\n✳ Moseying…\n") {
		t.Fatal("the capture no longer holds a spinner line without a timer")
	}
	embedded, _ := PatternsFor("claude")
	if !embedded.Match(claudeClauseComposerLine, screen, strings.ToLower(screen)) {
		t.Fatal("the capture no longer shows an empty composer under the spinner")
	}
	got := classifyFixture(t, "claude", screen)
	if got.State != Working || got.SettleableTerminal() {
		t.Errorf("a timer-less spinner read %s/%s", got.State, got.Vetoes)
	}
	if got.StatusLine != "✳ Moseying…" {
		t.Errorf("status line %q", got.StatusLine)
	}
}

// TestTmuxClaudeStreamingTurnIsOnlyHeldByItsFingerprint records a limit rather
// than a success. While Claude 2.1.296 streams text it draws no spinner line at
// all, so a single frame of a live turn reads exactly like a finished one. What
// keeps it from settling is the caller's stabilization gate: the frame changes
// between captures, and the weakest tier asks for the most stable samples.
func TestTmuxClaudeStreamingTurnIsOnlyHeldByItsFingerprint(t *testing.T) {
	t0 := readTmuxFixture(t, "claude_working_streaming_t0", ".txt")
	t1 := readTmuxFixture(t, "claude_working_streaming_t1", ".txt")
	for _, screen := range []string{t0, t1} {
		if strings.Contains(screen, "…") {
			t.Fatal("the capture now holds a spinner line; it no longer poses the trap")
		}
		if got := classifyFixture(t, "claude", screen); got.Tier != TierQuiescent {
			t.Errorf("a streaming frame read %s/%s; it must stay on the weakest tier", got.State, got.Tier)
		}
	}
	if !strings.Contains(t1, t0[strings.Index(t0, "⏺ Many Rooms"):strings.Index(t0, "⏺ Many Rooms")+40]) || len(t1) <= len(t0) {
		t.Fatal("t1 is not a later frame of the same streaming turn")
	}
	if Fingerprint(t0) == Fingerprint(t1) {
		t.Error("two frames of a streaming turn share a fingerprint")
	}
}

// TestTmuxExitedPaneScreenIsNotAFinishedTurn: tmux keeps a dead pane and its
// last screen. The screen is whatever the program left — here Claude's trust
// dialog above tmux's own notice — and reading it says nothing about a turn.
// The backend reports the exit; see probes.CheckScreen for the gate.
func TestTmuxExitedPaneScreenIsNotAFinishedTurn(t *testing.T) {
	screen := readTmuxFixture(t, "claude_exited_pane_dead", ".txt")
	if !strings.Contains(screen, "\nPane is dead (status 1,") {
		t.Fatal("the capture no longer shows tmux's dead-pane notice")
	}
	if got := classifyFixture(t, "claude", screen); got.SettleableTerminal() {
		t.Errorf("a dead pane's screen settled as %s/%s", got.State, got.Tier)
	}
}

// TestTmuxClaudeTitleCaptures holds the two pane titles to what they were
// taken to show: Claude 2.1.296 sets its title through tmux under the private
// configuration, names the turn there while it streams, and leaves that name
// in place once the turn is over. The title therefore says a turn was started,
// never that one is running; the screens beside it are what differ.
func TestTmuxClaudeTitleCaptures(t *testing.T) {
	working := readTmuxFixture(t, "claude_working_streaming_titled", ".title")
	resting := readTmuxFixture(t, "claude_idle_completed_titled", ".title")
	for name, title := range map[string]string{"working": working, "resting": resting} {
		body, marked := strings.CutPrefix(title, "✳ ")
		if !marked || !strings.HasSuffix(body, "\n") || strings.Count(title, "\n") != 1 {
			t.Fatalf("the %s title %q is not one line under Claude's marker", name, title)
		}
		if strings.TrimSpace(body) == "" || strings.TrimSpace(body) == "Claude Code" {
			t.Errorf("the %s title %q names no turn", name, title)
		}
	}
	if working != resting {
		t.Errorf("the title changed when the turn ended (%q, then %q); the pair no longer shows a title outliving its turn", working, resting)
	}
	streaming := readTmuxFixture(t, "claude_working_streaming_titled", ".txt")
	done := readTmuxFixture(t, "claude_idle_completed_titled", ".txt")
	if strings.Contains(streaming, "✻ Worked for") || !strings.Contains(done, "✻ Worked for") {
		t.Error("the pair is no longer a turn in flight and the same turn finished")
	}
	if Fingerprint(streaming) == Fingerprint(done) {
		t.Error("the streaming and finished screens share a fingerprint")
	}
}

// TestTmuxCodexClearedCapture is the trap codex_cleared was taken for.
// codex-cli 0.162.1 draws its header bare, so a cleared session's first line
// starts with ">" like a quoted transcript line, and it runs on the alternate
// screen, where a pane has no history: the screen and the screen with its
// history are the same bytes, and both must read as cleared.
func TestTmuxCodexClearedCapture(t *testing.T) {
	screen := readTmuxFixture(t, "codex_cleared", ".txt")
	all := readTmuxFixture(t, "codex_cleared", ".all.txt")
	if !strings.HasPrefix(screen, "\n  >_ OpenAI Codex (v0.162.1)\n") {
		t.Fatal("the capture no longer opens on a bare session header")
	}
	if !strings.Contains(screen, "Context 0% used") {
		t.Fatal("the capture no longer reports an empty context")
	}
	if all != screen {
		t.Error("the history capture differs from the screen; the pane was not on the alternate screen")
	}
	if !CodexScreenLooksCleared(screen) || !ClassifyCodexClearScreen(screen, all) {
		t.Errorf("a cleared session reads looks-cleared=%v cleared=%v",
			CodexScreenLooksCleared(screen), ClassifyCodexClearScreen(screen, all))
	}

	// Without the banner clause the header is a transcript line again.
	embedded, _ := PatternsFor("codex")
	clauses := codexClausesFor(embedded)
	if !clauses.transcriptMarker("  > quoted by the model") || clauses.transcriptMarker("  >_ OpenAI Codex (v0.162.1)") {
		t.Error("the banner exemption is not exactly the session header")
	}
	clauses.bannerRE = nil
	if clauses.screenLooksCleared(screen) {
		t.Error("the capture reads as cleared with no banner clause; it no longer poses the trap")
	}

	// No screen that still shows a turn, a prompt, or live work is cleared.
	// The bare composer of a new session is: it is the same screen.
	for _, fixture := range tmuxFixtures {
		if fixture.harness != "codex" {
			continue
		}
		text := readTmuxFixture(t, fixture.name, ".txt")
		want := fixture.name == "codex_cleared" || fixture.name == "codex_idle_bare_composer"
		if got := ClassifyCodexClearScreen(text, text); got != want {
			t.Errorf("%s: cleared = %v, want %v", fixture.name, got, want)
		}
	}
}
