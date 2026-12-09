package dashboard

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/sglavoie/agentmux/tui/layout"
	"github.com/sglavoie/agentmux/tui/theme"
)

// ── details overlay ──────────────────────────────────────────────────────────

var (
	styleHealthOK      = lipgloss.NewStyle().Foreground(theme.Color(theme.Primary))
	styleHealthWarning = lipgloss.NewStyle().Foreground(theme.Color(theme.Amber))
	styleHealthFailed  = lipgloss.NewStyle().Foreground(theme.Color(theme.Red))
)

func healthStateStyle(s HealthState) lipgloss.Style {
	switch s {
	case HealthOK:
		return styleHealthOK
	case HealthWarning:
		return styleHealthWarning
	case HealthFailed:
		return styleHealthFailed
	default:
		return styleDim
	}
}

// HealthInput is the complete, explicit rendering state for the health details
// overlay's inner content. Width is the content width inside the overlay box and
// Height is the rows the scrollable body may spend including its ▲/▼ markers;
// the heading is drawn outside that budget.
type HealthInput struct {
	Issues []HealthIssue
	Width  int
	Height int
	Offset int
}

// healthDetailIndent is the column the sub-lines of an issue start at: the two
// cells its glyph and the following space occupy, plus two more so the block
// reads as subordinate to its heading.
const healthDetailIndent = "    "

// HealthLines is the complete, unwindowed body of the overlay: one block per
// issue, separated by a blank line. It is exported because the scroll arithmetic
// in the root needs the same line count the renderer will page through, and two
// answers to that question is how an offset ends up pointing past the end.
//
// Content WRAPS rather than truncating, which is why the line count depends on
// the width. A joined hooks error and a list of drifted profiles are the payload
// here, and half a diagnostic is worse than a scrollbar: an operator who reads
// `amx config hooks-syn` cannot run it, and one who reads the first clause of an
// error draws a conclusion the second clause would have ruled out.
func HealthLines(in HealthInput) []string {
	width := in.Width
	if width < 1 {
		width = 1
	}
	var lines []string
	for i, issue := range in.Issues {
		if i > 0 {
			lines = append(lines, "")
		}
		style := healthStateStyle(issue.State)
		if issue.Dismissed {
			style = styleDim
		}
		head := issue.State.Glyph() + " " + issue.Title + " — " + issue.Summary
		lines = append(lines, healthWrap(head, "", width, style)...)
		for _, detail := range issue.Details {
			lines = append(lines, healthSubLines(detail, width)...)
		}
		if issue.Observed != "" {
			lines = append(lines, healthSubLines(issue.Observed, width)...)
		}
		if issue.Remedy != "" {
			lines = append(lines, healthSubLines("fix: "+issue.Remedy, width)...)
		}
		if issue.Dismissed {
			lines = append(lines, healthSubLines("dismissed for this session", width)...)
		} else if issue.Dismissible {
			lines = append(lines, healthSubLines("press d to dismiss this notice for the session", width)...)
		}
	}
	return lines
}

func healthSubLines(text string, width int) []string {
	return healthWrap(text, healthDetailIndent, width, styleDim)
}

// healthWrap lays plain text out at width and renders each resulting row with
// style. The indent is charged against the width and repeated on every
// continuation row, so a wrapped detail stays both inside the box and visibly
// subordinate to the heading above it. Styling is applied per row rather than
// before wrapping, because the wrapper measures plain text.
func healthWrap(text, indent string, width int, style lipgloss.Style) []string {
	if text == "" {
		return nil
	}
	budget := width - layout.Width(indent)
	if budget < 1 {
		budget = 1
	}
	rows := layout.WrapHard(text, budget)
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, style.Render(indent+row))
	}
	return out
}

// RenderHealth draws the overlay's inner content: a heading carrying the overall
// reading, then a window over HealthLines with its ▲/▼ markers.
func RenderHealth(in HealthInput) string {
	width := in.Width
	if width < 0 {
		width = 0
	}
	var sb strings.Builder
	sb.WriteString(healthHeader(in.Issues, width))
	sb.WriteByte('\n')

	lines := HealthLines(in)
	if len(lines) == 0 {
		sb.WriteString(styleDim.Render("  (no health checks available)"))
		sb.WriteByte('\n')
		return sb.String()
	}

	window := layout.ListWindowFor(len(lines), in.Offset, in.Height)
	if window.ShowTop {
		sb.WriteString(styleDim.Render("  ▲"))
		sb.WriteByte('\n')
	}
	for i := window.Start; i < window.End; i++ {
		sb.WriteString(lines[i])
		sb.WriteByte('\n')
	}
	if window.ShowBottom {
		sb.WriteString(styleDim.Render("  ▼"))
		sb.WriteByte('\n')
	}
	return sb.String()
}

// healthHeader names the overlay and states the overall reading beside it, in
// the same words the compact header entry point will use.
func healthHeader(issues []HealthIssue, width int) string {
	label := HealthCompactLabel(issues)
	line := "Health"
	if label != "" {
		line += " · " + label
	}
	return layout.StyledTruncate(healthStateStyle(HealthOverall(issues)).Render(line), width, "…")
}
