package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/layout"
)

// listFooterStates are the cursor and filter states the footer is asserted
// against. Every state has to reach the same fixed order and the same row
// budget, so they are declared once and reused by the tests below rather than
// re-listed per test, where one of them would eventually be forgotten.
func listFooterStates(t *testing.T, width int) []struct {
	name string
	m    Model
} {
	t.Helper()
	base := Model{mode: ModeList, width: width, height: 24}
	filtered := withListRows(base, session.RunningSession{Base: "a", State: "key", Account: "w"})
	filtered.activeFilter = dashboard.Parse("@w api")
	twoChips := filtered
	oneChip := filtered
	oneChip.activeFilter = dashboard.Parse("api")
	summary := summaryModel(t)
	summary.width, summary.height, summary.mode = width, 24, ModeList
	return []struct {
		name string
		m    Model
	}{
		{"empty list", base},
		{"attention row", withListRows(base, session.RunningSession{Base: "a", State: "key", Account: "w"})},
		{"active row", withListRows(base, session.RunningSession{Base: "a", State: "bolt", Account: "w"})},
		{"idle row", withListRows(base, session.RunningSession{Base: "a", State: "", Account: "w"})},
		{"summary row", summary},
		{"one filter chip", oneChip},
		{"two filter chips", twoChips},
	}
}

// listFooterRows renders the ModeList footer as its physical rows, stripped of
// the zebra striping renderFooter adds. It is the unit every footer assertion
// below counts and reads, because "two rows" is a claim about what the terminal
// draws rather than about how many strings the builder returned.
func listFooterRows(m Model) []string {
	lines := listModeFooterLines(m, "")
	if len(lines) == 0 {
		return nil
	}
	return strings.Split(strings.Join(lines, "\n"), "\n")
}

// TestListFooterPaletteOrder asserts the rendered footer follows the palette's
// declaration order in every state. A key that moved as the cursor moved would
// defeat the point of a fixed palette: the operator learns a position, not a
// lookup. Widths where truncation drops the tail are included, because a drop
// must shorten the sequence rather than reorder what is left.
func TestListFooterPaletteOrder(t *testing.T) {
	t.Parallel()

	for _, width := range []int{0, 80, 120, 160, 300} {
		for _, tc := range listFooterStates(t, width) {
			t.Run(fmt.Sprintf("%s/%d", tc.name, width), func(t *testing.T) {
				out := strings.Join(stripAnsiLines(listFooterRows(tc.m)), "\n")
				prev, dropped := -1, ""
				for _, frag := range shownFooterFragments(tc.m) {
					idx := strings.Index(out, frag)
					if idx < 0 {
						// Below the drop point the fragment is legitimately absent.
						// What is not legitimate is a later one surviving it: the
						// rendered row must be a PREFIX of the declared sequence, or
						// the operator is learning a position that moves.
						dropped = frag
						continue
					}
					if dropped != "" {
						t.Fatalf("fragment %q rendered after %q was dropped: %q", frag, dropped, out)
					}
					if idx <= prev {
						t.Errorf("fragment %q out of order (idx=%d, prev=%d) in %q", frag, idx, prev, out)
					}
					prev = idx
				}
			})
		}
	}
}

// shownFooterFragments is the ordered `key label` text the palette would draw
// for m if width were unlimited: the sequence any actual render must be a
// prefix of.
func shownFooterFragments(m Model) []string {
	if m.items.Len() == 0 {
		return []string{"l launch", "S past sessions", ": commands", "? help", "q quit"}
	}
	var out []string
	for _, c := range listFooterPalette() {
		if c.textFor != nil {
			continue
		}
		if c.shownFn != nil && !c.shownFn(m) {
			continue
		}
		key, label := c.key, c.label
		if c.keyFor != nil {
			key = c.keyFor(m)
		}
		if c.labelFor != nil {
			label = c.labelFor(m)
		}
		out = append(out, key+" "+label)
	}
	return out
}

func stripAnsiLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, stripAnsi(line))
	}
	return out
}

// TestListFooterIsExactlyOneRowAtEveryWidth asserts the row budget the dashboard
// spends on its footer: one, in every band and every cursor state. The cap is
// the whole point of the palette — every row the footer takes is a session the
// list does not show — so it is asserted per state and per width rather than at
// one representative size.
func TestListFooterIsExactlyOneRowAtEveryWidth(t *testing.T) {
	t.Parallel()

	for _, width := range []int{20, 40, 60, 79, 80, 119, 120, 160, 300} {
		for _, tc := range listFooterStates(t, width) {
			t.Run(fmt.Sprintf("%s/%d", tc.name, width), func(t *testing.T) {
				rows := listFooterRows(tc.m)
				if len(rows) != 1 {
					t.Fatalf("width %d rendered %d rows, want exactly 1:\n%s", width, len(rows), strings.Join(rows, "\n"))
				}
				if got := layout.StyledWidth(rows[0]); got > width {
					t.Fatalf("width %d rendered a %d-cell row: %q", width, got, stripAnsi(rows[0]))
				}
			})
		}
	}
}

