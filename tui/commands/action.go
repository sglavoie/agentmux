// The per-row session menu: a selectable list of the actions one dashboard row
// offers, banded, with a stable explanation of whatever is under the cursor.
//
// It is a list the operator MOVES THROUGH, not a legend of keys. Enter runs the
// selected entry; the arrow keys and j/k choose it; the immediate letters still
// work and are printed against the right edge. The distinction matters for
// what is drawn: every entry is one line, so the whole menu is visible at once
// and the cursor has somewhere to be, and the explanation that used to hang off
// each row in a wrapped second column now belongs to the selection and is drawn
// once, in a block whose height does not change as the cursor moves.
//
// Like the palette beside it, this file holds shapes and pure rendering. It is
// generic over the host model so the dashboard, and the live session overview
// that session 6 raises the same menu from, project their own state onto one
// input value; it never names a Bubble Tea model and never decides what running
// an entry does.

package commands

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sglavoie/agentmux/tui/layout"
)

const (
	// actionsNaturalWidth is the menu's preferred outer width. It is a constant
	// rather than a measurement of the widest row because the menu is now a
	// column of short labels beside a one-cell key: sizing to content would make
	// the box breathe every time an entry's label changed, and the detail block
	// underneath wants a settled measure to wrap against.
	actionsNaturalWidth = 72

	// MenuExecuteKey is the key that runs the SELECTED entry. It is exported
	// because the host's key handler must take it before the immediate-mnemonic
	// scan, and because one action still declares it as its mnemonic: focusing
	// the session is what enter did before the menu had a cursor, and it is the
	// initial selection, so enter continues to do exactly that on an untouched
	// menu. ImmediateKey is what keeps the two from being drawn as if they were
	// separate bindings.
	MenuExecuteKey = "enter"

	// actionsSelectedMarker and actionsRowGutter are the two-cell gutter every
	// row reserves. The marker is redundant beside the selection highlight on a
	// color terminal and is the only selection signal without one.
	actionsSelectedMarker = "▸ "
	actionsRowGutter      = "  "
)

// Action describes one entry in the per-row session menu.
//
// KeyDisplay is what the menu prints for the immediate key; KeyMatch is the
// literal msg.String() value the host's handler compares against. ID is the
// same stable identity the palette files the action under, so a menu entry and
// a palette row can be shown to be the same action rather than two things that
// happen to be worded alike.
//
// Band is the menu band the entry sits in — the label drawn on the rule that
// separates it from the band above. It is a plain string because this package
// holds no session vocabulary: tui/sessionactions names the bands and hands
// them over already spelled.
//
// Like Command, the type parameter is the host model: Availability reads live
// state (last activity, idle threshold, configured project) and Run returns the
// mutated model plus its effect, both as closures the host owns.
type Action[M any] struct {
	ID           ID
	Band         string
	KeyDisplay   string
	KeyMatch     string
	Label        string
	Description  string
	Availability func(M) Availability
	Run          func(M) (M, tea.Cmd)
}

// AvailabilityFor is the safe way to ask: an entry with no rule is available, so
// a newly added action is offered rather than silently dimmed.
func (a Action[M]) AvailabilityFor(m M) Availability {
	if a.Availability == nil {
		return Available()
	}
	return a.Availability(m)
}

// Available is the boolean half of the verdict, kept as a method so the many
// callers that only ask "can this run" read the same rule as the renderer that
// also needs the reason.
func (a Action[M]) Available(m M) bool { return a.AvailabilityFor(m).Available }

// ImmediateKey is the key the menu PRINTS against this entry, which is not
// always the key that runs it. An action whose mnemonic is MenuExecuteKey prints
// nothing: enter runs whatever is selected, so showing it beside one row would
// claim a binding that stops being true the moment the cursor moves. That is the
// collision the selectable menu introduces, and hiding the glyph is where it is
// resolved — the entry keeps its declared mnemonic, and the footer says what
// enter does.
func (a Action[M]) ImmediateKey() string {
	if a.KeyMatch == MenuExecuteKey {
		return ""
	}
	return a.KeyDisplay
}

