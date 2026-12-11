package commands

import (
	"strings"

	"github.com/sglavoie/agentmux/tui/chrome"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/layout"
)

// paletteChrome is the fixed rows drawn around the scrolling result window, and
// the order in which a short terminal gives them up.
//
// The query line is not a member: it is what the operator is typing into and the
// palette without it is a list with no way to filter, so it is counted as a
// constant row in rows() and is never shed.
type paletteChrome struct {
	header  bool
	context bool
	blank   bool
	detail  int
	hint    bool
}

func (c paletteChrome) rows() int {
	total := c.detail + 1 // the query line is never shed
	for _, present := range []bool{c.header, c.context, c.blank, c.hint} {
		if present {
			total++
		}
	}
	return total
}

// shed gives up the next piece and reports whether anything was left to give.
//
// The order is what the palette can least afford to lose, last: the blank
// separator is decoration, the context line repeats what the dashboard row
// already showed, a two-line detail block can say most of what a one-line block
// does, the hint is recoverable by pressing esc, and the header is what names
// the surface the query line belongs to.
func (c *paletteChrome) shed() bool {
	switch {
	case c.blank:
		c.blank = false
	case c.context:
		c.context = false
	case c.detail > 1:
		c.detail--
	case c.detail == 1:
		c.detail = 0
	case c.hint:
		c.hint = false
	case c.header:
		c.header = false
	default:
		return false
	}
	return true
}

func (in PaletteInput[M]) innerFit() int {
	if in.Height <= 0 || in.BodyHeight <= 0 {
		return 0
	}
	fit := in.BodyHeight - styleOverlayBox.GetVerticalFrameSize()
	if fit < 0 {
		return 0
	}
	return fit
}

// detailRows is the height of the explanation block, measured from the
// DESCRIPTIONS of the current results plus one reserved row for an
// unavailability reason.
//
// It is deliberately not measured from the selected command, and not from the
// current availability verdicts either. Sizing to the selection would move the
// block every time the cursor moved, which is the jitter the fixed block exists
// to prevent; sizing to the live verdicts would move it when an idle threshold
// elapsed under a palette nobody was touching. It does change when the query
// does, which is the one moment the whole list below it is being replaced
// anyway.
//
// The second bound is what the menu beside it does not need. The menu holds
// twelve entries and the palette holds thirty, and a narrow window wraps every
// description to four or five lines, so an unbounded block would spend a quarter
// of a 40x18 terminal explaining one command while four of the thirty were on
// screen. The explanation is a footnote to the list: below a roomy viewport it
// gives way rather than the list does.
func (in PaletteInput[M]) detailRows(fit int) int {
	width := in.ContentWidth()
	longest := 1
	for _, candidate := range in.Results {
		if lines := len(layout.WrapWords(candidate.Description, width)); lines > longest {
			longest = lines
		}
	}
	rows := min(longest+1, paletteMaxDetailRows)
	if fit > 0 {
		rows = min(rows, max(fit/4, 1))
	}
	return rows
}

