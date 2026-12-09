package tui

import (
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/tui/layout"
)

// hintTestPalette exercises the truncation engine with known priorities:
// two essential entries that must always survive and three droppable ones,
// two of which tie so the last-declared-first rule is observable.
var hintTestPalette = []footerEntry{
	{"enter", "view", footerSectionRow, footerAlways, footerPriorityEssential},
	{"a", "alpha", footerSectionRow, footerAlways, footerPriorityPrimary},
	{"b", "bravo", footerSectionRow, footerAlways, footerPrioritySecondary},
	{"c", "charlie", footerSectionRow, footerAlways, footerPrioritySecondary},
	{"esc", "back", footerSectionApp, footerAlways, footerPriorityEssential},
}

func hintText(lines []string) string {
	return stripAnsi(strings.Join(lines, "\n"))
}

func TestFooterHintLinesFitWideTerminal(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		palette []footerEntry
	}{
		{name: "session search", palette: sessionSearchFooterPalette},
		{name: "session view", palette: sessionViewFooterPalette},
		{name: "plan search", palette: planSearchFooterPalette},
		{name: "plan view", palette: planViewFooterPalette},
		{name: "worktrees", palette: worktreesFooterPalette},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines := footerHintLines(Model{width: 200}, tc.palette, 2)
			if len(lines) > 2 {
				t.Fatalf("palette rendered %d rows at width 200, want at most 2:\n%s", len(lines), hintText(lines))
			}
			if strings.Contains(hintText(lines), footerHintMore) {
				t.Fatalf("wide palette should not truncate; got %q", hintText(lines))
			}
		})
	}
}

func TestFooterHintPalettesAdvertiseModeHints(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		palette []footerEntry
		wants   []string
	}{
		{
			name:    "session search",
			palette: sessionSearchFooterPalette,
			wants: []string{"/ search", "h/p/r/m filters", "enter view", "c continue", "f fork",
				"w worktree", "H handoff", "E edit handoff", "d delete", "i ID", "Y path", "esc back"},
		},
		{
			name:    "session view",
			palette: sessionViewFooterPalette,
			wants: []string{"j/k up/down", "n/N match", "enter view message", "c continue", "f fork",
				"w worktree", "H handoff", "E edit handoff", "i ID", "y copy", "Y path", "esc back"},
		},
		{
			name:    "plan search",
			palette: planSearchFooterPalette,
			wants:   []string{"/ search", "r project", "enter view", "o sort", "O editor", "Y path", "esc back"},
		},
		{
			name:    "plan view",
			palette: planViewFooterPalette,
			wants:   []string{"/ refine query", "n/N match", "y copy", "Y path", "O editor", "esc back"},
		},
		{
			name:    "worktrees",
			palette: worktreesFooterPalette,
			wants:   []string{"/ filter", "o shell", "O editor", "Y path", "r refresh", "? help", "esc back"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The zero Model makes every context-dependent entry unavailable;
			// unavailable entries change style only, never presence.
			out := hintText(footerHintLines(Model{width: 400}, tc.palette, 2))
			for _, want := range tc.wants {
				if !strings.Contains(out, want) {
					t.Fatalf("palette = %q, want %q hint", out, want)
				}
			}
		})
	}
}

func TestFooterHintLinesDropsHighestPriorityFirst(t *testing.T) {
	t.Parallel()

	full := footerHintLines(Model{width: 500}, hintTestPalette, 1)
	if len(full) != 1 {
		t.Fatalf("wide render = %d rows, want 1:\n%s", len(full), hintText(full))
	}
	fullWidth := layout.StyledWidth(full[0])

	lines := footerHintLines(Model{width: fullWidth - 1}, hintTestPalette, 1)
	if len(lines) != 1 {
		t.Fatalf("truncated render = %d rows, want 1:\n%s", len(lines), hintText(lines))
	}
	out := hintText(lines)
	if strings.Contains(out, "c charlie") {
		t.Fatalf("last-declared tie should drop first; got %q", out)
	}
	for _, want := range []string{"enter view", "a alpha", "b bravo", "esc back", footerHintMore} {
		if !strings.Contains(out, want) {
			t.Fatalf("truncated palette = %q, want %q", out, want)
		}
	}
}

func TestFooterHintLinesNeverDropsEssentialEntries(t *testing.T) {
	t.Parallel()

	lines := footerHintLines(Model{width: 20}, hintTestPalette, 1)
	out := hintText(lines)
	for _, want := range []string{"enter view", "esc back", footerHintMore} {
		if !strings.Contains(out, want) {
			t.Fatalf("essential palette = %q, want %q", out, want)
		}
	}
	for _, gone := range []string{"a alpha", "b bravo", "c charlie"} {
		if strings.Contains(out, gone) {
			t.Fatalf("droppable entry %q survived at width 20: %q", gone, out)
		}
	}
}

