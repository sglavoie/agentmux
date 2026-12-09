package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/sglavoie/agentmux/tui/asl"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/launch"
	"github.com/sglavoie/agentmux/tui/layout"
	tuiplans "github.com/sglavoie/agentmux/tui/plans"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

func daemonHealthDegraded(m Model) bool {
	return healthIssueDegraded(m, dashboard.HealthIssueDaemon)
}

func hookHealthDegraded(m Model) bool {
	return healthIssueDegraded(m, dashboard.HealthIssueHooks)
}

// healthIssueDegraded reports whether the named issue has been observed to be in
// trouble. HealthUnknown is not degraded: a check that has never run is not
// evidence of a problem any more than it is evidence of health, and reporting it
// as either is what the session's "unobserved checks reported as healthy"
// criterion cuts both ways against.
func healthIssueDegraded(m Model, id string) bool {
	issue, ok := dashboard.FindHealthIssue(healthIssues(m), id)
	if !ok {
		return false
	}
	return issue.State == dashboard.HealthWarning || issue.State == dashboard.HealthFailed
}

func fallbackStatusText(m Model) string {
	switch m.mode {
	case ModeSearch:
		if strings.TrimSpace(m.filterText) != "" {
			return "Filter sessions: /" + m.filterText
		}
		return "Filter sessions"
	case ModeConfirm:
		if verb, ok := sessionactions.ConfirmVerbText(m.confirmAction); ok {
			// Mid-sentence, so the verb loses its leading capital.
			return "Confirm " + strings.ToLower(verb[:1]) + verb[1:]
		}
		if strings.TrimSpace(m.confirmAction) != "" {
			return "Confirm " + m.confirmAction
		}
		return "Confirm action"
	case ModePicker:
		return pickerStatusText(m)
	case ModeConfigPicker:
		if m.activeConfigPickerPurpose() == launch.ConfigPickerWorktreeReopen {
			return "Choose worktree replacement profile"
		}
		if m.configPickerReturnMode == ModePicker {
			return "Choose launch profile"
		}
		return "Choose profile"
	case ModeHelp:
		return "Help"
	case ModeDetail:
		if location := detailLocation(m); location != "" {
			return "Session details: " + location
		}
		return "Session details"
	case ModeActions:
		return "Session actions"
	case ModeCommandPalette:
		n := len(m.commandResults)
		return fmt.Sprintf("Command Palette: %d result%s", n, plural(n))
	case ModeSessionSearch:
		if m.sessionLoading {
			return "Past Sessions: loading"
		}
		n := len(m.sessionResults)
		return fmt.Sprintf("Past Sessions: %d result%s", n, plural(n))
	case ModeSessionView:
		return sessionViewStatusText(m)
	case ModeDeleteChoice:
		return "Delete session"
	case ModeChipPicker:
		return "Choose " + chipPickerStatusLabel(m.chipPickerKind)
	case ModeFeedback:
		return "Action feedback"
	case ModeHealth:
		return "Health details"
	case ModeProjectSwitcher:
		// The applied scope, not the highlighted one. The cursor moves while the
		// operator reads the list and the filter behind the overlay has not
		// changed yet; naming the highlight here would say the dashboard is
		// showing something it is not.
		if applied := m.activeFilter.Project; applied != "" {
			return "Switch project: " + applied
		}
		return "Switch project: all projects"
	case ModeMessageDetail:
		if m.messageDetailIdx >= 0 && m.messageDetailIdx < len(m.viewerMessages) {
			return fmt.Sprintf("Message detail: %d/%d", m.messageDetailIdx+1, len(m.viewerMessages))
		}
		return "Message detail"
	case ModePlanSearch:
		// The same count and in-flight word the header shows.
		n := len(m.planResults)
		label := strings.TrimSuffix(tuiplans.SearchInput{Loading: m.planLoading, Scanning: planScanning(m)}.LoadingLabel(), "…")
		if label != "" && n == 0 {
			return "Plans: " + label
		}
		text := fmt.Sprintf("Plans: %d result%s", n, plural(n))
		if label != "" {
			text += " · " + label
		}
		return text
	case ModePlanView:
		return planViewStatusText(m)
	case ModeWorktrees:
		if m.worktreeActionInFlight {
			return "Worktrees: lifecycle action in progress"
		}
		if m.worktreeLoading {
			if len(m.worktreeEntries) > 0 {
				return fmt.Sprintf("Worktrees: refreshing %d cached", len(m.worktreeEntries))
			}
			return "Worktrees: loading"
		}
		if len(m.worktreeFiltered) == len(m.worktreeEntries) {
			return fmt.Sprintf("Worktrees: %d managed", len(m.worktreeEntries))
		}
		return fmt.Sprintf("Worktrees: %d/%d visible", len(m.worktreeFiltered), len(m.worktreeEntries))
	case ModeASLRuns:
		switch aslView(m) {
		case asl.ViewLoading:
			return "Runs: loading"
		case asl.ViewUnavailable:
			return "Runs: agent-session-loop unavailable"
		}
		return fmt.Sprintf("Runs: %d need action / %d runs", asl.NeedsActionCount(m.aslRows), len(m.aslRows))
	case ModeASLResponse:
		if m.aslResponse.InFlight {
			return "Runs: submitting"
		}
		if total := len(m.aslResponse.QuestionIDs); total > 1 {
			return fmt.Sprintf("Runs: answering question %d of %d", m.aslResponse.QuestionIdx+1, total)
		}
		if m.aslResponse.Kind == asl.ResponsePaused {
			return "Runs: reply and resume"
		}
		return "Runs: reply"
	case ModePlanRun:
		if m.planRun.InFlight {
			return "Plans: checking"
		}
		return "Plans: run"
	case ModeSend:
		if m.send.InFlight {
			return "Send: sending"
		}
		if m.send.FocusKeys {
			return "Send: keys"
		}
		return "Send: text"
	case ModeLiveSessionPicker:
		return fmt.Sprintf("Choose live session: %d candidate%s", len(m.livePickerCandidates), plural(len(m.livePickerCandidates)))
	default:
		// ModeList is the only mode that reaches here, and it is taken before
		// fallbackStatusText runs: the dashboard's slot is feedback, not status.
		return ""
	}
}

