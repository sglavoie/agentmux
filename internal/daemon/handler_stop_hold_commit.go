package daemon

import (
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/events"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/daemon/rendering"
)

func (h *Handler) commitStopHold(windowID int, seq uint64) {
	h.stateMu.Lock()
	pending, ok := h.pendingStopHolds[windowID]
	if !ok || pending.seq != seq {
		h.stateMu.Unlock()
		return
	}
	// Keep the claimed generation addressable until its reducer application is
	// complete. A receipt-valid Codex clear that lands before the final commit
	// boundary can therefore cancel this callback even after its timer fired.
	pending.claimed = true
	if pending.class == stopHoldClassTerminal && !pending.confirmed {
		// The quiet period kept elapsing without the harness ever confirming, so
		// the hard deadline is what releases this stop.
		pending.confirmedBy = protocol.StopConfirmedByDeadline
	}
	h.pendingStopHolds[windowID] = pending
	h.stateMu.Unlock()

	if h.afterDeferredStopClaimForTest != nil {
		h.afterDeferredStopClaimForTest(windowID, seq)
	}

	// The commit mutex is the linearization boundary with Codex clear (and the
	// ordinary superseding-event cancellation prelude). Revalidate the claimed
	// map entry after acquiring it: if clear won while the callback was between
	// claim and application, the entry is gone and this callback is inert. If
	// the callback wins, superseding events wait until the Stop has advanced the
	// reducer receipt and then make their decision against that applied state.
	h.resetStopCommitMu.Lock()
	defer h.resetStopCommitMu.Unlock()
	h.stateMu.Lock()
	pending, ok = h.pendingStopHolds[windowID]
	if !ok || pending.seq != seq || !pending.claimed {
		h.stateMu.Unlock()
		return
	}
	req := pending.req
	if pending.class == stopHoldClassTerminal {
		req = h.refreshHeldStopRequestLocked(req)
		req.StopHoldWaitedMs = int(time.Since(pending.armedAt).Milliseconds())
		req.StopConfirmedBy = pending.confirmedBy
		req.StopHoldOutcome = protocol.StopHoldOutcomeDeadline
		if pending.confirmed {
			req.StopHoldOutcome = protocol.StopHoldOutcomeConfirmed
		}
	}
	h.stateMu.Unlock()

	h.handleStateUpdate(req)

	h.stateMu.Lock()
	if pending, ok := h.pendingStopHolds[windowID]; ok && pending.seq == seq {
		delete(h.pendingStopHolds, windowID)
	}
	h.stateMu.Unlock()
}

// refreshHeldStopRequestLocked re-reads the volatile window metadata the held
// stop captured at arm time. A terminal hold can wait the whole configured
// timeout, long enough for the tab title, profile, or visible icon to move on,
// so the committed stop must carry what the window looks like now. It mirrors
// probeClaudeIdleWindow's shape: read WindowState under stateMu, materialize
// plain values, then dispatch off-lock. Mutedness deliberately has no captured
// copy — the notifier consults Handler.IsMuted at dispatch time, so it is
// already read fresh. Callers hold stateMu.
func (h *Handler) refreshHeldStopRequestLocked(req protocol.Request) protocol.Request {
	st, ok := h.windowStateLocked(req.WindowID)
	if !ok {
		return req
	}
	if st.LastSessionTitle != "" {
		req.SessionTitle = st.LastSessionTitle
	}
	if st.LastAccount != "" {
		req.Account = st.LastAccount
	}
	req.CurrentIconState = rendering.DesiredIcon(st)
	return req
}

// pendingTerminalStopSnapshotLocked is the export view of a stop this window is
// still withholding. Only the terminal class is exported: a reset hold is a
// 500ms debounce nothing can observe, while a terminal hold is a visible state
// the window is deliberately not showing yet, and the one whose failure to
// converge (stop_hold_stuck) is otherwise invisible. Callers hold stateMu.
func (h *Handler) pendingTerminalStopSnapshotLocked(windowID int) *protocol.PendingTerminalStop {
	pending, ok := h.pendingStopHolds[windowID]
	if !ok || pending.class != stopHoldClassTerminal {
		return nil
	}
	return &protocol.PendingTerminalStop{
		ArmedAt:        pending.armedAt.Unix(),
		QuietUntil:     pending.quietUntil.Unix(),
		Deadline:       pending.deadline.Unix(),
		Confirmed:      pending.confirmed,
		Class:          protocol.StopHoldClassTerminal,
		BackgroundWork: pending.backgroundWork,
	}
}

// stopHoldDecisionReason maps a hold outcome to its stable decision reason.
// Only outcomes that end the hold without committing its stop get their own
// row; the release outcomes (confirmed, deadline) are stamped on the stop the
// hold commits.
func stopHoldDecisionReason(outcome protocol.StopHoldOutcome) (string, bool) {
	switch outcome {
	case protocol.StopHoldOutcomeHeld:
		return suppressionReasonTerminalStopHeld, true
	case protocol.StopHoldOutcomeSuperseded:
		return suppressionReasonTerminalStopSuperseded, true
	case protocol.StopHoldOutcomeBypassed:
		return suppressionReasonTerminalStopBypassed, true
	default:
		return "", false
	}
}

// appendStopHoldEvent records one synthetic EventTerminalStopHold row for a
// stop the handler is withholding from the reducer. Nothing is applied and no
// icon changes, so the row follows the suppressed-event append shape: the
// window's own effective state is both the before and after evidence.
func (h *Handler) appendStopHoldEvent(req protocol.Request, outcome protocol.StopHoldOutcome, waited time.Duration) {
	reason, ok := stopHoldDecisionReason(outcome)
	if !ok || req.WindowID <= 0 {
		return
	}
	h.stateMu.Lock()
	h.touchWindowMetadataLocked(req)
	st := h.ensureWindowStateLocked(req.WindowID)
	effective := events.EffectiveStateEvidence(st.Effective)
	event := events.SuppressedSessionEvent(req, req.Action, reason, rendering.DesiredIcon(st))
	event.Event = protocol.EventTerminalStopHold
	event.StopHoldOutcome = outcome
	event.StopHoldWaitedMs = int(waited.Milliseconds())
	event.DecisionReason = reason
	event.ReducerDecision = protocol.DecisionSuppressed
	event.ReducerReason = reason
	event.ReducerInputAction = req.Action
	event.RouteEvidence = ensureDirectRouteEvidence(req)
	event.EffectiveBefore = &effective
	event.EffectiveAfter = &effective
	event = h.appendEventLocked(req.WindowID, event)
	h.stateMu.Unlock()
	h.recordDecisionEvent(event)
}
