package debug

import (
	"strings"

	"github.com/sglavoie/agentmux/internal/daemon/activity"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// screenDeclineStillCurrent reports whether a window's retained screen-probe
// decline evidence still describes its health RIGHT NOW, which is the only
// thing screenstate_persistent_decline claims. The streak means "the classifier
// is refusing this pane's screen and the tab is stuck on ⚡"; the moment either
// half stops being true the failure has to retract, even though the evidence
// that produced it is legitimately retained.
//
// Two conditions, in the order they can go wrong:
//
//  1. The window is still live. A closed window is already exempt one level up
//     as a tombstone, but a window no longer reported at all is equally not
//     a pane anyone is looking at. When live topology was unavailable the join never
//     ran (liveByID is nil), and suppressing the finding for the whole report
//     would hide the fault it exists for, so the export's own view stands alone.
//
//  2. The screen probe is still eligible for it. The probe classifies a window
//     only while its reduced icon is the ⚡ activity.ScreenProbeEligibleIcon names,
//     so a native stop, a blocking prompt, an error, or a clear/reset recovers
//     the window by taking it out of the probe's reach entirely — and the probe
//     then has no further tick in which to notice. Every icon the export reports
//     for the window is checked rather than one chosen field: the renderer's
//     intent, the reducer's authoritative answer, and the live tab title are
//     three views of the same window, and a window that is genuinely still stuck
//     shows ⚡ in all of them.
func screenDeclineStillCurrent(meta protocol.WindowDebugMetadata, liveByID map[int]protocol.WindowLiveMetadata, id int) bool {
	live, joined := protocol.WindowLiveMetadata{}, liveByID != nil
	if joined {
		if live = liveByID[id]; !live.Found {
			return false
		}
	}
	icons := make([]string, 0, 3)
	if meta.Renderer.StateSet || meta.Renderer.DesiredIcon != "" {
		icons = append(icons, meta.Renderer.DesiredIcon)
	}
	if meta.Shadow.EffectiveGen > 0 {
		icons = append(icons, meta.Shadow.EffectiveIcon)
	}
	// A found live window always contributes its icon, including the empty one.
	// Found already separates "no such window" from "the tab is
	// there", so an empty state on a tab that exists is not a missing reading —
	// it is the clear/reset itself, and it is the only reading of the three that
	// cannot be stale. Skipping it would let an export captured before the
	// daemon republished keep the finding alive off its own two bolt values
	// after the operator has already cleared the pane.
	if joined {
		icons = append(icons, live.IconState)
	}
	// No reported icon at all is not evidence of a stuck ⚡; a decline streak
	// with nothing to attribute it to is stale by definition.
	if len(icons) == 0 {
		return false
	}
	for _, icon := range icons {
		if !activity.ScreenProbeEligibleIcon(icon) {
			return false
		}
	}
	return true
}

func isPromptSessionEvent(event protocol.SessionEvent) bool {
	switch strings.ToLower(strings.TrimSpace(event.Event)) {
	case "userpromptsubmit", "userpromptsubmitted":
		return true
	default:
		return false
	}
}

func isUnknownProducerFact(fact protocol.SourceFactSnapshot) bool {
	if fact.Kind != protocol.SourceLegacy || fact.Acked || (fact.Icon == "" && !fact.LeaseLive) {
		return false
	}
	return strings.HasPrefix(fact.Key, "win:") || strings.HasPrefix(fact.Key, "window:")
}

func isEvictableAcknowledgedFact(fact protocol.SourceFactSnapshot) bool {
	if !fact.Acked || fact.Terminated {
		return false
	}
	return fact.Kind != protocol.SourceASL || !fact.LeaseLive
}

func hasASLFact(facts []protocol.SourceFactSnapshot) bool {
	for _, fact := range facts {
		if fact.Kind == protocol.SourceASL {
			return true
		}
	}
	return false
}

func allFactsAcked(facts []protocol.SourceFactSnapshot) bool {
	for _, fact := range facts {
		if !fact.Acked {
			return false
		}
	}
	return true
}

func countFindings(findings []doctorFinding, severity string) int {
	n := 0
	for _, finding := range findings {
		if finding.Severity == severity {
			n++
		}
	}
	return n
}
