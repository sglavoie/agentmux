package commands

import (
	"strings"

	"github.com/sglavoie/agentmux/tui/chrome"
	"github.com/sglavoie/agentmux/tui/layout"
)

// actionsChrome is the fixed rows drawn around the scrolling menu window, and
// the order in which a short terminal gives them up.
type actionsChrome struct {
	header  bool
	context bool
	blank   bool
	detail  int
	hint    bool
}

func (c actionsChrome) rows() int {
	total := c.detail
	for _, present := range []bool{c.header, c.context, c.blank, c.hint} {
		if present {
			total++
		}
	}
	return total
}

// shed gives up the next piece and reports whether anything was left to give.
//
// The order is what a menu can least afford to lose, last: the blank separator
// is decoration, the context line repeats what the dashboard row already showed,
// a two-line detail block can say most of what a one-line block does, and the
// header names the session — which the destructive confirmations restate before
// anything is destroyed.
//
// The hint goes last of all. It used to go before the header, which was right
// while the host's own footer said the same keys underneath: losing it then cost
// a duplicate. Neither host draws that row any more — repeating a modal's keys in
// the chrome around it is a second source of truth rather than a second reminder
// — so this line is now the ONLY statement of how to move, run, and leave the
// menu, and a modal whose way out is unstated is worse than one that does not
// name its subject.
func (c *actionsChrome) shed() bool {
	switch {
	case c.blank:
		c.blank = false
	case c.context:
		c.context = false
	case c.detail > 1:
		c.detail--
	case c.detail == 1:
		c.detail = 0
	case c.header:
		c.header = false
	case c.hint:
		c.hint = false
	default:
		return false
	}
	return true
}

func (in ActionsInput[M]) innerFit() int {
	if in.BodyHeight <= 0 {
		return 0
	}
	fit := in.BodyHeight - styleOverlayBox.GetVerticalFrameSize()
	if fit < 0 {
		return 0
	}
	return fit
}

// detailRows is the height of the explanation block, measured from the
// DESCRIPTIONS alone plus one reserved row for an unavailability reason.
//
// It is deliberately not measured from the selected entry, and not from the
// current availability verdicts either. Sizing to the selection would move the
// block every time the cursor moved, which is the jitter the fixed block exists
// to prevent; sizing to the live verdicts would move it when an idle threshold
// elapsed under a menu nobody was touching. Descriptions are static, so this is
// a function of the width and the vocabulary and of nothing that changes while
// the menu is open.
func (in ActionsInput[M]) detailRows() int {
	width := in.ContentWidth()
	longest := 1
	for _, action := range in.Actions {
		if lines := len(layout.WrapWords(action.Description, width)); lines > longest {
			longest = lines
		}
	}
	return min(longest+1, 5)
}

// chromeFor resolves the chrome and the menu window height for a row count.
//
// Two sheds happen here and they mean different things. The first is mandatory:
// chrome is given up until at least one entry can be drawn, because a menu
// showing no entries is not a menu. The second is a courtesy: if the whole list
// would fit without the blank separator, the separator goes rather than the list
// starting to scroll — twelve entries at 80x24 clear the body by exactly that
// one row, and a menu that scrolls at its primary size to preserve a blank line
// has its priorities backwards.
func (in ActionsInput[M]) chromeFor(total int) (actionsChrome, int) {
	chrome := actionsChrome{
		header:  true,
		context: in.Context != "",
		blank:   true,
		detail:  in.detailRows(),
		hint:    true,
	}
	fit := in.innerFit()
	if fit <= 0 {
		return chrome, total
	}
	for chrome.rows()+1 > fit && chrome.shed() {
	}
	if chrome.blank && chrome.rows()+total > fit {
		chrome.blank = false
	}
	visible := clamp(fit-chrome.rows(), 0, total)
	return chrome, visible
}

// ScrollBounds returns the display rows and how many of them fit.
func (in ActionsInput[M]) ScrollBounds() (rows []ActionRow, visible int) {
	rows = in.Rows(in.ContentWidth())
	_, visible = in.chromeFor(len(rows))
	return rows, visible
}

// ClampOffset returns the input's offset confined to the scrollable range.
func (in ActionsInput[M]) ClampOffset() int {
	rows, visible := in.ScrollBounds()
	return clamp(in.Offset, 0, max(len(rows)-visible, 0))
}

