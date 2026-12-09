package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/layout"
)

// responsiveWidths is the same matrix tui/dashboard's band tests use: one width
// inside each preset plus both sides of both boundaries. Every whole-view
// assertion below walks it, because a preset that only overflows one cell from a
// boundary is invisible to a hand-picked narrow/wide pair.
var responsiveWidths = []int{36, 79, 80, 119, 120, 160}

// responsiveHeights covers a terminal short enough to force the list to its
// floor, one where the legend's height gate is the binding constraint, and one
// with room to spare.
var responsiveHeights = []int{10, 18, 40}

// responsiveRows is deliberately the hardest row set the dashboard has to place:
// two checkouts of one project (so the Families view has a summary and children
// to indent), a session with a blocking reason, an activity timer, dirty and
// clean branches, an operator profile far longer than the spacious cap, a title
// longer than any band's column, and a title whose leading grapheme is a
// two-cell pictograph. A width bug in any single field shows up here.
func responsiveRows() []session.RunningSession {
	return []session.RunningSession{
		{
			TabID: 1, TabNumber: 1, WindowID: 101,
			Base: "api-feat-x", Project: "api-feat-x",
			FamilyKey: "api", FamilyLabel: "api",
			Account: "engineering-platform", Profile: "engineering-platform",
			Harness:   harness.Claude,
			Directory: "/home/user/projects/worktrees/api-feat-x",
			Branch:    "amx/feat-x", Dirty: true,
			State: "key", Reason: "permission",
		},
		{
			TabID: 2, TabNumber: 2, WindowID: 102,
			Base: "api", Project: "api",
			FamilyKey: "api", FamilyLabel: "api",
			Account: "work", Profile: "work",
			Harness:   harness.Claude,
			Directory: "/home/user/projects/api",
			Branch:    "main",
			State:     "bolt",
		},
		{
			TabID: 3, TabNumber: 3, WindowID: 103,
			Base:      "an-unusually-long-project-title-that-no-band-can-hold",
			Project:   "an-unusually-long-project-title-that-no-band-can-hold",
			Account:   "personal",
			Profile:   "personal",
			Harness:   harness.Codex,
			Directory: "/home/user/projects/deeply/nested/checkout/long",
			State:     "bolt",
		},
		{
			TabID: 4, TabNumber: 4, WindowID: 104,
			Base: "🧬curator", Project: "🧬curator",
			Account: "personal", Profile: "personal",
			Harness:   harness.Codex,
			Directory: "/home/user/projects/🧬curator",
			Branch:    "amx/études-de-cas", Dirty: true,
			State: "check",
		},
	}
}

// responsiveModel returns a dashboard parked on the responsive fixture at a
// given size, view, and inspector intent.
//
// The boolean is intent, not outcome. It used to be the preview's single
// on/off bit, which a resize was allowed to clear; it now selects between the
// automatic default and an explicit hide, and whether a pane is actually drawn
// is left to the geometry the case is exercising. A caller asking for the
// inspector at 36 cells gets a queue-only dashboard, which is the case worth
// walking rather than one to skip.
func responsiveModel(width, height int, view dashboard.ViewMode, inspector bool) Model {
	m := loadSessions(testModel(), responsiveRows())
	m.listView = view
	m.rebuildItems()
	m.width = width
	m.height = height
	if inspector {
		m.inspectorDisplay = inspectorAutomatic
	} else {
		m.inspectorDisplay = inspectorHidden
	}
	scrollListToCursor(&m)
	return m
}

func responsiveCases(t *testing.T, fn func(t *testing.T, m Model)) {
	t.Helper()
	for _, view := range []struct {
		name string
		mode dashboard.ViewMode
	}{{"sessions", dashboard.ViewUrgency}, {"families", dashboard.ViewProjects}} {
		for _, width := range responsiveWidths {
			for _, height := range responsiveHeights {
				for _, inspector := range []bool{false, true} {
					name := view.name + "/w" + itoa(width) + "h" + itoa(height)
					if inspector {
						name += "/inspector"
					}
					t.Run(name, func(t *testing.T) {
						fn(t, responsiveModel(width, height, view.mode, inspector))
					})
				}
			}
		}
	}
}

// TestResponsiveViewFitsItsViewport is the overflow guard the whole presets
// change exists to keep true: whatever the band decided to draw, the composed
// frame is exactly the terminal's height and no line is wider than it. It runs
// the real render rather than a leaf so a field that fits its own allocation but
// not the row it is joined into still fails.
func TestResponsiveViewFitsItsViewport(t *testing.T) {
	t.Parallel()

	responsiveCases(t, func(t *testing.T, m Model) {
		lines := strings.Split(m.render(), "\n")
		if len(lines) != m.height {
			t.Fatalf("rendered %d lines, want exactly the viewport height %d", len(lines), m.height)
		}
		for i, line := range lines {
			if !utf8.ValidString(line) {
				t.Fatalf("line %d is not valid UTF-8: %q", i, line)
			}
			if w := layout.StyledWidth(line); w > m.width {
				t.Fatalf("line %d is %d cells wide, viewport is %d: %q",
					i, w, m.width, stripAnsi(line))
			}
		}
	})
}

