package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/tui/asl"
	"github.com/sglavoie/agentmux/tui/layout"
)

type statusSeverity int

const (
	statusIdle statusSeverity = iota
	statusInfo
	statusSuccess
	statusWarning
	statusError
)

type statusMessage struct {
	Text     string
	Severity statusSeverity
	Details  bool
}

// renderStatusBar draws the one status row every root composition reserves.
//
// On the dashboard the row is a feedback slot rather than a status line, so an
// empty message renders as a genuinely blank row of the same width instead of
// falling back to the app's name. The slot has to be legibly empty: a reserved
// row that always said something is a row the eye stops checking, and the whole
// point of reserving it is that the next thing to appear there is news.
// It reads the model's clock rather than the wall clock, because that is the
// clock the toasts' deadlines were stamped against. The two used to differ: a
// toast pushed under an injected clock expired instantly when the row measured
// it against time.Now(), so a message the model was plainly holding never
// reached the screen.
func renderStatusBar(m Model) string {
	msg := currentStatusMessage(m, modelNow(m))
	if msg.Text == "" {
		return statusBarStyle(statusIdle).Render(layout.PadRight("", m.width))
	}
	line := fitStatusBarText(msg.Text, m.width)
	if msg.Details {
		line = fitFeedbackStatus(msg.Text, m.width)
	}
	return statusBarStyle(msg.Severity).Render(line)
}

func currentStatusMessage(m Model, now time.Time) statusMessage {
	if msg, ok := latestActiveToastStatus(m, now); ok {
		return msg
	}
	return fallbackStatusMessage(m)
}

func latestActiveToastStatus(m Model, now time.Time) (statusMessage, bool) {
	for _, t := range m.toasts {
		if strings.TrimSpace(t.Text) == "" {
			continue
		}
		if !t.Expires.IsZero() && !now.Before(t.Expires) {
			continue
		}
		return statusMessage{
			Text:     t.Text,
			Details:  t.Persistent,
			Severity: toastStatusSeverity(t.Severity),
		}, true
	}
	return statusMessage{}, false
}

func toastStatusSeverity(sev toastSeverity) statusSeverity {
	switch sev {
	case toastSuccess:
		return statusSuccess
	case toastWarning:
		return statusWarning
	case toastError:
		return statusError
	default:
		return statusInfo
	}
}

func fallbackStatusMessage(m Model) statusMessage {
	if m.actionErr != nil {
		return statusMessage{Text: "Action error: " + m.actionErr.Error(), Severity: statusError}
	}
	if m.mode == ModeList {
		// The dashboard's slot reports what just happened and nothing else. A
		// toast or an action error has already been taken above; everything
		// below this point is standing state, and standing state now has one
		// place on the frame each. Counts are in the group headings, the row's
		// state is the row's own icon and the inspector's summary, and every
		// health reading — the topology outage included, which reaches the issue
		// model as HealthIssueTopology — is the header's indicator. Repeating
		// any of them here would cost the slot its meaning: a row that is never
		// blank cannot announce anything by filling.
		return statusMessage{}
	}
	if msg, ok := topologyStatus(m, modelNow(m)); ok {
		return msg
	}
	if msg, ok := modeErrorStatus(m); ok {
		return msg
	}
	if text := degradedHealthText(m); text != "" {
		return statusMessage{Text: text, Severity: statusWarning}
	}
	if m.mode == ModeSessionSearch && m.sessionRefreshInFlight {
		if count := len(m.sessionResults); count > 0 {
			return statusMessage{
				Text:     fmt.Sprintf("Scanning transcripts… showing %d cached result%s; updates automatically", count, plural(count)),
				Severity: statusInfo,
			}
		}
		return statusMessage{Text: "Scanning transcripts… results will update automatically", Severity: statusInfo}
	}
	return statusMessage{Text: fallbackStatusText(m), Severity: statusIdle}
}

// topologyStatus is the live window tree's own slot in the status bar, ranked
// directly below action errors so a refresh problem never displaces the report
// of something the operator just asked for.
//
// A refresh failure is only fatal while the dashboard is cold — no successful
// refresh has ever landed, so there is nothing to keep showing and the red
// `session refresh failed` is the whole truth. Once a tree has been rendered, an outage is
// a degradation rather than a failure: the rows stay, and the only question is
// how old they have become. Below the threshold nothing is said at all, because
// a dashboard that shouts about a two-second gap between refreshes teaches the
// operator to ignore it.
func topologyStatus(m Model, now time.Time) (statusMessage, bool) {
	age, warm := topologyAge(m, now)
	if !warm {
		if m.err != nil {
			return statusMessage{Text: "Session refresh failed: " + m.err.Error(), Severity: statusError}, true
		}
		return statusMessage{}, false
	}
	if age < protocol.TopologyStaleAfter {
		return statusMessage{}, false
	}
	return statusMessage{
		Text:     fmt.Sprintf("Session refresh delayed; showing cached sessions (%ds old)", int(age/time.Second)),
		Severity: statusWarning,
	}, true
}

