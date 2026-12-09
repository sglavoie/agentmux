package tui

import (
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/layout"
)

// TestProjectSelectorIsAlwaysOfferedInTheHeader is the header half of the
// switcher's "no geometry" claim. The rail's control appeared and disappeared
// with the strip it toggled, and reconciling that against the body's own
// visibility rule was the bug this matrix was written for. An overlay costs the
// body no columns, so the scope is unconditional.
//
// What the header states is the SCOPE, not the key that changes it: the key is
// named once, by the footer, and a header that repeated it would be the
// duplication the quiet chrome exists to remove. The scope stays a click target,
// which is what keeps the control reachable without the wording.
func TestProjectSelectorIsAlwaysOfferedInTheHeader(t *testing.T) {
	t.Parallel()

	for width := 90; width <= 200; width++ {
		for height := 8; height <= 30; height++ {
			m := responsiveModel(width, height, dashboard.ViewUrgency, true)
			header := stripAnsi(layout.SectionLines(renderHeader(m))[0])
			if !strings.Contains(header, "all projects") {
				t.Fatalf("%dx%d header omits the scope: %q", width, height, header)
			}
			if strings.Contains(header, keyProjectSwitcher+": ") {
				t.Fatalf("%dx%d header repeats the switcher key the footer names: %q", width, height, header)
			}
			var clickable bool
			for _, hit := range renderHeaderWithHits(m).hits {
				if hit.kind == mouseHitProjectSwitcher {
					clickable = true
				}
			}
			if !clickable {
				t.Fatalf("%dx%d scope is not a click target", width, height)
			}
		}
	}

	// An applied scope is named by the control rather than implied by it.
	m := responsiveModel(106, 9, dashboard.ViewUrgency, true)
	m.activeFilter = dashboard.Parse("#api")
	header := stripAnsi(layout.SectionLines(renderHeader(m))[0])
	if !strings.Contains(header, "api") {
		t.Fatalf("applied scope missing from header: %q", header)
	}

	// And the key itself is on screen in the footer, once there is room for it:
	// it is a primary-band hint, so a narrow row sheds it like any other and the
	// help sheet keeps it.
	wide := responsiveModel(160, 24, dashboard.ViewUrgency, true)
	if got := stripAnsi(rootFooterLines(wide)[0]); !strings.Contains(got, keyProjectSwitcher+" projects") {
		t.Fatalf("footer does not name the switcher key: %q", got)
	}
}

// TestResponsiveInspectorDrawsExactlyWhatItReserved is the budget/render
// agreement the detail strip's used to be. The strip is gone, and the pane that
// replaced it is charged against the same body-row budget the queue is, so the
// claim transfers rather than disappearing: whatever dashboardGeometry handed
// the inspector is what the inspector has to fill, to the row and to the cell.
//
// A pane that under-drew would leave the composed frame short of the viewport;
// one that over-drew would push the footer off the bottom of a terminal the
// scroll math had already clamped the cursor against.
func TestResponsiveInspectorDrawsExactlyWhatItReserved(t *testing.T) {
	t.Parallel()

	responsiveCases(t, func(t *testing.T, m Model) {
		g := dashboardGeometry(m)
		if !g.split {
			return
		}
		lines := layout.SectionLines(renderPreviewPane(m, g.previewWidth, g.previewHeight))
		if len(lines) > g.previewHeight {
			t.Fatalf("inspector drew %d rows against a reservation of %d", len(lines), g.previewHeight)
		}
		for i, line := range lines {
			if w := layout.StyledWidth(line); w > g.previewWidth {
				t.Fatalf("inspector line %d is %d cells wide, column is %d: %q",
					i, w, g.previewWidth, stripAnsi(line))
			}
		}
	})
}