// TestResponsiveListPaneFitsItsColumn narrows the previous assertion to the pane
// the band was actually chosen for. Under a horizontal split the composed line
// spans both panes, so a list column that overflowed into the divider would
// still fit the terminal; this is the assertion that catches it.
func TestResponsiveListPaneFitsItsColumn(t *testing.T) {
	t.Parallel()

	responsiveCases(t, func(t *testing.T, m Model) {
		g := dashboardGeometry(m)
		lines := layout.SectionLines(renderListAt(m, g.listWidth, g.listHeight))
		if len(lines) > g.listHeight {
			t.Fatalf("list pane rendered %d lines into a %d-line budget", len(lines), g.listHeight)
		}
		for i, line := range lines {
			if w := layout.StyledWidth(line); w > g.listWidth {
				t.Fatalf("list line %d is %d cells wide, column is %d: %q",
					i, w, g.listWidth, stripAnsi(line))
			}
		}
	})
}

// TestResponsiveSplitNeverStarvesTheListColumn pins the split fallback rule:
// a split is drawn only when the queue column still clears the compact row
// floor, so there is no width at which the operator trades a readable list for
// an inspector beside an elided one.
func TestResponsiveSplitNeverStarvesTheListColumn(t *testing.T) {
	t.Parallel()

	responsiveCases(t, func(t *testing.T, m Model) {
		g := dashboardGeometry(m)
		if !g.split || g.fullScreen {
			return
		}
		if g.listWidth < dashboard.MinRowWidth() {
			t.Fatalf("split left a %d-cell queue column, below the compact floor %d",
				g.listWidth, dashboard.MinRowWidth())
		}
		if g.listWidth+1+g.previewWidth > m.width {
			t.Fatalf("queue %d + divider + inspector %d exceeds the viewport %d",
				g.listWidth, g.previewWidth, m.width)
		}
	})
}

// TestResponsiveGeometryIsStableUnderRepeatedResolution is the anti-oscillation
// guard, and with the inspector it has a sharper edge than it did under the
// preview. The body-row floor the split is gated on is measured from a chrome
// budget that includes the footer, and the footer's own row count is decided by
// what it prints — so a token that asked whether the inspector fit would make
// resolution a fixpoint search rather than a computation. Resolving twice and
// demanding the same answer is how that shows up as a failure instead of as a
// flickering pane.
//
// It asserts nothing about a detail strip: there is no longer one. The two rows
// under the list that used to restate the selection's metadata were retired
// with dashboard `p`, because the inspector carries the same facts at every
// width and those rows cost two sessions the list could have shown.
func TestResponsiveGeometryIsStableUnderRepeatedResolution(t *testing.T) {
	t.Parallel()

	responsiveCases(t, func(t *testing.T, m Model) {
		first := dashboardGeometry(m)
		if second := dashboardGeometry(m); second != first {
			t.Fatalf("geometry is not deterministic: %+v then %+v", first, second)
		}
		if got := footerBudgetLines(m); got != footerBudgetLines(m) {
			t.Fatal("footer budget is not deterministic")
		}
		if got := listChromeLines(m); got != listChromeLines(m) {
			t.Fatal("list chrome budget is not deterministic")
		}
	})
}

// TestResponsiveBandsAndSplitGeometry is what survived the project rail's
// removal. The rail was the third vertical strip and the only pane whose
// visibility had a width threshold of its own, so what is left is the two-strip
// sum and the band the queue's own width falls into — the facts that decide what
// a session row is allowed to spell.
func TestResponsiveBandsAndSplitGeometry(t *testing.T) {
	t.Parallel()

	base := responsiveModel(160, 40, dashboard.ViewUrgency, false)

	bands := []struct {
		width int
		want  dashboard.Band
	}{{79, dashboard.BandCompact}, {100, dashboard.BandStandard}, {160, dashboard.BandSpacious}}
	for _, tc := range bands {
		m := base
		m.width = tc.width
		g := dashboardGeometry(m)
		if got := dashboard.BandFor(g.listWidth); got != tc.want {
			t.Errorf("terminal width %d produced list width %d band %v, want %v", tc.width, g.listWidth, got, tc.want)
		}
	}

	// Two vertical strips on one row: queue and inspector. The sum is the
	// assertion — an off-by-one in the divider is a column of the terminal
	// nobody owns, which the renderer would either leave blank or overrun.
	split := responsiveModel(240, 40, dashboard.ViewUrgency, true)
	sg := dashboardGeometry(split)
	if !sg.split || sg.fullScreen ||
		sg.listWidth+1+sg.previewWidth != split.width || sg.listWidth < 80 {
		t.Fatalf("queue/inspector geometry = %+v", sg)
	}

	// Full screen is the inspector alone: the queue column is gone, so nothing
	// but the pane owns the row.
	full := split
	full.inspectorDisplay = inspectorFullScreen
	if g := dashboardGeometry(full); !g.fullScreen || g.previewWidth != full.width {
		t.Fatalf("full-screen inspector geometry = %+v", g)
	}
}
