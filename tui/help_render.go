package tui

import (
	"strings"

	"github.com/sglavoie/agentmux/tui/layout"
)

// helpKeyColumnWidth is how many cells the key column of a help body line
// occupies. Every producer in this file lays out to it — the generated palette
// lines, the hand-written static sections, and the icon reference — which is
// what lets appendHelpSection split a line positionally instead of guessing at
// its content.
const helpKeyColumnWidth = 10

// helpBodyStyler paints one body line of a help section.
type helpBodyStyler func(string) string

// helpDimBodyLine is the plain treatment: the whole line recedes. It is what a
// section whose left column is not a key gets, because a key style there would
// invite the reader to press a glyph that binds nothing.
func helpDimBodyLine(line string) string { return styleDim.Render(line) }

// helpKeyBodyLine paints the key column in the footer's key style and leaves the
// meaning dim.
//
// The overlay is the one screen whose entire subject is which key does what, and
// a reader opens it already knowing what they want to do — they are scanning for
// the glyph to press, not reading prose. Dimming the glyph along with the
// sentence made the keymap uniformly quiet in the place the key should be the
// loudest thing on the row, and it was the only surface in the dashboard where a
// key was not teal. Here it is, so a reader who has learned the footer does not
// have to learn a second spelling.
//
// A parenthetical note has no key column and keeps the dim treatment: those
// lines are asides about the keys above them, not bindings of their own. Neither
// does a line indented past the key column, which is how this file spells the
// continuation of the line above — the words that carry on a sentence are not a
// binding just because they happen to land where one would start.
func helpKeyBodyLine(line string) string {
	const indent = "  "
	if !strings.HasPrefix(line, indent) || strings.HasPrefix(line, indent+"(") {
		return helpDimBodyLine(line)
	}
	body := line[len(indent):]
	if strings.HasPrefix(body, " ") {
		return helpDimBodyLine(line)
	}
	key := layout.Truncate(body, helpKeyColumnWidth, "")
	meaning := body[len(key):]
	if strings.TrimSpace(key) == "" || meaning == "" {
		return helpDimBodyLine(line)
	}
	return indent + styleFooterKey.Render(key) + styleDim.Render(meaning)
}

// appendHelpSection appends one header, its body lines painted by style, and
// the trailing blank separator the scroll math counts.
func appendHelpSection(lines []helpLine, name string, body []string, style helpBodyStyler) []helpLine {
	lines = append(lines, helpLine{name, helpHeaderLine})
	for _, line := range body {
		lines = append(lines, helpLine{line, style})
	}
	return append(lines, helpLine{"", helpPlainLine})
}

func helpHeaderLine(line string) string { return styleHeader.Render(line) }
func helpPlainLine(line string) string  { return line }

// helpWrapLine breaks one logical line between words. A key line's
// continuation is indented past the key column, which helpKeyBodyLine already
// reads as the dim continuation of the line above; a parenthetical note
// continues under its opening parenthesis. Only a column too narrow to hold a
// hanging indent falls back to breaking anywhere.
func helpWrapLine(line helpLine, width int) []string {
	if layout.Width(line.text) <= width {
		return []string{line.style(line.text)}
	}
	const indent = "  "
	hang := len(indent) + helpKeyColumnWidth
	if strings.HasPrefix(line.text, indent+"(") {
		hang = len(indent) + 1
	}
	if !strings.HasPrefix(line.text, indent) || hang >= len(line.text) || width-hang < 8 {
		return layout.StyledWrapHard(line.style(line.text), width)
	}
	lead := layout.Truncate(line.text, hang, "")
	rest := line.text[len(lead):]
	if strings.TrimSpace(lead) != "" && !strings.HasSuffix(lead, " ") && !strings.HasPrefix(rest, " ") {
		// The key column runs into the meaning: there is no word boundary at
		// the hang, so a hanging wrap would split the key.
		return layout.StyledWrapHard(line.style(line.text), width)
	}
	pieces := layout.WrapWords(rest, width-hang)
	if len(pieces) == 0 {
		return []string{line.style(line.text)}
	}
	out := []string{line.style(lead + pieces[0])}
	pad := strings.Repeat(" ", hang)
	for _, piece := range pieces[1:] {
		out = append(out, line.style(pad+piece))
	}
	return out
}

// helpBoxInnerWidth returns the value passed to styleOverlayBox.Width for the
// help overlay: 70 columns, clamped to m.width-4 on narrow terminals and
// floored at 1. renderHelpBox and the content wrapper share it so the scroll
// math counts the same display rows lipgloss ultimately renders.
func helpBoxInnerWidth(m Model) int {
	innerWidth := 70
	if avail := m.width - 4; avail < innerWidth {
		innerWidth = avail
	}
	if innerWidth < 1 {
		innerWidth = 1
	}
	return innerWidth
}

// helpContentWidth returns the cell width a help content line may occupy
// before styleOverlayBox would re-wrap it. styleOverlayBox.Width(...) fixes
// the total rendered width (border + Padding(0, 1) included), so the text
// area is that width minus the box's horizontal frame. Wrapping to this width
// guarantees each row renders as a single display line inside the box, keeping
// the scroll math's row count in step with what lipgloss draws.
func helpContentWidth(m Model) int {
	w := helpBoxInnerWidth(m) - styleOverlayBox.GetHorizontalFrameSize()
	if w < 1 {
		w = 1
	}
	return w
}