func pickerStatusText(m Model) string {
	selected := selectedPickerCount(m.pickerSelected)
	total := len(m.pickerSessions)
	visible := len(m.pickerFilteredIdx)
	base := fmt.Sprintf("Launch Sessions: %d selected · in %s", selected, commands.LaunchDestination())
	if m.pickerCursor >= 0 && m.pickerCursor < len(m.pickerFilteredIdx) {
		if profile := m.pickerEffectiveProfile(m.pickerFilteredIdx[m.pickerCursor]); profile != "" {
			base += " · profile " + profile
		}
	}
	switch {
	case total == 0:
		return base
	case visible == total:
		return fmt.Sprintf("%s · %d session%s", base, total, plural(total))
	default:
		return fmt.Sprintf("%s · %d/%d visible", base, visible, total)
	}
}

func selectedPickerCount(selected map[int]bool) int {
	count := 0
	for _, ok := range selected {
		if ok {
			count++
		}
	}
	return count
}

func sessionViewStatusText(m Model) string {
	if m.viewerSession != nil {
		project := m.viewerSession.Project
		if project == "" {
			project = "(unknown)"
		}
		n := len(m.viewerMessages)
		return fmt.Sprintf("Transcript: %s · %d message%s", project, n, plural(n))
	}
	return "Transcript viewer"
}

func planViewStatusText(m Model) string {
	if m.viewerPlan != nil {
		name := m.viewerPlan.Name
		if name == "" {
			name = "(unnamed)"
		}
		return fmt.Sprintf("Plan: %s", name)
	}
	return "Plan viewer"
}

func chipPickerStatusLabel(kind chipPickerKind) string {
	switch kind {
	case chipPickerHarness:
		return "harness"
	case chipPickerProfile:
		return "profile"
	case chipPickerProject:
		return "project"
	default:
		return "option"
	}
}

// Reserve the route to the retained notice before truncating its diagnostic.
func fitFeedbackStatus(text string, width int) string {
	const route = ": feedback ↵"
	if width <= 0 {
		return oneLineStatusText(text) + " · " + route
	}
	if width < layout.Width(route)+5 {
		return layout.Truncate(route, width, "…")
	}
	room := width - layout.Width(route) - 3
	return layout.PadRight(layout.Truncate(oneLineStatusText(text), room, "…"), room) + " · " + route
}

func fitStatusBarText(text string, width int) string {
	text = oneLineStatusText(text)
	if width <= 0 {
		return text
	}
	if layout.Width(text) > width {
		text = layout.Truncate(text, width, "…")
	}
	return layout.PadRight(text, width)
}

func oneLineStatusText(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return "Agent Mux"
	}
	return " " + text
}

func statusBarStyle(sev statusSeverity) lipgloss.Style {
	switch sev {
	case statusInfo:
		return styleStatusInfo
	case statusSuccess:
		return styleStatusSuccess
	case statusWarning:
		return styleStatusWarning
	case statusError:
		return styleStatusError
	default:
		return styleStatusIdle
	}
}
