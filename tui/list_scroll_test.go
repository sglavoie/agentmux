package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/layout"
)

// scrollModel returns a baseline Model parked in ModeList with a generous
// height so the legend renders and footerBudgetLines reports the non-preview
// default. Tests override individual fields to flip a single chrome element
// or shrink the viewport.
func scrollModel() Model {
	m := testModel()
	m.height = 40
	m.width = 100
	return m
}

func TestListChromeLines_BaselineModeList(t *testing.T) {
	t.Parallel()

	m := scrollModel()
	footerLines := footerBudgetLines(m)
	if renderedLines := len(rootFooterLines(m)); footerLines != renderedLines {
		t.Fatalf("footer budget = %d, rendered footer rows = %d", footerLines, renderedLines)
	}
	// Baseline: header(1) + spacer(1) + padding row(1) + the measured footer
	// + the feedback row(1). Nothing sits below the list any more: the
	// selected-item strip that used to be charged here is gone, and what it
	// carried is in the inspector beside the list instead — which costs columns
	// rather than rows and so appears in no height budget. The legend and the
	// deprecation banner that used to be charged above the list are gone too.
	got := listChromeLines(m)
	want := 1 + 1 + 1 + footerLines + statusBarLines
	if got != want {
		t.Errorf("baseline chrome: got %d want %d", got, want)
	}
}

// TestListFooterBudgetMatchesRenderedRowsAcrossStates pins the fixed point the
// layout math depends on: the position fragment depends on the list height,
// which depends on the footer height, which depends on the position fragment.
// The budget must therefore measure the same capped output the renderer emits —
// at every width, because the cap only binds once the palette overflows.
func TestListFooterBudgetMatchesRenderedRowsAcrossStates(t *testing.T) {
	t.Parallel()

	for _, width := range []int{0, 79, 80, 119, 120, 160} {
		base := scrollModel()
		base.width = width
		base.height = 18
		base.filtered = makeRowsForScroll(20)
		base.rebuildItems()

		empty := base
		empty.filtered = nil
		empty.rebuildItems()
		filtered := base
		filtered.activeFilter = dashboard.Filter{Substrings: []string{"api"}}
		// The inspector's three display states are three different footers: the
		// split and the hidden queue draw the same one with a different `i` label
		// and a different tab gloss, and full screen draws none at all. Each has
		// to measure what it renders.
		hidden := base
		hidden.inspectorDisplay = inspectorHidden
		fullScreen := base
		fullScreen.inspectorDisplay = inspectorFullScreen

		for _, tc := range []struct {
			name string
			m    Model
		}{
			{name: "overflowing list", m: base},
			{name: "empty list", m: empty},
			{name: "active filter", m: filtered},
			{name: "inspector hidden", m: hidden},
			{name: "inspector full screen", m: fullScreen},
		} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, width), func(t *testing.T) {
				got := footerBudgetLines(tc.m)
				want := len(rootFooterLines(tc.m))
				if got != want {
					t.Fatalf("footer budget = %d, rendered footer rows = %d", got, want)
				}
				if width > 0 && dashboard.BandFor(width) != dashboard.BandCompact && got > footerHintMaxLines {
					t.Fatalf("budget measured %d rows, above the %d-row cap", got, footerHintMaxLines)
				}
			})
		}
	}
}

// The quiet header is one line whatever the health reading says. That is the
// point of consolidating the pips, their hint strip, and the deprecation banner
// into a single indicator: a condition arriving or clearing used to move every
// row of the list, so a degrading daemon reflowed the thing the operator was
// reading.
func TestListChromeLines_HeaderIsOneLineInEveryHealthState(t *testing.T) {
	t.Parallel()

	base := scrollModel()
	base.width = 120
	baseline := listChromeLines(base)
	now := time.Now()

	for _, tc := range []struct {
		name  string
		apply func(Model) Model
	}{
		{"deprecated config keys", func(m Model) Model {
			m.deprecations = []config.Deprecation{{Key: "foo", Replacement: "bar"}}
			return m
		}},
		{"daemon down and hooks drifted", func(m Model) Model {
			m.daemonAlive = false
			m.daemonHealthCheckedAt = now
			m.hookHealth = commands.HookHealth{Drifted: []string{"work"}}
			m.hookHealthCheckedAt = now
			return m
		}},
		{"everything clean and observed", func(m Model) Model {
			m.daemonAlive = true
			m.daemonHealthCheckedAt = now
			m.hookHealth = commands.HookHealth{InSync: []string{"work"}}
			m.hookHealthCheckedAt = now
			return m
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.apply(base)
			if rows := len(layout.SectionLines(renderHeader(m))); rows != 1 {
				t.Errorf("header rows = %d, want 1", rows)
			}
			if got := listChromeLines(m); got != baseline {
				t.Errorf("chrome lines = %d, want the baseline %d", got, baseline)
			}
		})
	}
}

func TestListChromeLines_ChipsAddOneLine(t *testing.T) {
	t.Parallel()

	m := scrollModel()
	base := listChromeLines(m)
	m.activeFilter = dashboard.Filter{Substrings: []string{"api"}}
	got := listChromeLines(m)
	if got != base+1 {
		t.Errorf("with chips: got %d want %d", got, base+1)
	}
}