// helpWrappedContentLines wraps each styled helpContentLines() entry to the
// overlay's content width so total, offset, visible, and the ▲/▼ indicators
// all operate on display rows rather than logical lines. Blank separators are
// preserved as blank rows.
func helpWrappedContentLines(m Model) []string {
	width := helpContentWidth(m)
	var out []string
	for _, line := range helpRawContentLines() {
		out = append(out, helpWrapLine(line, width)...)
	}
	return out
}

// clampHelpOffset pins m.helpOffset to the [0, maxOffset] range at the
// model's current dimensions. Mirrors clampDetailScroll: called from the
// WindowSizeMsg handler so a viewport shrink doesn't leave a stale offset
// the user has to scroll through before help reacts to j/k.
func clampHelpOffset(m *Model) {
	total, visible := helpScrollBounds(*m, helpVisibleHeight(*m))
	maxOffset := total - visible
	if maxOffset < 0 {
		maxOffset = 0
	}
	if m.helpOffset > maxOffset {
		m.helpOffset = maxOffset
	}
	if m.helpOffset < 0 {
		m.helpOffset = 0
	}
}

// helpOverlayInnerHeight returns the inner content height of the help
// overlay box (everything inside the rounded border). The box uses
// Padding(0, 1) so vertical padding is zero; the only chrome it owns is
// the 2 border rows. The remaining 4-row margin keeps the modal floating
// rather than consuming the full terminal even on short screens. A 30-row
// cap prevents very tall terminals from rendering an oversized modal.
func helpOverlayInnerHeight(m Model) int {
	if m.height <= 0 {
		return 0
	}
	// Inside the box we render: title (1) + blank (1) + ▲ slot (1) +
	// content (≥ helpMinVisible) + ▼ slot (1). Ensure the inner height is
	// large enough to fit that floor when possible; on shorter terminals,
	// shrink the content window so the boxed popup still fits above the
	// footer and status rows.
	minInner := helpMinVisible + 4
	fit := rootBodyHeight(m) - styleOverlayBox.GetVerticalFrameSize()
	if fit < 0 {
		return 0
	}
	avail := fit - 4 // safety margin
	if avail < minInner {
		if fit < minInner {
			return fit
		}
		return minInner
	}
	if avail > 30 {
		avail = 30
	}
	if avail > fit {
		avail = fit
	}
	return avail
}

// helpVisibleHeight returns the number of scrollable content lines that
// fit inside the help overlay's inner area (innerHeight minus title (1) +
// blank (1) + ▲ slot (1) + ▼ slot (1) = 4 chrome lines).
func helpVisibleHeight(m Model) int {
	inner := helpOverlayInnerHeight(m)
	if inner <= 0 {
		return 0
	}
	v := inner - 4
	if v < helpMinVisible {
		if v < 0 {
			return 0
		}
		return v
	}
	return v
}

// helpScrollBounds returns the total number of scrollable content lines
// and the number of those lines visible at the supplied content height.
// When the model has no height yet (pre-WindowSizeMsg) the visible window
// equals the total so scroll keys become no-ops naturally.
func helpScrollBounds(m Model, visibleHeight int) (total, visible int) {
	if m.height == 0 {
		// Pre-resize: renderHelp emits every logical line verbatim, so the
		// bounds count logical lines and scroll keys stay no-ops.
		total = len(helpContentLines())
		return total, total
	}
	total = len(helpWrappedContentLines(m))
	if visibleHeight < 0 {
		visibleHeight = 0
	}
	visible = min(total, visibleHeight)
	return total, visible
}

// renderHelp renders the keyboard-shortcut overlay with a manual viewport.
// On short terminals the content is clipped to the visible window and the
// `▲` / `▼` indicators reveal off-screen content; the layout reserves a
// slot for each indicator unconditionally so the overlay does not jitter
// as the user scrolls.
func renderHelp(m Model) string {
	var sb strings.Builder
	sb.WriteString(styleHeader.Render("Keyboard Shortcuts") + "\n\n")

	if m.height == 0 {
		// Pre-resize: emit every line verbatim so behavior matches the
		// pre-scroll implementation until the first WindowSizeMsg lands.
		sb.WriteString(strings.Join(helpContentLines(), "\n"))
		sb.WriteByte('\n')
		return sb.String()
	}

	// Wrap to display rows before windowing so total/offset/visible and the
	// ▲/▼ indicators count the same rows the overlay box renders.
	lines := helpWrappedContentLines(m)
	n := len(lines)
	_, visible := helpScrollBounds(m, helpVisibleHeight(m))
	offset := m.helpOffset
	if offset+visible > n {
		offset = n - visible
	}
	if offset < 0 {
		offset = 0
	}

	if offset > 0 {
		sb.WriteString(styleDim.Render("  ▲"))
	}
	sb.WriteByte('\n')

	end := offset + visible
	if end > n {
		end = n
	}
	for _, line := range lines[offset:end] {
		sb.WriteString(line)
		sb.WriteByte('\n')
	}

	if end < n {
		sb.WriteString(styleDim.Render("  ▼"))
	}
	sb.WriteByte('\n')

	return sb.String()
}

// renderHelpBox wraps renderHelp in styleOverlayBox so the keyboard-shortcut
// overlay can be composited as a centered modal on top of the dimmed
// dashboard. The inner width is capped at 70 columns and clamped to
// m.width-4 on narrow terminals.
func renderHelpBox(m Model) string {
	return styleOverlayBox.Width(helpBoxInnerWidth(m)).Render(strings.TrimRight(renderHelp(m), "\n"))
}
