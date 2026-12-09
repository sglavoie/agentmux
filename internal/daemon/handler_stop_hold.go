package daemon

import (
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/daemon/rendering"
	"github.com/sglavoie/agentmux/internal/hookevent"
)

// resetFlowStopDelay gives late reset markers a brief chance to reach the
// daemon before an ordinary stop hook paints a stop icon. It mirrors the
// hook-side transition delay while TypeStateUpdate remains in use. It is the
// release delay for the reset hold class only.
var resetFlowStopDelay = 500 * time.Millisecond

// defaultStopConfirmDelay and defaultStopConfirmTimeout mirror the
// [defaults.stop_confirm] config defaults so a Handler built without
// SetStopConfirm gates stops the way a configured daemon does. daemon.Run
// overrides both from config at startup.
const (
	defaultStopConfirmDelay   = 6 * time.Second
	defaultStopConfirmTimeout = 15 * time.Second
)

// stopHoldClass names why a stop is being held before it reaches the reducer.
// Each class owns its own release rule.
type stopHoldClass int

const (
	// stopHoldClassReset holds a reset-sensitive stop so a late reset marker
	// still has a chance to fold into the same transition.
	stopHoldClassReset stopHoldClass = iota
	// stopHoldClassTerminal holds a stop that would otherwise paint 🛑 while the
	// harness is still working on its own, until the confirmed-idle gate
	// releases it.
	stopHoldClassTerminal
)

// stopHoldRetryInterval is how often a terminal hold re-checks the confirmation
// gate once its quiet period has elapsed. It tracks the screen-probe cadence so
// a confirmation is acted on within one probe cycle instead of riding to the
// deadline.
const stopHoldRetryInterval = rendering.Interval

// pendingStopHold is one stop the handler is withholding from the reducer.
// quietUntil and deadline are the two halves of the terminal class's release
// rule: the hold commits only once the quiet period has elapsed *and* the
// harness's own idle probe has confirmed, with deadline as the hard convergence
// bound for a window nothing ever confirms.
//
// backgroundWork is set once the probe has seen the pane still running work in
// the background (screenstate.VetoBackgroundTask) since the hold armed. From
// then on every such reading pushes deadline back (holdStopForBackgroundWork),
// so the stop paints only once that work is gone from the screen or the pane
// can no longer be read.
type pendingStopHold struct {
	timer          *time.Timer
	seq            uint64
	claimed        bool
	class          stopHoldClass
	req            protocol.Request
	armedAt        time.Time
	quietUntil     time.Time
	deadline       time.Time
	confirmed      bool
	confirmedBy    protocol.StopConfirmedBy
	backgroundWork bool
}

func (h *Handler) holdStopForConfirmation(req protocol.Request, payload hookevent.HookPayload) bool {
	if req.Action != "stop" {
		return false
	}

	h.stateMu.Lock()
	if h.runtimeSlotClosedLocked(req.WindowID) {
		// Nothing is held for a closed runtime slot: a hold left armed there
		// would keep a timer for a session that is gone. The stop goes on to
		// applyStateUpdate, which refuses it.
		h.stateMu.Unlock()
		return false
	}
	class, ok := stopHoldClassFor(req, payload, h.terminalStopHoldArmableLocked(req))
	if !ok {
		h.stateMu.Unlock()
		return false
	}
	delay := resetFlowStopDelay
	if class == stopHoldClassTerminal {
		delay = h.stopConfirmDelay
	}
	if delay <= 0 {
		h.stateMu.Unlock()
		return false
	}

	if h.pendingStopHolds == nil {
		h.pendingStopHolds = make(map[int]pendingStopHold)
	}
	previous, rearm := h.pendingStopHolds[req.WindowID]
	now := time.Now()
	armedAt := now
	if rearm {
		if previous.timer != nil {
			previous.timer.Stop()
		}
		// A re-arm replaces the stop being withheld, not the hold itself: the
		// window has been withholding continuously since the first arm, so the
		// original arm time keeps measuring the real wait and any idle evidence
		// already gathered for this pane stays valid.
		armedAt = previous.armedAt
	}
	// The quiet period restarts with each withheld stop, but the hard deadline
	// runs from the first arm: a harness that keeps re-firing Stop must not be
	// able to push convergence out indefinitely. The reset class has no second
	// gate, so its deadline is simply its release time.
	quietUntil := now.Add(delay)
	deadline := quietUntil
	if class == stopHoldClassTerminal {
		deadline = armedAt.Add(h.stopConfirmTimeout)
		if rearm && previous.backgroundWork && previous.deadline.After(deadline) {
			// The background work that pushed the first stop's deadline back is
			// still the reason this one waits.
			deadline = previous.deadline
		}
		if deadline.Before(quietUntil) {
			quietUntil = deadline
		}
	}
	h.nextStopHoldSeq++
	seq := h.nextStopHoldSeq
	if !rearm {
		// Accepting the held stop is a window-scoped state transition even though
		// its reducer fact is not applied until the timer commits. Advance the
		// receipt now so an off-lock screen observation captured before this stop
		// cannot clear or cancel it as if no event had landed. A clear that
		// captures after this point may cancel this exact pending generation while
		// holding stateMu; replacing it with another held stop advances the receipt
		// again and makes that older clear observation stale.
		//
		// Exactly one bump per hold, never per arm: over a multi-second terminal
		// hold every extra bump would discard the in-flight probe evidence the
		// gate depends on, and a re-arm caused by genuine new activity has already
		// advanced the receipt through the normal reducer path.
		h.ensureWindowStateLocked(req.WindowID).ShadowSeq++
	}
	timer := time.AfterFunc(quietUntil.Sub(now), func() {
		h.stopHoldTimerFired(req.WindowID, seq)
	})
	h.pendingStopHolds[req.WindowID] = pendingStopHold{
		timer:          timer,
		seq:            seq,
		class:          class,
		req:            req,
		armedAt:        armedAt,
		quietUntil:     quietUntil,
		deadline:       deadline,
		confirmed:      previous.confirmed,
		confirmedBy:    previous.confirmedBy,
		backgroundWork: previous.backgroundWork,
	}
	h.stateMu.Unlock()

	if class == stopHoldClassTerminal && !rearm {
		h.appendStopHoldEvent(req, protocol.StopHoldOutcomeHeld, 0)
	}
	return true
}

