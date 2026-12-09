package daemon

import (
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/events"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// cancelStopHold drops any stop still waiting on the hold timer for windowID.
// Called when a newer authoritative event supersedes the held stop so it can no
// longer fire and repaint a stale icon.
func (h *Handler) cancelStopHold(windowID int) {
	h.resetStopCommitMu.Lock()
	h.stateMu.Lock()
	dropped, ok := h.cancelStopHoldLocked(windowID)
	h.stateMu.Unlock()
	h.resetStopCommitMu.Unlock()

	if ok {
		h.recordSupersededStopHold(dropped)
	}
}

// cancelStopHoldLocked is the state-critical variant used when the pending or
// claimed stop must be removed atomically with another window mutation. Callers
// hold resetStopCommitMu and stateMu, in that order, so a callback cannot pass
// its final claim check until the superseding mutation has either canceled it
// or completed after it. It returns the dropped hold so the caller can record
// the diagnostic row once both locks are released.
func (h *Handler) cancelStopHoldLocked(windowID int) (pendingStopHold, bool) {
	pending, ok := h.pendingStopHolds[windowID]
	if !ok {
		return pendingStopHold{}, false
	}
	if pending.timer != nil {
		pending.timer.Stop()
	}
	delete(h.pendingStopHolds, windowID)
	return pending, true
}

// cancelStopHoldForProcessExitLocked retires a held stop only when the exiting
// process is the producer that emitted it. A window routinely carries several
// ordinary process groups at once — an interactive parent plus its `claude -p`
// children, or a sibling session — and settling one of them proves nothing about
// the others, so an uncorrelated exit must leave the hold armed with its original
// quiet period and deadline. Callers hold resetStopCommitMu and stateMu, in that
// order, and pass the window's pre-settlement facts.
func (h *Handler) cancelStopHoldForProcessExitLocked(
	windowID int,
	identity protocol.HarnessProcessIdentity,
	facts []protocol.SourceFactSnapshot,
) (pendingStopHold, bool) {
	pending, ok := h.pendingStopHolds[windowID]
	if !ok {
		return pendingStopHold{}, false
	}
	owner, known := heldStopProcessOwner(pending, facts)
	if !known || owner != identity {
		return pendingStopHold{}, false
	}
	return h.cancelStopHoldLocked(windowID)
}

// heldStopProcessOwner resolves which harness process produced a held stop. The
// delivery's own validated fingerprint is authoritative. An unstamped legacy
// delivery falls back to the reducer's ownership of the exact fact that stop
// would have updated, which is still a statement about that one producer rather
// than about the window. A stop whose producer cannot be identified either way
// keeps waiting on its own gate: converging at the deadline is correct, while
// attributing it to whichever process happened to exit is not.
func heldStopProcessOwner(pending pendingStopHold, facts []protocol.SourceFactSnapshot) (protocol.HarnessProcessIdentity, bool) {
	if pending.req.Normalized == nil {
		return protocol.HarnessProcessIdentity{}, false
	}
	if identity, ok := protocol.CanonicalHarnessProcessIdentity(pending.req.Normalized.HarnessProcess); ok {
		return identity, true
	}
	for _, fact := range facts {
		if fact.Source() != pending.req.Normalized.Source {
			continue
		}
		return protocol.CanonicalHarnessProcessIdentity(protocol.HarnessProcessIdentity{
			Harness:    fact.HarnessProcessHarness,
			PID:        fact.HarnessProcessPID,
			StartToken: fact.HarnessProcessStartToken,
		})
	}
	return protocol.HarnessProcessIdentity{}, false
}

// recordSupersededStopHold writes the diagnostic row for a terminal hold a
// newer authoritative event retired before it could paint. Reset-class holds
// keep their pre-existing silent cancellation: they are a sub-second debounce,
// not a withheld terminal state a consumer needs to reason about.
func (h *Handler) recordSupersededStopHold(pending pendingStopHold) {
	if pending.class != stopHoldClassTerminal {
		return
	}
	h.appendStopHoldEvent(pending.req, protocol.StopHoldOutcomeSuperseded, time.Since(pending.armedAt))
}

// recordBypassedStopHold writes the diagnostic row for a terminal hold that a
// verified harness-process exit retired. The exit settles the window's terminal
// state itself, so unlike the confirmed and deadline releases there is no
// committed stop to stamp the outcome on.
func (h *Handler) recordBypassedStopHold(pending pendingStopHold) {
	if pending.class != stopHoldClassTerminal {
		return
	}
	h.appendStopHoldEvent(pending.req, protocol.StopHoldOutcomeBypassed, time.Since(pending.armedAt))
}

// supersedesStopHold reports whether an incoming state update should cancel a
// stop still held before the reducer. Any reducer-visible non-terminal action
// proves the harness is still working — a fresh prompt (a new turn), a tool
// call, a subagent, a compaction, a permission or elicitation prompt, a
// recoverable failure — as does an explicit wipe (user_clear/clear) or the
// operator marking the tab active (user_active). The held
// stop is stale in every one of those cases, so it must not paint.
// Reset-flow cleanup (req.ResetFlow) is deliberately excluded: the held stop is
// kept so applyResetFlowLocked can fold it into the same user_clear when the
// hold commits.
//
// A clean SubagentStop is excluded too. It reaches here as the legacy "active"
// scalar, but it reports a subagent finishing — typically a background agent
// that outlived its parent's turn — not the parent working again. Cancelling on
// it drops the parent's only Stop, leaving its ⚡ for a screen probe to settle.
func supersedesStopHold(req protocol.Request) bool {
	if req.ResetFlow {
		return false
	}
	if req.IsPrompt {
		return true
	}
	if req.Action == "active" && req.Normalized != nil && events.IsSubagentStopEvent(req.Normalized.Event) {
		return false
	}
	switch req.Action {
	case "user_clear", "user_active", "clear", "active", "subagent", "compact", "permission", "elicitation", "failure":
		return true
	default:
		return false
	}
}
