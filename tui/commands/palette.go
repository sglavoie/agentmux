// The command palette: every dashboard command, matched by typing, grouped, and
// browsable.
//
// It is a list the operator MOVES THROUGH rather than a set of search results
// that happen to be selectable, which is what decides how it is drawn. Every
// command is one line — its title on the left, the dashboard key that also runs
// it against the right edge — so the five destinations at the top of the catalog
// are all on screen the moment the palette opens rather than three wrapped
// descriptions down. The description that used to hang under each row now
// belongs to the selection and is drawn once, in a block whose height does not
// change as the cursor moves.
//
// This is deliberately the same shape as the per-row session menu in action.go
// beside it, down to the two-cell selection gutter, the labelled band rules, and
// the shed order of the chrome: the two surfaces offer overlapping vocabularies
// and an operator should not have to learn them twice. The one divergence is the
// rule above the first group, which the menu omits and the palette draws — see
// Rows.
//
// Like action.go this file holds shapes and pure rendering. It is generic over
// the host model so the root projects its own state onto one input value; it
// never names a Bubble Tea model and never decides what running a command does.

package commands

import (
	"fmt"
	"strings"

	"github.com/sglavoie/agentmux/tui/layout"
)

const (
	// paletteNaturalWidth is the palette's preferred outer width. Like the
	// menu's it is a constant rather than a measurement of the widest row: the
	// result set changes on every keystroke, and a box that resized with it
	// would breathe under the operator's hands.
	paletteNaturalWidth = 88

	// paletteMaxVisibleRows caps the result window when the host has not
	// measured a height yet. A palette that filled an unmeasured viewport would
	// paint rows the terminal cannot show.
	paletteMaxVisibleRows = 18

	// paletteMaxDetailRows caps the selected-command explanation. A description
	// long enough to need a sixth line is a description to shorten, not a reason
	// to give the list less room.
	paletteMaxDetailRows = 5

	// PaletteCursorGlyph is the block the query line ends with. It is exported
	// because a test asserting on what the operator typed has to be able to say
	// where the typing stops.
	PaletteCursorGlyph = "▌"

	// paletteSelectedMarker and paletteRowGutter are the two-cell gutter every
	// result row reserves, spelled the same as the menu's so the two surfaces
	// line up. The marker is redundant beside the selection highlight on a color
	// terminal and is the only selection signal without one.
	paletteSelectedMarker = "▸ "
	paletteRowGutter      = "  "
)

// PaletteInput is everything the palette needs to match, measure, scroll, and
// paint itself. The root owns the query, cursor, and offset on its own model
// and projects them here; the leaf never mutates the model, it returns the
// offset the root should store.
//
// Cursor indexes Results, not display rows: a group rule is not selectable, and
// an index into rows would move under the root whenever a group boundary did.
// Offset is the scroll position in display rows, which is what the window
// slices.
//
// BodyHeight is the root's own measurement of the body area, charged before
// the value reaches this package: the palette knows nothing about the header,
// footer, or status bar surrounding it.
type PaletteInput[M any] struct {
	Model      M
	Query      string
	InputTail  int
	Results    []Command[M]
	Cursor     int
	Offset     int
	Context    Context
	Width      int
	Height     int
	BodyHeight int
}

// PaletteRow is one display row of the result window: either a command or the
// labelled rule that opens a group. CommandIndex is -1 on a rule and on the
// empty-result message.
//
// Group is carried rather than left to be read back out of Text because a rule's
// text is a rendered rule — dashes, a truncation, a width — and a caller asking
// which group a row opens should not have to parse one.
type PaletteRow struct {
	Text         string
	CommandIndex int
	Group        Group
	GroupRule    bool
}

// MatchesQuery applies case-insensitive AND matching to whitespace-separated
// query tokens. Each token may match any searchable command field.
func MatchesQuery[M any](candidate Command[M], m M, ctx Context, query string) bool {
	parts := []string{
		candidate.DisplayTitle(m, ctx),
		candidate.Description,
		candidate.Shortcut,
	}
	parts = append(parts, candidate.Aliases...)
	haystack := strings.ToLower(strings.Join(parts, "\n"))
	for _, token := range strings.Fields(strings.ToLower(query)) {
		if !strings.Contains(haystack, token) {
			return false
		}
	}
	return true
}

// PaletteResults returns visible matching commands in their original catalog
// order. Catalog groups are contiguous, so filtering this way also preserves
// stable grouped-result ordering for the renderer.
func PaletteResults[M any](catalog []Command[M], m M, ctx Context, query string) []Command[M] {
	results := make([]Command[M], 0, len(catalog))
	for _, candidate := range catalog {
		if candidate.IsVisible(m, ctx) && MatchesQuery(candidate, m, ctx, query) {
			results = append(results, candidate)
		}
	}
	return results
}