// The row never mixes the labelled spelling with the bare-key one. A row that
// abbreviated only the tokens it had to would make the operator re-read it to
// find out which half changed wording, which is the cost the all-or-nothing rule
// buys out.
func TestListFooterFallsBackToBareKeysWholesale(t *testing.T) {
	t.Parallel()

	m := withListRows(Model{mode: ModeList, height: 24}, session.RunningSession{Base: "a", State: "bolt", Account: "w"})
	// The narrow end of the sweep starts where the bare-key row still fits: below
	// that the row is hard-clamped, and a clamped row has no spelling to be
	// consistent about.
	for _, width := range []int{26, 40, 60, 71} {
		m.width = width
		row := stripAnsi(listFooterRows(m)[0])
		if strings.Contains(row, "up/down") {
			continue // still in the labelled spelling
		}
		for _, labelled := range []string{"actions", "commands", "filter", "help", "focus"} {
			if strings.Contains(row, labelled) {
				t.Errorf("width %d: bare-key row %q kept the label %q", width, row, labelled)
			}
		}
		if !strings.Contains(row, "j/k") || !strings.Contains(row, "?") {
			t.Errorf("width %d: bare-key row %q dropped an essential key", width, row)
		}
	}
}

// TestListFooterMarksOverflowWhenTruncated asserts the one-row budget is honest:
// a width that drops candidates says so, and a width wide enough for all of them
// does not cry overflow.
//
// The wide case measures the unbounded row rather than naming a number, so the
// assertion cannot rot the next time a binding joins the palette.
func TestListFooterMarksOverflowWhenTruncated(t *testing.T) {
	t.Parallel()

	m := withListRows(Model{mode: ModeList, height: 24}, session.RunningSession{Base: "a", State: "bolt", Account: "w"})

	narrow := m
	narrow.width = 100
	out := strings.Join(stripAnsiLines(listFooterRows(narrow)), "\n")
	if strings.Count(out, "?") != 1 {
		t.Errorf("expected exactly one help route: %s", out)
	}
	for _, want := range []string{"j/k up/down", "a actions", ": commands", "/ filter", "? help"} {
		if !strings.Contains(out, want) {
			t.Errorf("essential hint %q dropped at width 100: %q", want, out)
		}
	}

	unbounded := m
	unbounded.width = 0
	full := listFooterRows(unbounded)[0]

	wide := m
	wide.width = layout.StyledWidth(full)
	out = strings.Join(stripAnsiLines(listFooterRows(wide)), "\n")
	if strings.Contains(out, footerHintMore) {
		t.Errorf("a width that fits the whole palette marked overflow:\n%s", out)
	}
	if !strings.Contains(out, "l launch") {
		t.Errorf("a width that fits the whole palette dropped the last hint in declaration order:\n%s", out)
	}
}

// TestListFooterTruncationKeepsTokensWhole asserts the drop loop never leaves a
// half-written binding behind. A row ending mid-key would advertise a keystroke
// that does not exist, which is worse than the omission the marker admits to.
func TestListFooterTruncationKeepsTokensWhole(t *testing.T) {
	t.Parallel()

	for _, width := range []int{79, 80, 119, 120, 160} {
		for _, tc := range listFooterStates(t, width) {
			t.Run(fmt.Sprintf("%s/%d", tc.name, width), func(t *testing.T) {
				whole := map[string]bool{footerHintMore: true}
				for _, frag := range shownFooterFragments(tc.m) {
					whole[frag] = true
				}
				// The bare-key spelling is whole too: a fallback row is every
				// surviving key and nothing partial.
				for _, c := range listFooterPalette() {
					if c.textFor != nil {
						continue
					}
					key := c.key
					if c.keyFor != nil {
						key = c.keyFor(tc.m)
					}
					if key != "" {
						whole[listFooterShortKey(key)] = true
					}
				}
				for _, row := range stripAnsiLines(listFooterRows(tc.m)) {
					if strings.Contains(row, "…") {
						t.Fatalf("row was hard-clamped instead of dropped: %q", row)
					}
					for _, tok := range strings.Split(strings.TrimSpace(row), strings.TrimSpace(footerHintSeparator)) {
						tok = strings.TrimSpace(tok)
						if tok == "" || whole[tok] {
							continue
						}
						// The position fragment and state gloss bind no key and so are
						// not in the fragment list; both are self-delimiting text.
						if strings.Contains(tok, " of ") || strings.HasPrefix(tok, "…") {
							continue
						}
						if !isFooterMetadataToken(tc.m, tok) {
							t.Errorf("row %q contains partial token %q", row, tok)
						}
					}
				}
			})
		}
	}
}

// isFooterMetadataToken reports whether tok is one of the two non-binding
// candidates: the position fragment or the selected row's state gloss.
func isFooterMetadataToken(m Model, tok string) bool {
	for _, c := range listFooterPalette() {
		if c.textFor == nil {
			continue
		}
		for _, position := range []string{"", "1–2 of 7"} {
			if text := stripAnsi(c.textFor(m, position)); text != "" && text == tok {
				return true
			}
		}
	}
	return false
}
