package tui

import (
	"regexp"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/dashboard"
)

func TestStateGroupClassification(t *testing.T) {
	t.Parallel()

	now := time.Now()
	threshold := 5 * time.Minute

	cases := []struct {
		name     string
		state    string
		unseen   bool
		windowID int
		activity map[int]time.Time
		want     int
	}{
		{
			name:     "key state always attention regardless of activity",
			state:    "key",
			windowID: 1,
			activity: map[int]time.Time{1: now.Add(-time.Hour)}, // stale
			want:     0,
		},
		{
			// An unseen stop is the one the feature exists for: the turn
			// finished and nobody has looked at it yet.
			name:     "unseen stop is Needs Attention",
			state:    "stop",
			unseen:   true,
			windowID: 2,
			want:     0,
		},
		{
			// The demotion that makes Needs Attention drain. Stale activity is
			// irrelevant — seenness alone decides.
			name:     "seen stop is Idle",
			state:    "stop",
			windowID: 13,
			activity: map[int]time.Time{13: now.Add(-time.Minute)}, // fresh, ignored
			want:     2,
		},
		{
			// The unseen bit only ever means anything on stop; a non-resting
			// icon is classified by its name whatever the bit says. The daemon
			// clears it on every non-stop publish, so this pairing is defensive.
			name:     "unseen is ignored on a non-stop state",
			state:    "bolt",
			unseen:   true,
			windowID: 14,
			want:     1,
		},
		{
			// The inversion in action: no daemon behind a row leaves Unseen at
			// its zero value, and zero means seen, so the row demotes quietly
			// rather than pinning Needs Attention open.
			name:     "unknown legacy state stays Idle even when unseen",
			state:    "sparkle",
			unseen:   true,
			windowID: 15,
			want:     2,
		},
		{
			name:     "bolt state always active",
			state:    "bolt",
			windowID: 3,
			activity: map[int]time.Time{3: now.Add(-time.Hour)}, // ignored
			want:     1,
		},
		{
			name:     "empty state with recent activity is Active",
			state:    "",
			windowID: 4,
			activity: map[int]time.Time{4: now.Add(-time.Minute)},
			want:     1,
		},
		{
			name:     "empty state with stale activity is Idle",
			state:    "",
			windowID: 5,
			activity: map[int]time.Time{5: now.Add(-time.Hour)},
			want:     2,
		},
		{
			name:     "empty state with no activity record is Active",
			state:    "",
			windowID: 6,
			activity: nil,
			want:     1,
		},
		{
			name:     "empty state, nil map, no record for this window is Active",
			state:    "",
			windowID: 7,
			activity: map[int]time.Time{99: now}, // record for different window
			want:     1,
		},
		{
			name:     "warning state classified as Active",
			state:    "warning",
			windowID: 8,
			want:     1,
		},
		{
			name:     "error state classified as Needs Attention",
			state:    "error",
			windowID: 12,
			want:     0,
		},
		{
			// Regression: subagent (🤖) used to fall into the "unknown" branch
			// and end up in Idle, hiding actively-running sessions.
			name:     "subagent state classified as Active",
			state:    "subagent",
			windowID: 9,
			want:     1,
		},
		{
			// Regression: compact (🌀) used to fall into the "unknown" branch
			// and end up in Idle, hiding sessions mid-context-compaction.
			name:     "compact state classified as Active",
			state:    "compact",
			windowID: 10,
			want:     1,
		},
		{
			// Regression: question (❓) is an elicitation prompt and the user
			// must respond — it belongs in Needs Attention, not Idle.
			name:     "question state classified as Needs Attention",
			state:    "question",
			windowID: 11,
			want:     0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := session.RunningSession{State: tc.state, Unseen: tc.unseen, WindowID: tc.windowID}
			got := dashboard.StateGroup(s, tc.activity, threshold)
			if got != tc.want {
				t.Errorf("dashboard.StateGroup(%q, unseen=%v, win=%d) = %d, want %d", tc.state, tc.unseen, tc.windowID, got, tc.want)
			}
		})
	}
}

func TestStateGroupZeroThreshold(t *testing.T) {
	t.Parallel()

	// A zero threshold disables the staleness check; empty-state sessions
	// with any activity record should still classify as Active.
	s := session.RunningSession{State: "", WindowID: 1}
	activity := map[int]time.Time{1: time.Now().Add(-time.Hour)}
	got := dashboard.StateGroup(s, activity, 0)
	if got != 1 {
		t.Errorf("expected Active (1) with zero threshold, got %d", got)
	}
}

// ansiRE strips ANSI CSI escape sequences from a Lipgloss-rendered row so
// we can compare visual offsets independent of styling.
var ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// terminalWidth approximates how many cells a string consumes when printed to
// a real terminal. Unlike go-runewidth, uniseg accounts for VS-16 selecting the
// two-cell emoji presentation of glyphs such as "⚠️".
func terminalWidth(s string) int {
	return uniseg.StringWidth(s)
}

// stripAnsi removes ANSI CSI escape sequences from a Lipgloss-rendered
// string so tests can assert against the visible content.
func stripAnsi(s string) string {
	return ansiRE.ReplaceAllString(s, "")
}