// chromeFor resolves the chrome and the result window height for a row count.
//
// Two sheds happen here and they mean different things. The first is mandatory:
// chrome is given up until at least one result can be drawn, because a palette
// showing no results is not a palette. The second is a courtesy: if the whole
// list would fit without the blank separator, the separator goes rather than the
// list starting to scroll.
func (in PaletteInput[M]) chromeFor(total int) (paletteChrome, int) {
	fit := in.innerFit()
	chrome := paletteChrome{
		header:  true,
		context: true,
		blank:   true,
		detail:  in.detailRows(fit),
		hint:    true,
	}
	if fit <= 0 {
		return chrome, min(total, paletteMaxVisibleRows)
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
func (in PaletteInput[M]) ScrollBounds() (rows []PaletteRow, visible int) {
	rows = in.Rows(in.ContentWidth())
	_, visible = in.chromeFor(len(rows))
	return rows, visible
}

// ClampOffset returns the input's offset confined to the scrollable range.
func (in PaletteInput[M]) ClampOffset() int {
	rows, visible := in.ScrollBounds()
	return clamp(in.Offset, 0, max(len(rows)-visible, 0))
}

// ScrollToCursor windows the display rows so the selected command is visible,
// and returns the offset the root should store. When the group rule immediately
// above the selection also fits, it is brought along: a command scrolled to the
// top edge of the window is more legible under the name of its group than alone.
func (in PaletteInput[M]) ScrollToCursor() int {
	rows, visible := in.ScrollBounds()
	if len(rows) == 0 || visible <= 0 {
		return 0
	}
	cursor := in.ClampCursor()
	index := -1
	for i, row := range rows {
		if row.CommandIndex == cursor {
			index = i
			break
		}
	}
	if index < 0 {
		return in.ClampOffset()
	}

	start := index
	if start > 0 && rows[start-1].GroupRule && visible > 1 {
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

func (in PaletteInput[M]) contextLine() string {
	if !in.Context.HasTarget {
		return "Session: none · session commands are disabled"
	}
	title := dashboard.SessionDisplayTitle(in.Context.Target)
	profile := in.Context.Target.EffectiveProfile()
	if profile == "" {
		return "Session: " + title
	}
	return "Session: " + title + " · " + profile
}

func (in PaletteInput[M]) inputLine(width int) string {
	return layout.InputLine(":", in.Query, in.InputTail, PaletteCursorGlyph, width)
}

// detailLines is the explanation of the selected command: what running it would
// do, and — when it cannot run — why not.
//
// The reason is a separate paragraph rather than a clause appended to the
// description because it is the more urgent of the two: a block clipped for
// height loses its tail, and the tail should be the part the operator already
// knows. This is what keeps a disabled command worth selecting.
func (in PaletteInput[M]) detailLines(width, height int) []string {
	if height <= 0 {
		return nil
	}
	candidate, ok := in.SelectedCommand()
	if !ok {
		return layout.DetailBlock([]string{"Nothing matches the query."}, width, height)
	}
	paragraphs := []string{candidate.Description}
	if availability := candidate.AvailabilityFor(in.Model, in.Context); !availability.Available {
		reason := availability.Reason
		if reason == "" {
			reason = "this command does not apply to the selected session"
		}
		paragraphs = []string{"Unavailable: " + reason, candidate.Description}
	}
	return layout.DetailBlock(paragraphs, width, height)
}

func paletteHintLine(width int, above, below bool) string {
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
	middle := chrome.JoinBindings(" · ", chrome.Binding("↑/↓", "up/down"), chrome.Binding("enter", "run"), chrome.Binding("esc", "close"))
	middle = layout.StyledTruncate(middle, middleWidth, "…")
	if padding := middleWidth - layout.StyledWidth(middle); padding > 0 {
		middle += strings.Repeat(" ", padding)
	}
	return styleFooter.Render(left) + middle + styleFooter.Render(right)
}

func (in PaletteInput[M]) renderRow(row PaletteRow) string {
	if row.CommandIndex < 0 {
		return styleDim.Render(row.Text)
	}
	if row.CommandIndex == in.ClampCursor() {
		return renderSelectedRow(row.Text)
	}
	if !in.Results[row.CommandIndex].AvailabilityFor(in.Model, in.Context).Available {
		return styleFooterUnavailable.Render(row.Text)
	}
	return row.Text
}

// RenderPalette renders the modal interior.
func RenderPalette[M any](in PaletteInput[M]) string {
	width := in.ContentWidth()
	rows := in.Rows(width)
	chrome, visible := in.chromeFor(len(rows))
	offset := clamp(in.Offset, 0, max(len(rows)-visible, 0))
	end := min(offset+visible, len(rows))

	lines := make([]string, 0, chrome.rows()+visible)
	if chrome.header {
		lines = append(lines, styleHeader.Render(layout.Truncate("Command Palette", width, "…")))
	}
	if chrome.context {
		lines = append(lines, styleDim.Render(layout.Truncate(in.contextLine(), width, "…")))
	}
	lines = append(lines, styleSearch.Render(in.inputLine(width)))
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
		lines = append(lines, paletteHintLine(width, offset > 0, end < len(rows)))
	}
	return strings.Join(lines, "\n")
}

// RenderPaletteBox is the production bounded-modal renderer registered with
// both root composition and the UI-test modal-fit detector.
func RenderPaletteBox[M any](in PaletteInput[M]) string {
	return styleOverlayBox.Width(in.boxWidth()).Render(RenderPalette(in))
}