func TestListChromeLines_SpacerDropsOutsideModeList(t *testing.T) {
	t.Parallel()

	m := scrollModel()
	listFooterLines := footerBudgetLines(m)
	base := listChromeLines(m)
	// Outside ModeList the spacer line is not emitted; the footer
	// also flips back to its default but for this test we only assert the
	// spacer delta by holding everything else constant.
	m.mode = ModeHelp
	got := listChromeLines(m)
	want := base - 1 - listFooterLines + footerBudgetLines(m)
	if got != want {
		t.Errorf("spacer outside ModeList: got %d want %d", got, want)
	}
}

func TestListVisibleHeight_PreviewOffSubtractsChrome(t *testing.T) {
	t.Parallel()

	m := scrollModel()
	chrome := listChromeLines(m)
	want := m.height - chrome
	if got := listVisibleHeight(m); got != want {
		t.Errorf("preview off: got %d want %d", got, want)
	}
}

// TestListVisibleHeight_SplitInspectorKeepsTheWholePaneHeight is the height half
// of the side-by-side split. The inspector takes columns from the list, never
// rows: both panes are drawn to the same height, so the queue's visible budget
// beside an inspector is exactly the budget it has without one. A split that
// shortened the list would be the vertical preview this replaced.
func TestListVisibleHeight_SplitInspectorKeepsTheWholePaneHeight(t *testing.T) {
	t.Parallel()

	m := scrollModel()
	m.width = 160
	m.cfg.Defaults.Preview = config.PreviewConfig{Direction: "horizontal", Ratio: 0.5}
	requireInspector(t, m)

	footerLines := footerBudgetLines(m)
	want := m.height - chromeAboveListLines(m) - 1 - footerLines - statusBarLines
	if got := listVisibleHeight(m); got != want {
		t.Errorf("split inspector: got %d want %d", got, want)
	}

	// And the same model with the inspector hidden answers the same number, which
	// is the claim above said from the other side.
	hidden := m
	hidden.inspectorDisplay = inspectorHidden
	if got := listVisibleHeight(hidden); got != want {
		t.Errorf("hiding the inspector changed the list height: got %d want %d", got, want)
	}
}

// TestListVisibleHeight_FullScreenInspectorLeavesTheListNothing is the other
// end. Full screen is not a wider split; the queue is not drawn at all, so its
// height question has no pane behind it and the geometry keeps the list's own
// dimensions untouched rather than clamping them to zero — which is what lets
// the cursor and the scroll offset survive the round trip.
func TestListVisibleHeight_FullScreenInspectorLeavesTheListNothing(t *testing.T) {
	t.Parallel()

	m := scrollModel()
	m.width = 160
	m.filtered = makeRowsForScroll(20)
	m.rebuildItems()
	m.cursor = 12
	scrollListToCursor(&m)
	before := m.listOffset

	split := dashboardGeometry(m)
	m.inspectorDisplay = inspectorFullScreen
	full := dashboardGeometry(m)

	// Rows, and only rows. The scroll offset is an index into a row budget, so
	// the height is what has to survive; the width the undrawn queue is handed
	// is arbitrary and the assertion deliberately says nothing about it.
	if full.listHeight != split.listHeight {
		t.Errorf("full screen resized the row budget of the queue it stopped drawing: %d, want %d",
			full.listHeight, split.listHeight)
	}
	if !full.fullScreen {
		t.Error("geometry did not report a full-screen inspector")
	}
	if m.cursor != 12 || m.listOffset != before {
		t.Errorf("entering full screen moved the selection: cursor=%d offset=%d, want 12/%d",
			m.cursor, m.listOffset, before)
	}
}

func TestListVisibleHeight_FloorAtListMinVisible(t *testing.T) {
	t.Parallel()

	m := scrollModel()
	m.height = 2 // chrome wildly exceeds the height
	if got := listVisibleHeight(m); got != listMinVisible {
		t.Errorf("floor: got %d want %d", got, listMinVisible)
	}
}

func TestClampListOffset_PinsToValidRange(t *testing.T) {
	t.Parallel()

	m := scrollModel()
	m.height = 15 // small enough that total > visible budget
	m.filtered = makeRowsForScroll(40)
	m.rebuildItems()

	visible := listVisibleHeight(m)
	maxOffset := len(m.filtered) - visible
	if maxOffset <= 0 {
		t.Fatalf("test fixture must keep total > visible: total=%d visible=%d",
			len(m.filtered), visible)
	}

	// Offset above max collapses to max.
	m.listOffset = maxOffset + 7
	clampListOffset(&m)
	if m.listOffset != maxOffset {
		t.Errorf("over-max: got %d want %d", m.listOffset, maxOffset)
	}

	// Negative offset clamps to 0.
	m.listOffset = -5
	clampListOffset(&m)
	if m.listOffset != 0 {
		t.Errorf("negative offset: got %d want 0", m.listOffset)
	}
}