// ActionsInput is the projection the menu renders from.
//
// Title is the already-resolved session display title and Qualifier is the
// disambiguating context measured across the whole live set — the same pair the
// dashboard queue draws, supplied rather than derived because a collision is a
// property of the set and this value can see one session. Context is the
// secondary identity line (profile, harness, branch, directory).
//
// Cursor indexes Actions, not display rows: a band rule is not selectable, and
// an index into rows would move under the host whenever a band boundary did.
// Offset is the scroll position in display rows, which is what the window
// slices. BodyHeight is the host's own body measurement, charged before the
// value reaches this package.
type ActionsInput[M any] struct {
	Model      M
	Actions    []Action[M]
	Title      string
	Qualifier  string
	Context    string
	Cursor     int
	Offset     int
	Width      int
	BodyHeight int
}

// ActionRow is one display row of the menu window: either an entry or the
// labelled rule that opens a band. ActionIndex is -1 on a rule.
type ActionRow struct {
	Text        string
	ActionIndex int
	BandRule    bool
}

// boxWidth implements the shared popup margin contract: the menu prefers a
// settled width but always leaves two terminal cells on either side and reflows
// its contents when the viewport is narrower.
func (in ActionsInput[M]) boxWidth() int {
	width := actionsNaturalWidth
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
func (in ActionsInput[M]) ContentWidth() int {
	width := in.boxWidth() - styleOverlayBox.GetHorizontalFrameSize()
	if width < 1 {
		return 1
	}
	return width
}

// ClampCursor confines the cursor to the entries that exist. An empty menu
// clamps to zero, which selects nothing and is what SelectedAction reports.
func (in ActionsInput[M]) ClampCursor() int {
	return clamp(in.Cursor, 0, max(len(in.Actions)-1, 0))
}

// MoveCursor steps the cursor by delta entries and returns the clamped result.
// It does not wrap: an operator holding j at the bottom of a twelve-entry menu
// should stay on Close rather than land back on the first entry and run it.
func (in ActionsInput[M]) MoveCursor(delta int) int {
	if len(in.Actions) == 0 {
		return 0
	}
	return clamp(in.ClampCursor()+delta, 0, len(in.Actions)-1)
}

// SelectedAction returns the entry under the cursor. The second result is false
// only for an empty menu.
func (in ActionsInput[M]) SelectedAction() (Action[M], bool) {
	if len(in.Actions) == 0 {
		return Action[M]{}, false
	}
	return in.Actions[in.ClampCursor()], true
}

// SelectedID is the identity under the cursor, or the zero ID on an empty menu.
// The UI-test observation reports this rather than the cursor index so a
// scenario asserts on which action is selected rather than on a row number that
// a reordering would silently redefine.
func (in ActionsInput[M]) SelectedID() ID {
	if action, ok := in.SelectedAction(); ok {
		return action.ID
	}
	return ""
}

// Rows expands the entries into the display rows the scroll window consumes: a
// band rule wherever the band changes, then one row per entry.
//
// No rule is drawn above the first band. The rule exists to separate, and there
// is nothing above the first entry to separate it from; spending a row on it
// would cost the twelve-entry menu its fit at 80x24 to say something the reader
// can already see.
func (in ActionsInput[M]) Rows(width int) []ActionRow {
	rows := make([]ActionRow, 0, len(in.Actions)+2)
	selected := in.ClampCursor()
	band := ""
	for i, action := range in.Actions {
		if i > 0 && action.Band != band && action.Band != "" {
			rows = append(rows, ActionRow{
				Text:        layout.RuleRow(action.Band, width),
				ActionIndex: -1,
				BandRule:    true,
			})
		}
		if action.Band != "" {
			band = action.Band
		}
		rows = append(rows, ActionRow{Text: actionRowText(action, i == selected, width), ActionIndex: i})
	}
	return rows
}

// actionRowText lays out one entry: a two-cell selection gutter, the label, and
// the immediate key against the right edge.
func actionRowText[M any](action Action[M], selected bool, width int) string {
	gutter := actionsRowGutter
	if selected {
		gutter = actionsSelectedMarker
	}
	body := width - layout.Width(gutter)
	if body < 1 {
		return layout.Truncate(gutter, width, "")
	}
	label, shortcut := layout.ShortcutRow(action.Label, action.ImmediateKey(), body)
	return gutter + label + shortcut
}
