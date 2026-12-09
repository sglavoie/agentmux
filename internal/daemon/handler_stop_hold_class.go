package daemon

import (
	"strings"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/hookevent"
)

// stopHoldClassFor reports which hold class an incoming stop belongs to and
// whether it should be held at all. The terminal class claims every stop the
// bypass matrix left armable (terminalArmable); a bypassed stop falls back to
// the reset class exactly as before the confirmed-idle gate existed.
func stopHoldClassFor(req protocol.Request, payload hookevent.HookPayload, terminalArmable bool) (stopHoldClass, bool) {
	if req.Action != "stop" || req.ContextLimit || req.ResetFlow {
		return stopHoldClassReset, false
	}
	if terminalArmable {
		return stopHoldClassTerminal, true
	}
	if resetSensitiveStop(req, payload) {
		return stopHoldClassReset, true
	}
	return stopHoldClassReset, false
}

// resetSensitiveStop reports whether a stop is one a late reset marker may
// still fold into the same user_clear transition.
func resetSensitiveStop(req protocol.Request, payload hookevent.HookPayload) bool {
	switch req.Event {
	case "Stop", "SessionEnd", "agentStop", "sessionEnd":
		return true
	case "Notification", "notification":
		return strings.EqualFold(strings.TrimSpace(payload.EffectiveNotificationType()), "agent_idle")
	default:
		return false
	}
}

// terminalStopHoldArmableLocked applies the bypass matrix. Every condition that
// makes a confirmed-idle hold impossible or pointless is decided once, at arm
// time, so the stop either enters the terminal class or keeps the behaviour it
// had before the gate existed. Repeated probe read failures are deliberately
// absent: they are knowable only after arming, and a pane that stays unreadable
// is exactly where the native hook must still be trusted at the deadline.
func (h *Handler) terminalStopHoldArmableLocked(req protocol.Request) bool {
	if !h.stopConfirmEnabled || h.stopConfirmDelay <= 0 {
		return false
	}
	// A session is confirmed by reading its pane. Without a reader or probe,
	// the hold would only ride to the deadline.
	if h.runtimeScreens == nil || !harnessHasRuntimeStopProbe(stopHoldTargetHarness(req)) {
		return false
	}
	if req.PipeMode {
		// Non-interactive children are excluded from probing, so a hold would
		// always ride to the deadline for nothing.
		return false
	}
	if !harnessHasStopProbe(stopHoldTargetHarness(req)) {
		return false
	}
	// Reduce already masks "stop" while an ASL lease is live, so the icon
	// outcome is identical and the hold would only add latency.
	if st, ok := h.windowStateLocked(req.WindowID); ok && st.Effective.Looping {
		return false
	}
	return true
}

// harnessHasStopProbe reports whether the harness owning the target pane has an
// idle stop probe able to confirm a held stop.
func harnessHasStopProbe(name string) bool {
	switch harness.NormalizeKnown(name) {
	case harness.Claude, harness.Codex, harness.Copilot:
		return true
	default:
		return false
	}
}

// stopHoldTargetHarness resolves the pane the stop is being held for. Direct
// legacy state_update requests predate the producer/target split and use
// Harness for both roles.
func stopHoldTargetHarness(req protocol.Request) string {
	if req.TargetHarnessSet {
		return req.TargetHarness
	}
	return req.Harness
}