// TestResponsiveChromeBudgetMatchesRenderedChrome walks the height budget against
// what the renderer actually emits above and below the list. Every term is
// render-and-measure now, so a chrome element that grew a line without telling
// the budget is a mismatch here rather than a clipped footer at run time.
func TestResponsiveChromeBudgetMatchesRenderedChrome(t *testing.T) {
	t.Parallel()

	responsiveCases(t, func(t *testing.T, m Model) {
		above := len(layout.SectionLines(renderHeader(m))) +
			len(layout.SectionLines(renderChips(m, m.width))) +
			1 /* spacer */
		if got := chromeAboveListLines(m); got != above {
			t.Fatalf("chrome above the list: budget %d, rendered %d", got, above)
		}
		if got, want := footerBudgetLines(m), len(rootFooterLines(m)); got != want {
			t.Fatalf("footer budget %d, rendered footer rows %d", got, want)
		}
		// Nothing is drawn between the panes and the padding row, so the total
		// chrome charge is exactly what is above the list plus what is below the
		// footer. A reintroduced strip that charged rows without rendering them
		// would move the cursor off the bottom of the window it was clamped to.
		if got, want := listChromeLines(m), above+dashboardPaddingLines+len(rootFooterLines(m))+statusBarLines; got != want {
			t.Fatalf("total chrome budget %d, rendered chrome %d", got, want)
		}
	})
}

// TestResponsiveCursorStaysVisibleInShortTerminals is the cursor/scroll check
// the brief calls for: after jumping to the last item in a terminal too short to
// show the whole list, the offset the scroll math settled on has to place the
// cursor inside the window the renderer was given.
func TestResponsiveCursorStaysVisibleInShortTerminals(t *testing.T) {
	t.Parallel()

	responsiveCases(t, func(t *testing.T, m Model) {
		m.filtered = makeRowsForScroll(40)
		m.rebuildItems()
		for _, cursor := range []int{0, 1, m.listItemCount() / 2, m.listItemCount() - 1} {
			m.cursor = cursor
			scrollListToCursor(&m)
			visible := listVisibleHeight(m)
			if visible != dashboardGeometry(m).listHeight {
				t.Fatalf("cursor %d: scroll window %d disagrees with the rendered list height %d",
					cursor, visible, dashboardGeometry(m).listHeight)
			}
			if m.listOffset < 0 || m.listOffset > m.cursor {
				t.Fatalf("cursor %d: offset %d does not contain the cursor", cursor, m.listOffset)
			}
			cost := listLineCost(&m, m.listOffset, m.cursor, listShowsGroupHeadings(&m))
			if cost > visible {
				t.Fatalf("cursor %d: reaching it costs %d rows in a %d-row window",
					cursor, cost, visible)
			}
			// The renderer must not draw more rows than the scroll math budgeted
			// for, or the frame it produces contradicts the offset it was given.
			g := dashboardGeometry(m)
			if n := len(layout.SectionLines(renderListAt(m, g.listWidth, g.listHeight))); n > visible {
				t.Fatalf("cursor %d: renderer drew %d rows into a %d-row window", cursor, n, visible)
			}
		}
	})
}

// TestCompactFooterIsOneRowAndKeepsTheRequiredTokens pins the compact footer's
// whole contract in one place: a single physical row, the four controls an
// operator cannot navigate without in one spelling or the other, and no
// truncation of the required set at any width the dashboard claims to support.
func TestCompactFooterIsOneRowAndKeepsTheRequiredTokens(t *testing.T) {
	t.Parallel()

	// Each required control, in the labelled spelling and the bare-key one the
	// row falls back to. The row must carry one of the two for every control.
	required := [][2]string{
		{"j/k up/down", "j/k"},
		{"enter open", "↵"},
		{": commands", ":"},
		{"? help", "?"},
	}
	for _, width := range []int{dashboard.MinRowWidth(), 36, 60, 79} {
		t.Run("w"+itoa(width), func(t *testing.T) {
			m := responsiveModel(width, 24, dashboard.ViewUrgency, false)
			lines := rootFooterLines(m)
			if len(lines) != 1 {
				t.Fatalf("compact footer rendered %d rows, want exactly 1: %q", len(lines), lines)
			}
			plain := stripAnsi(lines[0])
			if strings.Contains(plain, "…") {
				t.Fatalf("compact footer elided a required control: %q", plain)
			}
			for _, spellings := range required {
				if !strings.Contains(plain, spellings[0]) && !strings.Contains(plain, spellings[1]) {
					t.Errorf("compact footer %q carries neither %q nor %q",
						plain, spellings[0], spellings[1])
				}
			}
			if w := layout.StyledWidth(lines[0]); w > width {
				t.Fatalf("compact footer is %d cells wide, viewport is %d: %q", w, width, plain)
			}
		})
	}
}