// topologyAge reports how old the window tree currently on screen is: the age
// it already carried when it was applied plus everything elapsed since. Adding
// the elapsed term is what lets the warning appear during an outage, when no
// message is arriving to recompute anything.
//
// The threshold is protocol.TopologyStaleAfter, the daemon's own — but the
// verdict is not. A daemon Stale flag describes one snapshot at the moment it
// answered and says nothing about a refresh that never reached a daemon at all,
// so the age the operator is warned about has to be derived here. The flag
// remains the sole authority over whether topology may drive terminal updates.
//
// A backwards clock is clamped to zero. The false return is the cold state.
func topologyAge(m Model, now time.Time) (time.Duration, bool) {
	if m.topologyObservedAt.IsZero() {
		return 0, false
	}
	age := m.topology.Age + now.Sub(m.topologyObservedAt)
	if age < 0 {
		return 0, true
	}
	return age, true
}

func modeErrorStatus(m Model) (statusMessage, bool) {
	switch m.mode {
	case ModeSessionSearch, ModeDeleteChoice:
		if m.sessionSearchErr != nil {
			return statusMessage{Text: "Search error: " + m.sessionSearchErr.Error(), Severity: statusError}, true
		}
		if m.sessionRefreshErr != nil {
			return statusMessage{
				Text:     sentenceCase(sessionRefreshErrorLabel(m)) + ": " + m.sessionRefreshErr.Error(),
				Severity: statusError,
			}, true
		}
	case ModeChipPicker:
		if chipPickerSourceMode(m) == ModePlanSearch {
			if m.planSearchErr != nil {
				return statusMessage{Text: "Search error: " + m.planSearchErr.Error(), Severity: statusError}, true
			}
			if m.planRefreshErr != nil {
				return statusMessage{Text: "Refresh error: " + m.planRefreshErr.Error(), Severity: statusError}, true
			}
		} else {
			if m.sessionSearchErr != nil {
				return statusMessage{Text: "Search error: " + m.sessionSearchErr.Error(), Severity: statusError}, true
			}
			if m.sessionRefreshErr != nil {
				return statusMessage{
					Text:     sentenceCase(sessionRefreshErrorLabel(m)) + ": " + m.sessionRefreshErr.Error(),
					Severity: statusError,
				}, true
			}
		}
	case ModeSessionView, ModeMessageDetail:
		if m.viewerLoadErr != nil {
			return statusMessage{Text: "Read error: " + m.viewerLoadErr.Error(), Severity: statusError}, true
		}
	case ModePlanSearch:
		if m.planSearchErr != nil {
			return statusMessage{Text: "Search error: " + m.planSearchErr.Error(), Severity: statusError}, true
		}
		if m.planRefreshErr != nil {
			return statusMessage{Text: "Refresh error: " + m.planRefreshErr.Error(), Severity: statusError}, true
		}
	case ModePlanView:
		if m.planViewerLoadErr != nil {
			return statusMessage{Text: "Read error: " + m.planViewerLoadErr.Error(), Severity: statusError}, true
		}
	case ModeWorktrees:
		if m.worktreeErr != nil {
			return statusMessage{Text: "Refresh error: " + m.worktreeErr.Error(), Severity: statusError}, true
		}
		if len(m.worktreeWarnings) > 0 {
			return statusMessage{Text: fmt.Sprintf("Worktrees: %d warning%s", len(m.worktreeWarnings), plural(len(m.worktreeWarnings))), Severity: statusWarning}, true
		}
	case ModeASLRuns:
		if m.aslErr != nil {
			return statusMessage{Text: sentenceCase(m.aslErr.Error()), Severity: statusError}, true
		}
		if m.aslNotice != "" {
			return statusMessage{Text: sentenceCase(m.aslNotice), Severity: statusWarning}, true
		}
		if aslView(m) == asl.ViewStale {
			return statusMessage{Text: "Runs: read-only, showing the last snapshot", Severity: statusWarning}, true
		}
	case ModeASLResponse:
		if m.aslResponse.Notice != "" {
			return statusMessage{Text: sentenceCase(m.aslResponse.Notice), Severity: statusWarning}, true
		}
	}
	return statusMessage{}, false
}

// sentenceCase capitalizes a message's first letter, whatever its width.
func sentenceCase(s string) string { return layout.Sentence(s) }

// daemonHealthDegraded and hookHealthDegraded are the status bar's reading of
// two named issues. They ask the issue model rather than re-testing the raw
// fields, so the degraded-health line, the header hint strip, and the details
// overlay cannot disagree about whether a check is degraded.
//
// Topology is deliberately NOT folded into them even though it is now an issue
// of its own: topologyStatus already owns that slot above, with its own cold and
// warm wordings, and a second claim on the same condition one rank lower would
// be the duplication this consolidation exists to remove.
//
// Configuration is likewise left out. Its notice has a banner and is dismissible,
// and letting a dismissible warning drive the status line would either survive
// the dismissal or let the dismissal reach the line that reports real failures.
// degradedHealthText names which reading is degraded and, outside the health
// details themselves, where the full reading lives: the line shows on views
// that have no health indicator of their own, so "Health degraded" alone left
// the operator to guess both what was wrong and where to look.
func degradedHealthText(m Model) string {
	var subject string
	switch daemon, hooks := daemonHealthDegraded(m), hookHealthDegraded(m); {
	case daemon && hooks:
		subject = "Daemon and hook health degraded"
	case daemon:
		subject = "Daemon health degraded"
	case hooks:
		subject = "Hook health degraded"
	default:
		return ""
	}
	if m.mode == ModeHealth {
		return subject
	}
	return subject + " · details: \":\" Show Health Details on the dashboard"
}
