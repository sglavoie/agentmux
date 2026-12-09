package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/layout"
)

// TestListFooterIsOneRowAtEveryWidth asserts the dashboard footer never grows a
// second physical row. It replaces the jump-chord budget test: the chord had a
// footer of its own that could spend two rows, and both the chord and that
// second row are retired. The widths are the band boundaries — one below and one
// at each — because the footer picks its vocabulary per band and a regression
// would land on the edge rather than in the middle.
func TestListFooterIsOneRowAtEveryWidth(t *testing.T) {
	t.Parallel()

	for _, width := range []int{79, 80, 119, 120, 160} {
		m := withListRows(Model{mode: ModeList, width: width, height: 24},
			session.RunningSession{Base: "a", State: "key", Account: "w"})
		rows := listFooterRows(m)
		if len(rows) != 1 {
			t.Errorf("width %d: footer spent %d rows, want exactly 1:\n%s", width, len(rows), strings.Join(rows, "\n"))
			continue
		}
		out := stripAnsi(rows[0])
		// The chord's vocabulary must not survive anywhere in the footer: these
		// are the three fragments only the pending-bracket row ever printed.
		for _, retired := range []string{"jump next:", "jump prev:", "esc cancels"} {
			if strings.Contains(out, retired) {
				t.Errorf("width %d: retired chord fragment %q still in the footer: %q", width, retired, out)
			}
		}
	}
}

// TestListFooterReclaimsListCapacity asserts the capped footer hands its saved
// rows to the list rather than merely hiding output. The two sizes are the ones
// the acceptance brief names: a standard 80×24 and a spacious 120×32.
func TestListFooterReclaimsListCapacity(t *testing.T) {
	t.Parallel()

	for _, size := range []struct{ w, h int }{{80, 24}, {120, 32}} {
		m := scrollModel()
		m.width, m.height = size.w, size.h
		m.filtered = makeRowsForScroll(40)
		m.rebuildItems()

		footerRows := len(rootFooterLines(m))
		if footerRows > footerHintMaxLines {
			t.Errorf("%dx%d: footer spent %d rows, want at most %d", size.w, size.h, footerRows, footerHintMaxLines)
		}
		if got := footerBudgetLines(m); got != footerRows {
			t.Errorf("%dx%d: layout budgeted %d footer rows but %d were rendered", size.w, size.h, got, footerRows)
		}

		// The list pane must actually receive the difference: chrome is the
		// terminal height minus the visible list, so a footer that shrank without
		// the list growing would show up here as unchanged capacity.
		visible := listVisibleHeight(m)
		if visible != size.h-listChromeLines(m) {
			t.Errorf("%dx%d: visible=%d does not account for chrome=%d", size.w, size.h, visible, listChromeLines(m))
		}
		rendered := len(strings.Split(strings.TrimRight(stripAnsi(renderListAt(m, m.width, visible)), "\n"), "\n"))
		if rendered != visible {
			t.Errorf("%dx%d: list rendered %d rows into a %d-row pane", size.w, size.h, rendered, visible)
		}
	}
}

func TestListFooterHasNoSpacerAndZebraRowsSpanViewport(t *testing.T) {
	t.Parallel()

	const width = 110
	m := withListRows(Model{mode: ModeList, width: width}, session.RunningSession{State: "bolt"})

	rendered := renderFooter(m)
	plainLines := strings.Split(stripAnsi(rendered), "\n")
	if len(plainLines) != 1 {
		t.Fatalf("expected one dashboard footer row, got %d:\n%s", len(plainLines), stripAnsi(rendered))
	}
	for i, line := range plainLines {
		if strings.TrimSpace(line) == "" {
			t.Fatalf("unexpected blank footer row %d in:\n%s", i, stripAnsi(rendered))
		}
	}
	if !strings.Contains(plainLines[0], "j/k up/down") {
		t.Fatalf("expected navigation to lead the footer, got %q", plainLines[0])
	}

	assertZebraFooterRows(t, rendered, width)
}