// TestCompactFooterFallsBackWholesaleRatherThanMixingSpellings pins the
// all-or-nothing rule. A row that spelled the first two controls out and
// shortened the rest would read as a ranking the four do not have.
func TestCompactFooterFallsBackWholesaleRatherThanMixingSpellings(t *testing.T) {
	t.Parallel()

	for _, width := range []int{dashboard.MinRowWidth(), 24, 36, 48, 60, 79} {
		m := responsiveModel(width, 24, dashboard.ViewUrgency, false)
		plain := stripAnsi(rootFooterLines(m)[0])
		labelled := strings.Contains(plain, "j/k up/down")
		for _, label := range []string{"enter open", ": commands", "? help"} {
			if strings.Contains(plain, label) != labelled {
				t.Errorf("width %d: footer %q mixes labelled and bare spellings", width, plain)
			}
		}
		// Optional tokens ride the same spelling and are appended whole.
		for _, optional := range [][2]string{{"v view", "v"}, {"q quit", "q"}} {
			head := optional[0][:len(optional[0])-1]
			if strings.Contains(plain, head) && !strings.Contains(plain, optional[0]) {
				t.Errorf("width %d: footer %q carries a partial optional token %q",
					width, plain, optional[0])
			}
		}
	}
}

// TestStandardAndSpaciousOutspendCompactWithinTwoRows is the complement: the
// standard and spacious bands are capped too, but at two rows rather than one,
// and they spend that budget on the labelled palette rather than on the compact
// row's abbreviations. Extra width buys more of the palette, never a third row.
func TestStandardAndSpaciousOutspendCompactWithinTwoRows(t *testing.T) {
	t.Parallel()

	compact := rootFooterLines(responsiveModel(70, 30, dashboard.ViewUrgency, false))
	if len(compact) != 1 {
		t.Fatalf("compact band spent %d rows, want exactly 1: %q", len(compact), stripAnsi(strings.Join(compact, " / ")))
	}

	prev := 0
	for _, width := range []int{80, 119, 120, 160} {
		m := responsiveModel(width, 30, dashboard.ViewUrgency, false)
		rows := rootFooterLines(m)
		if len(rows) < 1 || len(rows) > footerHintMaxLines {
			t.Errorf("width %d: footer spent %d rows, want 1..%d", width, len(rows), footerHintMaxLines)
		}
		plain := stripAnsi(strings.Join(rows, " "))
		// The labelled spelling, not the compact row's `j/k move` / bare keys.
		for _, want := range []string{"j/k up/down", "a actions", ": commands", "/ filter", "? help"} {
			if !strings.Contains(plain, want) {
				t.Errorf("width %d: footer is missing essential %q: %q", width, want, plain)
			}
		}
		// Wider terminals reveal strictly more of the palette. Counting
		// separators counts hints without naming which ones a width affords.
		hints := strings.Count(plain, strings.TrimSpace(footerHintSeparator))
		if hints < prev {
			t.Errorf("width %d carries fewer hints (%d) than the narrower band did (%d): %q",
				width, hints, prev, plain)
		}
		prev = hints
	}
}

// TestHeaderNamesTheActiveView is the orientation the compact band costs the
// most: with group borders and half the row fields gone, the header line is the
// only thing left saying which projection the list is under.
func TestHeaderNamesTheActiveView(t *testing.T) {
	t.Parallel()

	for _, view := range []dashboard.ViewMode{dashboard.ViewUrgency, dashboard.ViewProjects} {
		for _, width := range responsiveWidths {
			m := responsiveModel(width, 30, view, false)
			header := stripAnsi(layout.SectionLines(renderHeader(m))[0])
			if !strings.Contains(header, view.String()) {
				t.Errorf("width %d: header %q does not name the %s view", width, header, view)
			}
		}
	}
}
