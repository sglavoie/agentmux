package dashboard

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/sglavoie/agentmux/internal/palette"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/layout"
)

// scrollInput is the subset of the renderer's facts the windowed walk reads.
// headings is passed rather than re-derived so the walk charges exactly the
// chrome this render pass is about to draw.
func (in ListInput) scrollInput(headings bool) ScrollInput {
	return ScrollInput{
		Items:         in.Items,
		LastActivity:  in.LastActivity,
		IdleThreshold: in.IdleThreshold,
		GroupHeadings: headings,
	}
}

// anyItemHasNotice reports whether any line in the current projection carries
// something the gutter would draw. Used to decide whether to reserve the notice
// column for the entire render pass so rows stay aligned.
//
// Two things about what it scans are load-bearing. It walks the whole
// projection rather than the rendered window, so scrolling a marked item off
// screen cannot shift every remaining column two cells to the left. And it walks
// the projection rather than in.Items.Rows, so a row the current arrangement
// draws no line for — a member folded away inside a collapsed family — reserves
// nothing on its own; the family above it reserves for it, because a collapsed
// summary rolls its members' unread completions up. Rows is already the filtered
// set, so a session the active filter excluded is in neither.
func anyItemHasNotice(in ListInput) bool {
	for _, it := range in.Items.Items {
		if in.noticeFor(it) != noticeNone {
			return true
		}
	}
	return false
}

// noticeKind is what the gutter has to say about one line.
type noticeKind int

const (
	// noticeNone is the ordinary line: two blank cells, so the marked lines
	// above and below it stay in one column.
	noticeNone noticeKind = iota
	// noticeUnread is a completion the operator has not looked at.
	noticeUnread
	// noticePulse is a state change recent enough to still be worth pointing at.
	noticePulse
)

// noticeFor decides which notice a line carries. Reservation and rendering both
// read this one rule, so the column cannot be reserved by one predicate and
// painted by another — the way a whole render pass acquires a two-cell gutter
// that nothing ever draws in, or worse, loses one it is about to draw in.
//
// A pulse outranks the dot. Both can be true of the same row at once, and the
// pulse is then the same news said louder and more recently. When it decays, or
// when a ModeList keypress clears the pulse layer wholesale, the dot is still
// underneath: seenness is daemon-owned and a completion stays unread until the
// operator has actually looked at the session, not until they have touched the
// dashboard.
//
// A synthetic summary has no window of its own and so never pulses, which is
// why the pulse arm asks for a session first.
func (in ListInput) noticeFor(it Item) noticeKind {
	if s, isSession := in.Items.Session(it); isSession && in.pulsing(s.WindowID) {
		return noticePulse
	}
	if in.Items.HasUnreadNotice(it) {
		return noticeUnread
	}
	return noticeNone
}

// noticePrefix returns the gutter cell for one line (+ its trailing space): the
// state-colored pulse glyph, the attention-colored unread-completion dot, or two
// spaces for a line with no news, so column alignment is preserved across the
// render pass.
//
// Nothing here reads or writes seenness beyond projecting it. A render that
// acknowledged what it drew would clear the news by showing it, and the cursor
// passing over a row is not the operator having read it — clearing the bit stays
// with the daemon and its terminal focus observation.
func noticePrefix(in ListInput, it Item) string {
	switch in.noticeFor(it) {
	case noticePulse:
		s, _ := in.Items.Session(it)
		return stateAccentStyle(s.State).Render(GroupBorderGlyph) + " "
	case noticeUnread:
		return styleUnreadNotice.Render(UnreadNoticeGlyph) + " "
	default:
		return strings.Repeat(" ", noticeColumnWidth)
	}
}

const (
	// summaryChevronExpanded and summaryChevronCollapsed are the collapse
	// affordance. Both are one cell, so a family folding and unfolding does not
	// shift the label beside it.
	summaryChevronExpanded  = "▾"
	summaryChevronCollapsed = "▸"

	// unnamedFamilyLabel is what a family with no readable name renders as. The
	// grouping key is built out of filesystem paths and must never be shown, so a
	// family whose label was lost to a degraded probe says nothing rather than
	// saying the key.
	unnamedFamilyLabel = "(unnamed project)"
)

// summaryCountLabels name the three urgency buckets in a summary's tally. They
// are deliberately NOT the group labels: a heading labels one section and can
// address the operator ("Needs you"), while a summary reports all three buckets
// on one line and has to say each in a couple of cells. Keeping the two
// vocabularies apart is also what keeps a family summary from reading as a
// session row that happens to carry counts.
var summaryCountLabels = [3]string{"attention", "active", "idle"}