// stopHoldTimerFired is the single per-window timer callback. It runs the
// terminal class's AND gate first: a quiet period that elapsed without
// confirmation buys another probe interval rather than a commit.
func (h *Handler) stopHoldTimerFired(windowID int, seq uint64) {
	if h.rearmStopHoldForConfirmation(windowID, seq) {
		return
	}
	h.commitStopHold(windowID, seq)
}

// rearmStopHoldForConfirmation reports whether the fired hold went back to
// waiting instead of committing. Only stateMu is taken — the re-arm is pure
// timer bookkeeping and must never acquire resetStopCommitMu behind it, which
// would invert the commit path's lock order.
func (h *Handler) rearmStopHoldForConfirmation(windowID int, seq uint64) bool {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	pending, ok := h.pendingStopHolds[windowID]
	if !ok || pending.seq != seq || pending.claimed {
		return false
	}
	if pending.class != stopHoldClassTerminal || pending.confirmed {
		return false
	}
	now := time.Now()
	if !now.Before(pending.deadline) {
		return false
	}
	next := now.Add(stopHoldRetryInterval)
	if next.After(pending.deadline) {
		next = pending.deadline
	}
	if pending.timer != nil {
		pending.timer.Reset(next.Sub(now))
	}
	return true
}

// confirmStopHoldLocked records that the harness's own idle probe settled the
// window while a terminal stop was being withheld, and reports whether a hold
// took ownership of that evidence. A true result means the native stop is the
// one about to paint, so the probe must not settle a synthetic stop of its own.
//
// Confirmation is only half the gate: before the quiet period elapses it is
// recorded and nothing else, so the already-armed timer still decides at
// quietUntil. Afterwards there is nothing left to wait for and the commit is
// pulled in immediately. Re-confirming an already-confirmed hold is still a true
// result: the tab stays ⚡ until the commit lands, so the probe keeps observing
// the same idle evidence and must keep being told the held stop owns it.
// Callers hold stateMu.
func (h *Handler) confirmStopHoldLocked(windowID int, source protocol.SourceID) bool {
	pending, ok := h.pendingStopHolds[windowID]
	if !ok || pending.class != stopHoldClassTerminal {
		return false
	}
	pending.confirmed = true
	pending.confirmedBy = stopConfirmedByProbe(source)
	h.pendingStopHolds[windowID] = pending
	if !time.Now().Before(pending.quietUntil) && pending.timer != nil {
		pending.timer.Reset(0)
	}
	return true
}

// holdStopForBackgroundWork records that the pane behind a withheld terminal
// stop still shows work running in the background — Claude's "· 1 shell" mode
// line, Codex's "1 background terminal running". The harness's turn really did
// end, so the stop is honest, but nobody has anything to answer yet: the
// deadline moves to a full stop_confirm.timeout from now, and any confirmation
// gathered before the work showed up is dropped. The probe reads a held pane
// every tick, well inside that timeout, so the hold lasts exactly as long as the
// work stays on screen and then gets a whole timeout to confirm the idle pane or
// be superseded by the turn the finished work starts. A pane that can no longer
// be read stops pushing, and the native stop paints at the deadline as before.
// Safe to call off the state lock.
func (h *Handler) holdStopForBackgroundWork(windowID int) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	pending, ok := h.pendingStopHolds[windowID]
	if !ok || pending.class != stopHoldClassTerminal || pending.claimed {
		return
	}
	pending.backgroundWork = true
	pending.confirmed = false
	pending.confirmedBy = ""
	if deadline := time.Now().Add(h.stopConfirmTimeout); deadline.After(pending.deadline) {
		pending.deadline = deadline
	}
	h.pendingStopHolds[windowID] = pending
}

// stopHoldWaitsOnBackgroundLocked reports whether windowID's ⚡ is a terminal
// stop being withheld over background work. Such a window is bounded by its
// hold's deadline, not by the watchdog. Callers hold stateMu.
func (h *Handler) stopHoldWaitsOnBackgroundLocked(windowID int) bool {
	pending, ok := h.pendingStopHolds[windowID]
	return ok && pending.class == stopHoldClassTerminal && pending.backgroundWork
}

// stopConfirmedByProbe spells one probe source as the release evidence of a held
// terminal stop. The three idle probe source keys are exactly the three probe
// members of the StopConfirmedBy vocabulary, so a released stop keeps the
// documented `probe:<harness>` provenance.
func stopConfirmedByProbe(source protocol.SourceID) protocol.StopConfirmedBy {
	return protocol.StopConfirmedBy(string(source.Kind) + ":" + source.Key)
}