func TestFooterHintLinesDegenerateWidth(t *testing.T) {
	t.Parallel()

	lines := footerHintLines(Model{width: 0}, hintTestPalette, 1)
	if len(lines) != 1 {
		t.Fatalf("width 0 render = %d rows, want the single unwrapped fallback:\n%s", len(lines), hintText(lines))
	}
	want := footerHintIndent + strings.Join([]string{
		"enter view", "a alpha", "b bravo", "c charlie", "esc back",
	}, footerHintSeparator)
	if got := hintText(lines); got != want {
		t.Fatalf("width 0 render = %q, want %q", got, want)
	}
}

// footerHintCharacterizations pins the exact physical rows every specialized
// palette renders at four widths: wide enough for a single row, narrow enough
// to wrap into the two-row budget, narrow enough to force drops, and the
// degenerate pre-WindowSizeMsg width that disables wrapping entirely. The zero
// Model makes every context-dependent entry unavailable, which is the state
// each mode paints before its data loads; availability changes styling only,
// never text or row count, which is pinned separately by
// TestFooterHintAvailabilityChangesStyleOnly.
//
// These rows were captured from the footerEntry-driven renderer that predates
// prioritizedFooterLines, so a diff here is a user-visible footer change rather
// than a refactor.
var footerHintCharacterizations = []struct {
	name    string
	entries []footerEntry
	width   int
	want    []string
}{
	{
		name:    "session search/210",
		entries: sessionSearchFooterPalette,
		width:   210,
		want: []string{
			"  / search · h/p/r/m filters · enter view · c continue · f fork · w worktree · H handoff · E edit handoff · d delete · i ID · Y path · ? help · esc back · j/k up/down · ctrl+d/u half · ctrl+f/b page",
			"  g/G top/bottom",
		},
	},
	{
		name:    "session search/90",
		entries: sessionSearchFooterPalette,
		width:   90,
		want: []string{
			"  / search · h/p/r/m filters · enter view · c continue · f fork · w worktree · H handoff",
			"  E edit handoff · d delete · i ID · Y path · esc back · j/k up/down · ? more",
		},
	},
	{
		name:    "session search/40",
		entries: sessionSearchFooterPalette,
		width:   40,
		want: []string{
			"  / search · enter view · c continue",
			"  f fork · esc back · ? more",
		},
	},
	{
		name:    "session search/0",
		entries: sessionSearchFooterPalette,
		width:   0,
		want: []string{
			"  / search · h/p/r/m filters · enter view · c continue · f fork · w worktree · H handoff · E edit handoff · d delete · i ID · Y path · ? help · esc back · j/k up/down · ctrl+d/u half · ctrl+f/b page · g/G top/bottom",
		},
	},
	{
		name:    "session view/200",
		entries: sessionViewFooterPalette,
		width:   200,
		want: []string{
			"  / refine query · j/k up/down · n/N match · enter view message · c continue · f fork · w worktree · H handoff · E edit handoff · i ID · y copy · Y path · ? help · esc back · ctrl+d/u half",
			"  ctrl+f/b page · g/G top/bottom",
		},
	},
	{
		name:    "session view/90",
		entries: sessionViewFooterPalette,
		width:   90,
		want: []string{
			"  / refine query · j/k up/down · n/N match · enter view message · c continue · f fork",
			"  w worktree · H handoff · E edit handoff · i ID · y copy · Y path · esc back · ? more",
		},
	},
	{
		name:    "session view/40",
		entries: sessionViewFooterPalette,
		width:   40,
		want: []string{
			"  enter view message · c continue",
			"  f fork · esc back · ? more",
		},
	},
	{
		name:    "session view/0",
		entries: sessionViewFooterPalette,
		width:   0,
		want: []string{
			"  / refine query · j/k up/down · n/N match · enter view message · c continue · f fork · w worktree · H handoff · E edit handoff · i ID · y copy · Y path · ? help · esc back · ctrl+d/u half · ctrl+f/b page · g/G top/bottom",
		},
	},
	{
		name:    "plan search/200",
		entries: planSearchFooterPalette,
		width:   200,
		want: []string{
			"  / search · r project filter · enter view · o sort · O editor · R run · Y path · ? help · esc back · j/k up/down · g/G top/bottom · ctrl+d/u half · ctrl+f/b page",
		},
	},
	{
		name:    "plan search/90",
		entries: planSearchFooterPalette,
		width:   90,
		want: []string{
			"  / search · r project filter · enter view · o sort · O editor · R run · Y path · ? help",
			"  esc back · j/k up/down · g/G top/bottom · ctrl+d/u half · ctrl+f/b page",
		},
	},
	{
		name:    "plan search/40",
		entries: planSearchFooterPalette,
		width:   40,
		want: []string{
			"  / search · enter view · o sort",
			"  O editor · esc back · ? more",
		},
	},
	{
		name:    "plan search/0",
		entries: planSearchFooterPalette,
		width:   0,
		want: []string{
			"  / search · r project filter · enter view · o sort · O editor · R run · Y path · ? help · esc back · j/k up/down · g/G top/bottom · ctrl+d/u half · ctrl+f/b page",
		},
	},
	{
		name:    "plan view/200",
		entries: planViewFooterPalette,
		width:   200,
		want: []string{
			"  / refine query · n/N match · y copy · Y path · O editor · ? help · esc back · j/k up/down · g/G top/bottom · ctrl+d/u half · ctrl+f/b page",
		},
	},
	{
		name:    "plan view/90",
		entries: planViewFooterPalette,
		width:   90,
		want: []string{
			"  / refine query · n/N match · y copy · Y path · O editor · ? help · esc back",
			"  j/k up/down · g/G top/bottom · ctrl+d/u half · ctrl+f/b page",
		},
	},
	{
		name:    "plan view/40",
		entries: planViewFooterPalette,
		width:   40,
		want: []string{
			"  / refine query · n/N match · y copy",
			"  Y path · O editor · esc back · ? more",
		},
	},
	{
		name:    "plan view/0",
		entries: planViewFooterPalette,
		width:   0,
		want: []string{
			"  / refine query · n/N match · y copy · Y path · O editor · ? help · esc back · j/k up/down · g/G top/bottom · ctrl+d/u half · ctrl+f/b page",
		},
	},
	{
		name:    "worktrees/200",
		entries: worktreesFooterPalette,
		width:   200,
		want: []string{
			"  / filter · enter reopen · o shell · O editor · v diff · L land · d remove · D delete branch · F forget · Y path · r refresh · ? help · esc back · j/k up/down · ctrl+d/u half · ctrl+f/b page",
			"  g/G top/bottom",
		},
	},
	{
		name:    "worktrees/90",
		entries: worktreesFooterPalette,
		width:   90,
		want: []string{
			"  / filter · enter reopen · o shell · O editor · v diff · L land · d remove",
			"  D delete branch · F forget · Y path · r refresh · esc back · j/k up/down · ? more",
		},
	},
	{
		name:    "worktrees/40",
		entries: worktreesFooterPalette,
		width:   40,
		want: []string{
			"  enter reopen · o shell · O editor",
			"  v diff · d remove · esc back · ? more",
		},
	},
	{
		name:    "worktrees/0",
		entries: worktreesFooterPalette,
		width:   0,
		want: []string{
			"  / filter · enter reopen · o shell · O editor · v diff · L land · d remove · D delete branch · F forget · Y path · r refresh · ? help · esc back · j/k up/down · ctrl+d/u half · ctrl+f/b page · g/G top/bottom",
		},
	},
	{
		name:    "asl runs/200",
		entries: aslRunsFooterPalette,
		width:   200,
		want: []string{
			"  enter/f focus · r respond · s stop · X abort · Y path · ? help · esc back · j/k up/down · ctrl+d/u half · ctrl+f/b page · g/G top/bottom",
		},
	},
	{
		name:    "asl runs/90",
		entries: aslRunsFooterPalette,
		width:   90,
		want: []string{
			"  enter/f focus · r respond · s stop · X abort · Y path · ? help · esc back · j/k up/down",
			"  ctrl+d/u half · ctrl+f/b page · g/G top/bottom",
		},
	},
	{
		name:    "asl runs/40",
		entries: aslRunsFooterPalette,
		width:   40,
		want: []string{
			"  enter/f focus · r respond · s stop",
			"  X abort · Y path · esc back · ? more",
		},
	},
	{
		name:    "asl runs/0",
		entries: aslRunsFooterPalette,
		width:   0,
		want: []string{
			"  enter/f focus · r respond · s stop · X abort · Y path · ? help · esc back · j/k up/down · ctrl+d/u half · ctrl+f/b page · g/G top/bottom",
		},
	},
	{
		name:    "asl response/200",
		entries: aslResponseFooterPalette,
		width:   200,
		want: []string{
			"  ctrl+s submit · tab editor/buttons · enter newline or button · ctrl+n/p question · esc keep & close",
		},
	},
	{
		name:    "asl response/90",
		entries: aslResponseFooterPalette,
		width:   90,
		want: []string{
			"  ctrl+s submit · tab editor/buttons · enter newline or button · ctrl+n/p question",
			"  esc keep & close",
		},
	},
	{
		name:    "asl response/40",
		entries: aslResponseFooterPalette,
		width:   40,
		want: []string{
			"  ctrl+s submit · tab editor/buttons",
			"  enter newline or button",
			"  ctrl+n/p question · esc keep & close",
		},
	},
	{
		name:    "asl response/0",
		entries: aslResponseFooterPalette,
		width:   0,
		want: []string{
			"  ctrl+s submit · tab editor/buttons · enter newline or button · ctrl+n/p question · esc keep & close",
		},
	},
}

func TestFooterHintPaletteCharacterization(t *testing.T) {
	t.Parallel()

	for _, tc := range footerHintCharacterizations {
		t.Run(tc.name, func(t *testing.T) {
			lines := footerHintLines(Model{width: tc.width}, tc.entries, footerHintMaxLines)
			if len(lines) != len(tc.want) {
				t.Fatalf("rendered %d physical rows, want %d:\n%s", len(lines), len(tc.want), hintText(lines))
			}
			for i, want := range tc.want {
				if got := stripAnsi(lines[i]); got != want {
					t.Fatalf("row %d = %q, want %q", i, got, want)
				}
			}
		})
	}
}