func TestRootFootersHaveZebraRows(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		m    Model
	}{
		{name: "dashboard list", m: Model{mode: ModeList, width: 72}},
		{name: "dashboard search", m: Model{mode: ModeSearch, width: 72}},
		{name: "confirmation", m: Model{mode: ModeConfirm, width: 72}},
		{name: "session launcher", m: Model{mode: ModePicker, width: 72}},
		{name: "config picker", m: Model{mode: ModeConfigPicker, width: 72}},
		{name: "help", m: Model{mode: ModeHelp, width: 72}},
		{name: "command palette", m: Model{mode: ModeCommandPalette, width: 72}},
		{name: "session browser", m: Model{mode: ModeSessionSearch, width: 72}},
		{name: "transcript viewer", m: Model{mode: ModeSessionView, width: 72}},
		{name: "delete choice", m: Model{mode: ModeDeleteChoice, width: 72}},
		{name: "chip picker", m: Model{mode: ModeChipPicker, width: 72}},
		{name: "message reader", m: Model{mode: ModeMessageDetail, width: 72}},
		{name: "plan browser", m: Model{mode: ModePlanSearch, width: 72}},
		{name: "plan viewer", m: Model{mode: ModePlanView, width: 72}},
		{
			name: "active filter",
			m: Model{
				mode:         ModeList,
				width:        72,
				activeFilter: dashboard.Filter{Substrings: []string{"api"}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertZebraFooterRows(t, renderFooter(tc.m), tc.m.width)
		})
	}
}

func TestFooterZebraExcludesViewsWithoutRootFooter(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		m    Model
	}{
		{name: "detail overlay", m: Model{mode: ModeDetail, width: 72}},
		// The actions menu joined them: its own hint line names select, run, the
		// letters, and how to close, and a root row repeating those was the same
		// instructions twice in two wordings.
		{name: "actions menu", m: Model{mode: ModeActions, width: 72}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := renderFooter(tc.m); got != "" {
				t.Errorf("renderFooter() = %q, want no root footer", got)
			}
		})
	}

	// Neither inspector state is such a view, and that is a reversal worth
	// stating. The pane is on by default, so suppressing the footer beside a
	// split would leave a first-run dashboard with no key hints at all; and full
	// screen is a display state of the dashboard rather than a modal overlay —
	// the keys that leave it are `i` and escape, and the footer is the only place
	// either of them is written down.
	for _, tc := range []struct {
		name    string
		display inspectorDisplay
		width   int
	}{
		{name: "split inspector", display: inspectorAutomatic, width: 160},
		{name: "full-screen inspector", display: inspectorFullScreen, width: 72},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := Model{mode: ModeList, width: tc.width, height: 40, cfg: &config.Config{},
				inspectorDisplay: tc.display}
			if got := renderFooter(m); got == "" {
				t.Error("the inspector suppressed the root footer")
			}
		})
	}
}

func assertZebraFooterRows(t *testing.T, rendered string, width int) {
	t.Helper()
	if rendered == "" {
		t.Fatal("expected a root footer")
	}

	background := footerStripeBackgroundSequence()
	for i, line := range strings.Split(rendered, "\n") {
		if i%2 == 0 {
			if !strings.HasPrefix(line, background) {
				t.Errorf("row %d should start with zebra background", i)
			}
			if got := layout.StyledWidth(line); got != width {
				t.Errorf("striped row %d width = %d, want full viewport width %d", i, got, width)
			}
			if !strings.Contains(line, ansi.ResetStyle+background) {
				t.Errorf("striped row %d should reapply background after nested style resets", i)
			}
			continue
		}
		if strings.Contains(line, background) {
			t.Errorf("row %d should retain the terminal's default background", i)
		}
	}
}