// FirstAvailableIndex chooses the first executable result. When every match is
// disabled, zero deliberately selects the first disabled row so its inline
// reason can be inspected. Zero is also the harmless empty-list value.
func FirstAvailableIndex[M any](results []Command[M], m M, ctx Context) int {
	for i, candidate := range results {
		if candidate.AvailabilityFor(m, ctx).Available {
			return i
		}
	}
	return 0
}

// boxWidth implements the shared popup margin contract: the palette prefers a
// roomy desktop width, but always leaves two terminal cells on either side and
// reflows its contents when the viewport is narrower.
func (in PaletteInput[M]) boxWidth() int {
	width := paletteNaturalWidth
	if in.Width > 0 {
		width = min(width, in.Width-4)
	}
	if width < 1 {
		return 1
	}
	return width
}

// ContentWidth is the interior the rows, the detail block, and the hint are laid
// out against.
func (in PaletteInput[M]) ContentWidth() int {
	width := in.boxWidth() - styleOverlayBox.GetHorizontalFrameSize()
	if width < 1 {
		return 1
	}
	return width
}

// ClampCursor confines the cursor to the results that exist. An empty result set
// clamps to zero, which selects nothing and is what SelectedCommand reports.
func (in PaletteInput[M]) ClampCursor() int {
	return clamp(in.Cursor, 0, max(len(in.Results)-1, 0))
}

// MoveCursor steps the cursor by delta results and returns the clamped result.
// It does not wrap: an operator holding a navigation key at the end of the list
// should stay on the last command rather than land back on the first and run it.
func (in PaletteInput[M]) MoveCursor(delta int) int {
	if len(in.Results) == 0 {
		return 0
	}
	return clamp(in.ClampCursor()+delta, 0, len(in.Results)-1)
}

// SelectedCommand returns the result under the cursor. The second result is
// false only for an empty result set.
func (in PaletteInput[M]) SelectedCommand() (Command[M], bool) {
	if len(in.Results) == 0 {
		return Command[M]{}, false
	}
	return in.Results[in.ClampCursor()], true
}

// Rows expands the matching commands into the display rows the scroll window
// consumes: a labelled rule wherever the group changes, then one row per
// command.
//
// Unlike the session menu, a rule IS drawn above the first group. The menu
// always opens on the same band, so naming it would say nothing the reader
// cannot see; a filtered palette can begin in any of the three groups, and a
// leading block of unlabelled rows would leave "search" showing project history
// beside session history with nothing to say which is which. One row is the
// price, and the list scrolls at its natural size either way.
//
// An empty result set yields the wrapped no-match message as unselectable rows,
// so the window has something to show and the caller needs no separate case.
func (in PaletteInput[M]) Rows(width int) []PaletteRow {
	if len(in.Results) == 0 {
		message := layout.Sentence(layout.EmptyText("commands", ""))
		if strings.TrimSpace(in.Query) != "" {
			message = layout.Sentence(layout.WithHint(fmt.Sprintf("no commands match %q", in.Query), "backspace edits the query"))
		}
		lines := layout.WrapWords(message, width)
		rows := make([]PaletteRow, 0, len(lines))
		for _, line := range lines {
			rows = append(rows, PaletteRow{Text: line, CommandIndex: -1})
		}
		return rows
	}

	rows := make([]PaletteRow, 0, len(in.Results)+3)
	selected := in.ClampCursor()
	var group Group
	for i, candidate := range in.Results {
		if i == 0 || candidate.Group != group {
			rows = append(rows, PaletteRow{
				Text:         layout.RuleRow(string(candidate.Group), width),
				CommandIndex: -1,
				Group:        candidate.Group,
				GroupRule:    true,
			})
			group = candidate.Group
		}
		rows = append(rows, PaletteRow{
			Text:         in.rowText(candidate, i == selected, width),
			CommandIndex: i,
			Group:        candidate.Group,
		})
	}
	return rows
}

// rowText lays out one command: a two-cell selection gutter, the title, and the
// dashboard shortcut against the right edge.
func (in PaletteInput[M]) rowText(candidate Command[M], selected bool, width int) string {
	gutter := paletteRowGutter
	if selected {
		gutter = paletteSelectedMarker
	}
	body := width - layout.Width(gutter)
	if body < 1 {
		return layout.Truncate(gutter, width, "")
	}
	title, shortcut := layout.ShortcutRow(candidate.DisplayTitle(in.Model, in.Context), candidate.Shortcut, body)
	return gutter + title + shortcut
}