// ScrollToCursor windows the display rows so the selected entry is visible, and
// returns the offset the host should store. When the band rule immediately above
// the selection also fits, it is brought along: an entry scrolled to the top
// edge of the window is more legible under the name of its band than alone.
func (in ActionsInput[M]) ScrollToCursor() int {
	rows, visible := in.ScrollBounds()
	if len(rows) == 0 || visible <= 0 {
		return 0
	}
	cursor := in.ClampCursor()
	index := -1
	for i, row := range rows {
		if row.ActionIndex == cursor {
			index = i
			break
		}
	}
	if index < 0 {
		return in.ClampOffset()
	}

	start := index
	if start > 0 && rows[start-1].BandRule && visible > 1 {
		start--
	}
	if start < in.Offset {
		in.Offset = start
	}
	if index >= in.Offset+visible {
		in.Offset = index - visible + 1
	}
	return in.ClampOffset()
}

// PageSize is how far a page key moves the cursor: one windowful, and at least
// one entry so a viewport too short to show a whole page still advances.
func (in ActionsInput[M]) PageSize() int {
	_, visible := in.ScrollBounds()
	return max(visible, 1)
}

// headerLine names the session the menu is acting on, with the disambiguating
// qualifier the dashboard measured across the live set. Two rows called `api`
// offer the same twelve actions; which one they are about is the whole content
// of this line.
func (in ActionsInput[M]) headerLine(width int) string {
	header := "Actions for " + layout.RenderTitleIcon(in.Title)
	if in.Qualifier != "" {
		header += " (" + in.Qualifier + ")"
	}
	return styleHeader.Render(layout.Truncate(header, width, "…"))
}

// detailLines is the explanation of the selected entry: what running it would
// do, and — when it cannot run — why not.
//
// The reason is a separate paragraph rather than a clause appended to the
// description because it is the more urgent of the two: a block clipped for
// height loses its tail, and the tail should be the part the operator already
// knows.
func (in ActionsInput[M]) detailLines(width, height int) []string {
	if height <= 0 {
		return nil
	}
	action, ok := in.SelectedAction()
	if !ok {
		return layout.DetailBlock([]string{"No actions are available for this row."}, width, height)
	}
	paragraphs := []string{action.Description}
	if availability := action.AvailabilityFor(in.Model); !availability.Available {
		reason := availability.Reason
		if reason == "" {
			reason = "this action does not apply to the selected session"
		}
		paragraphs = []string{"Unavailable: " + reason, action.Description}
	}
	return layout.DetailBlock(paragraphs, width, height)
}

func actionsHintLine(width int, above, below bool) string {
	if width < 1 {
		return ""
	}
	left, right := "  ", "  "
	if above {
		left = "▲ "
	}
	if below {
		right = " ▼"
	}
	middleWidth := max(width-layout.Width(left)-layout.Width(right), 0)
	middle := chrome.JoinBindings(" · ",
		chrome.Binding("↑/↓", "up/down"),
		chrome.Binding("⏎", "run"),
		chrome.Binding("a key", "runs it"),
		chrome.Binding("esc/q", "close"),
	)
	middle = layout.StyledTruncate(middle, middleWidth, "…")
	if padding := middleWidth - layout.StyledWidth(middle); padding > 0 {
		middle += strings.Repeat(" ", padding)
	}
	return styleFooter.Render(left) + middle + styleFooter.Render(right)
}

func (in ActionsInput[M]) renderRow(row ActionRow) string {
	if row.BandRule {
		return styleDim.Render(row.Text)
	}
	action := in.Actions[row.ActionIndex]
	if row.ActionIndex == in.ClampCursor() {
		return renderSelectedRow(row.Text)
	}
	if !action.Available(in.Model) {
		return styleFooterUnavailable.Render(row.Text)
	}
	return row.Text
}

// RenderActions renders the modal interior.
func RenderActions[M any](in ActionsInput[M]) string {
	width := in.ContentWidth()
	rows := in.Rows(width)
	chrome, visible := in.chromeFor(len(rows))
	offset := clamp(in.Offset, 0, max(len(rows)-visible, 0))
	end := min(offset+visible, len(rows))

	lines := make([]string, 0, chrome.rows()+visible)
	if chrome.header {
		lines = append(lines, in.headerLine(width))
	}
	if chrome.context {
		lines = append(lines, styleDim.Render(layout.Truncate(in.Context, width, "…")))
	}
	for _, row := range rows[offset:end] {
		lines = append(lines, in.renderRow(row))
	}
	if chrome.blank {
		lines = append(lines, "")
	}
	for _, line := range in.detailLines(width, chrome.detail) {
		lines = append(lines, styleDim.Render(layout.PadRight(line, width)))
	}
	if chrome.hint {
		lines = append(lines, actionsHintLine(width, offset > 0, end < len(rows)))
	}
	return strings.Join(lines, "\n")
}

// RenderActionsBox is the production bounded-modal renderer registered with both
// root composition and the UI-test modal-fit detector.
func RenderActionsBox[M any](in ActionsInput[M]) string {
	return styleOverlayBox.Width(in.boxWidth()).Render(RenderActions(in))
}
