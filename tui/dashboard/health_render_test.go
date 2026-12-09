package dashboard

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sglavoie/agentmux/tui/layout"
)

func TestHealthCompactLabelDistinguishesEmptyFromClean(t *testing.T) {
	if got := HealthCompactLabel(nil); got != "" {
		t.Fatalf("label for a reading that has not been built = %q, want empty", got)
	}
	if got := HealthOverall(nil); got != HealthOK {
		t.Fatalf("overall for an empty list = %s", got.Label())
	}
}

func TestHealthStateGlyphsAndLabelsAreDistinct(t *testing.T) {
	seen := map[string]HealthState{}
	for _, s := range []HealthState{HealthUnknown, HealthOK, HealthWarning, HealthFailed} {
		if prev, dup := seen[s.Glyph()]; dup {
			t.Fatalf("%s reuses the glyph of %s", s.Label(), prev.Label())
		}
		seen[s.Glyph()] = s
		if layout.Width(s.Glyph()) != 1 {
			t.Fatalf("%s glyph %q is %d cells wide, want 1", s.Label(), s.Glyph(), layout.Width(s.Glyph()))
		}
	}
	if HealthUnknown.attentionWeight() <= HealthOK.attentionWeight() {
		t.Fatal("an unrun check must outrank a clean one")
	}
	if HealthUnknown.attentionWeight() >= HealthWarning.attentionWeight() {
		t.Fatal("an unrun check must not outrank evidence of a problem")
	}
}

// The body wraps rather than truncating: half a remedy cannot be run and half an
// error supports a conclusion its second clause would have ruled out.
func TestHealthLinesWrapRatherThanTruncate(t *testing.T) {
	f := healthyFacts()
	f.HookErr = "read /home/user/.config/agent-mux/profiles/personal/settings.json: permission denied"

	in := HealthInput{Issues: BuildHealthIssues(f), Width: 34, Height: 100}
	lines := HealthLines(in)

	// Reassembly is whitespace-insensitive because that is exactly what wrapping
	// spends: every continuation row re-pays the indent, and a break taken at a
	// space consumes it. What must survive is the text, not its layout.
	joined := healthSqueeze(strings.Join(lines, ""))
	for _, want := range []string{f.HookErr, "amx config hooks-status"} {
		if !strings.Contains(joined, healthSqueeze(want)) {
			t.Fatalf("wrapped body dropped %q", want)
		}
	}
	for i, line := range lines {
		if w := layout.Width(ansi.Strip(line)); w > in.Width {
			t.Fatalf("line %d is %d cells wide at width %d: %q", i, w, in.Width, ansi.Strip(line))
		}
	}
	// A narrower box must produce at least as many lines: wrapping trades width
	// for height rather than dropping content.
	narrow := in
	narrow.Width = 24
	if len(HealthLines(narrow)) <= len(lines) {
		t.Fatalf("narrowing from %d to %d did not add lines (%d vs %d)",
			in.Width, narrow.Width, len(HealthLines(narrow)), len(lines))
	}
}

func TestHealthLinesRenderEverySourceWithABlankBetween(t *testing.T) {
	in := HealthInput{Issues: BuildHealthIssues(healthyFacts()), Width: 60, Height: 100}
	body := ansi.Strip(strings.Join(HealthLines(in), "\n"))

	for _, want := range []string{
		"Daemon — running",
		"profiles in sync",
		"Sessions — refreshed 1s ago",
		"Configuration — no deprecated keys",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing %q:\n%s", want, body)
		}
	}
	if got := strings.Count(body, "\n\n"); got != len(healthIssueOrder)-1 {
		t.Fatalf("got %d blank separators, want %d", got, len(healthIssueOrder)-1)
	}
}

func TestHealthLinesAdvertiseDismissalOnlyOnTheDismissibleIssue(t *testing.T) {
	f := healthyFacts()
	f.Deprecations = []HealthDeprecation{{Key: "accounts", Replacement: "profiles"}}
	in := HealthInput{Issues: BuildHealthIssues(f), Width: 60, Height: 100}

	body := ansi.Strip(strings.Join(HealthLines(in), "\n"))
	if !strings.Contains(body, "press d to dismiss this notice for the session") {
		t.Fatalf("live notice does not advertise the key:\n%s", body)
	}
	if !strings.Contains(body, "accounts → profiles") {
		t.Fatalf("notice does not name the key and its replacement:\n%s", body)
	}

	f.DeprecationsDismissed = true
	in.Issues = BuildHealthIssues(f)
	body = ansi.Strip(strings.Join(HealthLines(in), "\n"))
	if strings.Contains(body, "press d to dismiss") {
		t.Fatalf("dismissed notice still advertises the key:\n%s", body)
	}
	if !strings.Contains(body, "dismissed for this session") {
		t.Fatalf("dismissed notice does not say so:\n%s", body)
	}
	if !strings.Contains(body, "1 deprecated key") {
		t.Fatalf("dismissed notice lost its reading:\n%s", body)
	}
}

func TestRenderHealthWindowsTheBodyAndHeadsWithTheOverallReading(t *testing.T) {
	f := healthyFacts()
	f.DaemonAlive = false
	in := HealthInput{Issues: BuildHealthIssues(f), Width: 60, Height: 5}

	top := ansi.Strip(RenderHealth(in))
	if !strings.HasPrefix(top, "Health · daemon down") {
		t.Fatalf("heading = %q", strings.SplitN(top, "\n", 2)[0])
	}
	if strings.Contains(top, "▲") {
		t.Fatal("unscrolled body shows a top marker")
	}
	if !strings.Contains(top, "▼") {
		t.Fatal("clipped body shows no bottom marker")
	}

	in.Offset = 3
	mid := ansi.Strip(RenderHealth(in))
	if !strings.Contains(mid, "▲") {
		t.Fatal("scrolled body shows no top marker")
	}
}

func TestRenderHealthSaysSoWhenThereIsNothingToShow(t *testing.T) {
	out := ansi.Strip(RenderHealth(HealthInput{Width: 40, Height: 6}))
	if !strings.Contains(out, "(no health checks available)") {
		t.Fatalf("empty reading rendered as %q", out)
	}
	if strings.Contains(out, "all checks ok") {
		t.Fatal("an unbuilt reading claimed a clean bill of health")
	}
}

// Tmux rows kept through an outage make the Sessions source a warning on a
// tree that is otherwise fresh, in the outage's own words.
func TestHealthReportsKeptTmuxSessions(t *testing.T) {
	facts := healthyFacts()
	if state := healthStates(t, facts)[HealthIssueTopology]; state != HealthOK {
		t.Fatalf("healthy reading = %v; want ok", state)
	}
	facts.PortableErr = "tmux is not answering; showing the last 2 sessions listed (timeout)"
	issue := healthIssueByID(t, BuildHealthIssues(facts), HealthIssueTopology)
	if issue.State != HealthWarning || issue.Summary != facts.PortableErr || issue.Compact != "tmux sessions stale" || !issue.WantsAttention() {
		t.Fatalf("issue = %+v; want a warning carrying the outage", issue)
	}
}