// TestListFooterKeyHintsAlwaysPresent carries the same discoverability
// requirement the direct keymap used to: peek, launch, clear icon, and close
// must be findable from the dashboard in every state group without knowing they
// exist. What changed is where the footer points. Naming `e`, `C`, `x`, and `X`
// one by one is what made the row wide enough to need two of them; they are
// entries in the actions overlay now, so the footer names `a` and the overlay
// names them — and the overlay, unlike a dim footer key, states the reason a
// blocked entry is blocked.
//
// Both halves are asserted here: the footer offers the route in every state,
// and the route still reaches all four. A test that only checked the retired
// spellings were gone would pass just as well if the capabilities had gone with
// them.
func TestListFooterKeyHintsAlwaysPresent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		m    Model
	}{
		{
			name: "empty list",
			m:    Model{},
		},
		{
			name: "attention",
			m:    withListRows(Model{}, session.RunningSession{State: "key"}),
		},
		{
			name: "active",
			m:    withListRows(Model{}, session.RunningSession{State: "bolt"}),
		},
		{
			name: "idle",
			m:    withListRows(Model{}, session.RunningSession{State: ""}),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := strings.Join(stripAnsiLines(listFooterRows(tc.m)), "\n")
			if m := tc.m; m.items.Len() > 0 && !strings.Contains(out, "a actions") {
				t.Errorf("expected the route to the per-row commands in footer; got %q", out)
			}
			// The direct spellings are retired, and a footer that still named
			// them would be advertising keys the dispatcher drops.
			for _, stale := range []string{"e peek", "C launch", "x clear", "X close", "F run plan", "t tail"} {
				if strings.Contains(out, stale) {
					t.Errorf("retired hint %q should not be advertised; got %q", stale, out)
				}
			}
			// And the route arrives: every capability the footer used to spell
			// out is an entry on the overlay `a` opens.
			overlay := map[string]string{}
			for _, a := range actionsFor(tc.m) {
				overlay[a.KeyMatch] = a.Label
			}
			for key, label := range map[string]string{
				keyE: "Peek scrollback", keyDashboardLaunch: "Launch another session",
				keyClearStatus: "Clear status", keyClose: "End session",
			} {
				if got := overlay[key]; got != label {
					t.Errorf("actions overlay entry %q = %q, want %q", key, got, label)
				}
			}
		})
	}
}

func TestViewerFootersAdvertiseCopy(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		mode  Mode
		wants []string
	}{
		{name: "session search", mode: ModeSessionSearch, wants: []string{"i ID", "Y path"}},
		{name: "session viewer", mode: ModeSessionView, wants: []string{"y copy", "Y path"}},
		{name: "plan search", mode: ModePlanSearch, wants: []string{"Y path"}},
		{name: "plan viewer", mode: ModePlanView, wants: []string{"y copy", "Y path"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := stripAnsi(renderFooter(Model{mode: tc.mode}))
			for _, want := range tc.wants {
				if !strings.Contains(out, want) {
					t.Fatalf("footer = %q, want %q hint", out, want)
				}
			}
		})
	}
}

// While `/` takes text, every letter a list's palette names is typed into the
// query, so the footer names only the keys that end the typing.
func TestFootersWhileTypingAQueryNameOnlyApplyAndCancel(t *testing.T) {
	for name, m := range map[string]Model{
		"launcher":      {mode: ModePicker, pickerSearchMode: true},
		"past sessions": {mode: ModeSessionSearch, modelHistoryState: modelHistoryState{sessionSearchMode: true}},
		"plans":         {mode: ModePlanSearch, modelPlanState: modelPlanState{planSearchMode: true}},
		"worktrees":     {mode: ModeWorktrees, worktreeFilterMode: true},
	} {
		t.Run(name, func(t *testing.T) {
			m.width, m.height = 120, 24
			footer := ansi.Strip(renderFooter(m))
			for _, want := range []string{"enter apply", "esc cancel"} {
				if !strings.Contains(footer, want) {
					t.Errorf("footer %q lacks %q", footer, want)
				}
			}
			for _, typed := range []string{"toggle", "launch", "continue", "delete", "run", "up/down"} {
				if strings.Contains(footer, typed) {
					t.Errorf("footer %q names %q, whose key is being typed into the query", footer, typed)
				}
			}
		})
	}
}