// renderSummaryRow paints a family summary as one line, which is what keeps
// "one item costs one line" true for the fit walk and the scroll math.
//
// The line reads chevron, worst-child state icon, family label, then the tally
// of visible members per urgency bucket. The state icon is the summary's whole
// urgency claim — it is the icon of the most urgent member, so a folded family
// hiding a session that needs attention still shows that session's glyph — and
// the tally qualifies it with how many members are behind it.
//
// When the line does not fit, the tally is dropped whole rather than cut. A
// truncated "2 atten…" would read as a smaller number than it is, and the icon
// has already carried the part that must not be lost.
func renderSummaryRow(in ListInput, it Item, width int) string {
	chevron := summaryChevronExpanded
	if it.Collapsed {
		chevron = summaryChevronCollapsed
	}
	label := it.FamilyLabel
	if label == "" {
		label = unnamedFamilyLabel
	}

	group := idleGroup
	icon := ""
	if lead, ok := in.Items.SummaryLead(it, in.LastActivity, in.IdleThreshold); ok {
		group = StateGroup(lead, in.LastActivity, in.IdleThreshold)
		if lead.State != "" {
			icon = palette.StateIcon(lead.State)
		}
	}

	var members []session.RunningSession
	for _, index := range it.Members {
		if index >= 0 && index < len(in.Items.Rows) {
			members = append(members, in.Items.Rows[index])
		}
	}
	if review := ReviewSummary(members); review != "" {
		label += " · " + review
	}
	head := chevron + " " + layout.PadIconCell(icon) + " " + groupLabelStyle(group).Render(label)
	tally := renderSummaryCounts(in.Items.SummaryCounts(it, in.LastActivity, in.IdleThreshold))

	row := head
	if tally != "" && (width <= 0 || layout.StyledWidth(head)+2+layout.StyledWidth(tally) <= width) {
		row = head + "  " + tally
	}
	if width > 0 {
		row = layout.StyledTruncate(row, width, "…")
	}
	return row
}

// renderSummaryCounts renders the per-bucket tally, most urgent first, omitting
// the buckets no visible member sits in. Each count wears its own group's label
// style, so the tally is scannable as color before it is read as text.
func renderSummaryCounts(counts [3]int) string {
	var parts []string
	for group, n := range counts {
		if n == 0 {
			continue
		}
		parts = append(parts, groupLabelStyle(group).Render(fmt.Sprintf("%d %s", n, summaryCountLabels[group])))
	}
	return strings.Join(parts, styleDim.Render(" · "))
}

// heroHintSegment is one run of the hero's hint sentence, marked as prose or as
// a key to press. The split exists because the two read differently: the prose
// recedes and the glyph stands out, which is the same contract the footer keeps.
// An empty dashboard is the one screen with no rows to look at, so the two keys
// that lead out of it must be findable at a glance rather than buried in a dim
// sentence that scans as a caption.
type heroHintSegment struct {
	text string
	key  bool
}

// heroHint is a hint sentence as its segments. The double spaces around each key
// are part of the copy rather than the styling, so the sentence reads the same
// on a terminal that drops color as it does on one that keeps it.
type heroHint []heroHintSegment

// render paints the sentence, key segments in the key style and everything else
// dim.
func (h heroHint) render() string {
	var sb strings.Builder
	for _, segment := range h {
		if segment.key {
			sb.WriteString(styleHeroKey.Render(segment.text))
			continue
		}
		sb.WriteString(styleDim.Render(segment.text))
	}
	return sb.String()
}

// heroAllKeysHint is the trailing half of every hero hint: whatever the empty
// state is, `?` is how the operator finds everything that is not on the screen.
func heroAllKeysHint() heroHint {
	return heroHint{{text: "press  "}, {text: "?", key: true}, {text: "  for all keys"}}
}

// renderEmptyHero renders a centered hero block when there are no rows to
// show. The hint copy distinguishes "no sessions running" from "all rows
// filtered out".
func renderEmptyHero(in ListInput) string {
	hasSessions := in.SessionCount > 0
	hasFilters := !in.Filter.IsEmpty()

	title := layout.Sentence(layout.EmptyText("running sessions", ""))
	detail := in.Setup.Detail
	var hint heroHint
	if in.Loading {
		title = layout.Sentence(layout.LoadingText("sessions"))
		hint = heroAllKeysHint()
	} else if hasSessions && hasFilters {
		title = layout.Sentence(layout.NoMatchText("sessions", "")) + " the active filter"
		hint = append(heroHint{{text: "press  "}, {text: "esc", key: true}, {text: "  to clear filters     "}}, heroAllKeysHint()...)
	} else if in.Setup.Blocked {
		if in.Setup.Title != "" {
			title = in.Setup.Title
		}
		hint = append(heroHint{{text: "press  "}, {text: ":", key: true}, {text: "  for commands     "}}, heroAllKeysHint()...)
	} else {
		hint = append(heroHint{{text: "press  "}, {text: "l", key: true}, {text: "  to launch     "}}, heroAllKeysHint()...)
	}

	hintLine := hint.render()
	width := in.Width
	if width <= 0 {
		width = layout.StyledWidth(title)
		if w := layout.StyledWidth(hintLine); w > width {
			width = w
		}
	}
	body := ""
	for _, line := range layout.WrapWords(title, width) {
		body += layout.Center(styleEmptyHero.Render(line), width) + "\n"
	}
	body += "\n"
	for _, line := range strings.Split(ansi.Wrap(hintLine, width, ""), "\n") {
		body += layout.Center(line, width) + "\n"
	}
	if !in.Loading && !hasSessions && !hasFilters && detail != "" {
		body += "\n"
		for _, paragraph := range strings.Split(detail, "\n") {
			for _, line := range layout.WrapWords(paragraph, max(1, width-4)) {
				body += layout.Center(styleDim.Render(line), width) + "\n"
			}
		}
	}
	return body
}
