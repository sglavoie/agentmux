package daemon

import (
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/activity"
	"github.com/sglavoie/agentmux/internal/daemon/asl"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/daemon/state"
)

// sweepStale evaluates reducer retention plus per-fact and per-window
// staleness. Acknowledged retention is fixed internal policy and runs even when
// every configurable stale threshold is disabled; otherwise an idle window
// could retain an acknowledged cutoff forever after it crosses the one-hour
// boundary. Idleness is the accumulated in-process observed time (see
// advanceWindowIdle/advanceFactIdle) — activity timestamps are never rewritten
// and never compared across a scheduling gap. Individual source facts expire
// on their own thresholds (SourceExpired); the whole-window legacy scalar
// clears — with its one-shot "Session idle" notification — only when the
// window as a whole has been idle past its threshold (WatchdogStale).
//
// includeDirectSlots permits isolated reducer tests to sweep unregistered
// slots. Production passes false and sweeps registered runtime sessions only.
func (h *Handler) sweepStale(now time.Time, credit time.Duration, gapTick bool, includeDirectSlots bool) bool {
	staleThresholdsEnabled := h.staleThresholds.AnySet()
	type staleEntry struct {
		windowID int
		account  string
		title    string
		pipeMode bool
		notify   bool
	}
	var stale []staleEntry
	changedWindows := 0

	h.stateMu.Lock()
	for windowID, st := range h.store {
		if !includeDirectSlots && !isRuntimeSyntheticSlot(windowID) {
			continue
		}
		compacted := 0
		if st.Reducer != nil {
			compacted = st.Reducer.Compact(now.Unix())
			if compacted > 0 {
				// Retention compaction is a reducer mutation even though acknowledged
				// facts do not contribute visible state. Advance the receipt so a
				// screen observation captured before compaction cannot settle over a
				// different persisted fact set.
				st.ShadowSeq++
			}
		}

		account := st.LastAccount
		// A stop withheld while its pane still shows background work running is
		// bounded by its own deadline, which the probe pushes back only while
		// that work is on screen: the ⚡ it keeps is not an idle window.
		backgroundHeld := h.stopHoldWaitsOnBackgroundLocked(windowID)
		expired, aslExecuting := 0, false
		if staleThresholdsEnabled && !backgroundHeld {
			expired, aslExecuting = h.expireStaleFactsLocked(windowID, st, now, credit, gapTick)
		}

		action := st.LastAction
		windowStale := false
		if staleThresholdsEnabled && (action == "active" || action == "subagent" || action == "compact") {
			if threshold := h.staleThresholds.Resolve(account, action); threshold > 0 {
				idle := st.AdvanceIdle(now, credit, gapTick)
				// An authoritative ASL turn or verification lease is live
				// evidence the loop is still working this window; the bolt is
				// not cleared out from under it.
				windowStale = idle >= threshold && (action != "active" || !aslExecuting) && !backgroundHeld
			}
		} else if staleThresholdsEnabled {
			st.ResetIdle()
		}

		switch {
		case windowStale:
			title := st.LastSessionTitle
			pipe := st.LastPipeMode
			notify := !st.NotifiedStale
			if notify {
				st.NotifiedStale = true
			}
			// Reset so the next idle/clear/active does not try to re-clear an
			// icon we just cleared, and so the lastKnownAction fallback returns
			// "". eventLog is intentionally preserved across the sweep so
			// detail-pane history survives until the session closes.
			st.LastAction = ""
			st.LastActiveEvent = ""
			st.CopilotToolPermissionState = state.CopilotToolPermissionNone
			st.SubagentCount = 0
			st.DesiredIcon = ""
			st.StateSet = true
			if st.Reducer != nil {
				// The stale facts were already expired individually above;
				// re-reduce so surviving facts (attention/terminal icons, ASL
				// leases) keep the tab rather than being wiped with the scalar.
				// The busy anchor is left to publishEffectiveLocked's invariant:
				// clearing it here would restart the timer on a window whose
				// surviving fact keeps it in the active class without interruption.
				h.publishEffectiveLocked(windowID, st, st.Reducer.Reduce(now.Unix()))
			} else {
				// A nil-reducer window never reaches publishEffectiveLocked, so
				// the anchor would otherwise stay live on a swept window.
				st.BusySince = time.Time{}
				st.ActiveTool = ""
			}
			h.appendWatchdogEventLocked(windowID, windowID, now, eventWatchdogStale, "stale", "",
				"no activity for "+st.IdleDuration().Truncate(time.Second).String()+
					" (threshold "+h.staleThresholds.Resolve(account, action).String()+")")
			h.syncRendererMetadataLocked(windowID)
			h.markWindowDirtyLocked(windowID)
			stale = append(stale, staleEntry{
				windowID: windowID,
				account:  account,
				title:    title,
				pipeMode: pipe,
				notify:   notify,
			})
		case compacted > 0 || expired > 0:
			// Retention compaction or per-fact expiry without a whole-window
			// clear: publish the new reduction; only an actual visible change
			// forces a checkpoint write. An invisible retention-only mutation still
			// marks persistence dirty so the checkpoint drops the expired cutoffs.
			before := st.Effective
			h.publishEffectiveLocked(windowID, st, st.Reducer.Reduce(now.Unix()))
			h.syncRendererMetadataLocked(windowID)
			if st.Effective != before {
				h.markWindowDirtyLocked(windowID)
			} else {
				h.markWindowActivityDirtyLocked(windowID)
			}
			changedWindows++
		}
	}
	h.stateMu.Unlock()

	for _, s := range stale {
		if h.guard != nil {
			h.guard.Clear(s.windowID)
		}
		if s.notify {
			h.maybeNotify(s.windowID, s.title, s.account, "stale", s.pipeMode)
		}
	}
	return len(stale) > 0 || changedWindows > 0
}

// expireStaleFactsLocked advances the per-fact idle accumulators for one
// window and expires the individual source facts whose accumulated idle time
// exceeded their per-icon threshold. It reports how many facts expired and
// whether an authoritative ASL lease is currently executing (a live
// turn/verification lease the watchdog has NOT judged stale) — while one is,
// bolt facts from other sources are protected: a long tool call that emits no
// hooks must not lose its ⚡ while the loop's heartbeats prove work is still
// running. The ASL fact itself still expires on its own threshold (heartbeats
// keep a healthy run's fact fresh); it then loses ⚡ but keeps 🔁 — only a
// finish event or two-miss reconciliation releases the lease. Callers hold
// stateMu.
func (h *Handler) expireStaleFactsLocked(windowID int, st *state.WindowState, now time.Time, credit time.Duration, gapTick bool) (expired int, aslExecuting bool) {
	if st.Reducer == nil {
		return 0, false
	}
	type pendingExpiry struct {
		fact      protocol.SourceFactSnapshot
		threshold time.Duration
		idle      time.Duration
	}
	var expiries []pendingExpiry
	seen := make(map[protocol.SourceID]bool)
	for _, fact := range st.Reducer.Facts() {
		src := fact.Source()
		action := activity.StaleActionForIcon(fact.Icon)
		if action == "" || fact.Acked {
			continue
		}
		seen[src] = true
		threshold := h.staleThresholds.Resolve(st.LastAccount, action)
		idle := st.AdvanceFactIdle(fact, now, credit, gapTick)
		factStale := threshold > 0 && idle >= threshold
		if fact.Kind == protocol.SourceASL && fact.LeaseLive && !factStale &&
			(fact.Phase == state.ASLPhaseTurn || fact.Phase == state.ASLPhaseVerification) {
			aslExecuting = true
		}
		if factStale {
			expiries = append(expiries, pendingExpiry{fact: fact, threshold: threshold, idle: idle})
		}
	}
	// Accumulators for facts that no longer contribute an active-class icon
	// (retired, acked, or advanced to another state) are dropped so the map
	// cannot grow with dead sources.
	st.RetainFactIdle(seen)
	for _, p := range expiries {
		if aslExecuting && p.fact.Icon == "bolt" && p.fact.Kind != protocol.SourceASL {
			continue
		}
		if !st.Reducer.ExpireFact(p.fact.Source(), p.fact.Seq, now.Unix()) {
			continue
		}
		st.ForgetFactIdle(p.fact.Source())
		expired++
		h.appendWatchdogEventLocked(windowID, p.fact.OriginWindowID, now, eventSourceExpired, p.fact.Action,
			string(p.fact.Kind)+":"+p.fact.Key,
			p.fact.Icon+" fact idle for "+p.idle.Truncate(time.Second).String()+
				" (threshold "+p.threshold.String()+")")
	}
	// A watchdog expiry acknowledges live source facts in place, a real reducer
	// mutation that carries no per-source sequence of its own. Advance the
	// window-wide receipt generation once so an authoritative idle observation
	// captured before this sweep is discarded rather than allowed to settle over
	// the freshly self-healed state.
	if expired > 0 {
		st.ShadowSeq++
	}
	return expired, aslExecuting
}

// dropClosedWindowsLocked removes every closed window's live state. Callers
// hold stateMu and run finishClosedWindows after releasing it.
func (h *Handler) dropClosedWindowsLocked(now time.Time, closed map[int]struct{}) {
	for id := range closed {
		delete(h.store, id)
		h.recordWindowClosedLocked(id, now)
		// A stop still held for the window has nothing left to paint. Left
		// armed it would commit after the close, bring the window's state
		// back, and notify about a session that is gone: for a runtime slot,
		// with the binding that named it already released.
		if pending, held := h.pendingStopHolds[id]; held {
			if pending.timer != nil {
				pending.timer.Stop()
			}
			delete(h.pendingStopHolds, id)
		}
	}
	h.expireTombstonesLocked(now)
	// ASL miss streaks and supervision records are per-window leases; a closed
	// window can never corroborate a run again, so both go with it.
	stillOpen := func(windowID int) bool {
		_, gone := closed[windowID]
		return !gone
	}
	h.aslMissStreak.Retain(func(ref asl.LeaseRef) bool { return stillOpen(ref.WindowID) })
	h.aslSupervisors.RetainWindows(stillOpen)
	for runID, slot := range h.aslRuntimeRuns {
		if !stillOpen(slot) {
			delete(h.aslRuntimeRuns, runID)
		}
	}
	for id := range closed {
		// Idle-sample stabilization streaks are per-window: a closed window's
		// pane can produce no further screen evidence, so its streaks (and the
		// evidence generations they track) go with it.
		h.idleSamples.ClearWindow(id)
		// Screen-probe decline streaks have the same property for the same
		// reason: a closed pane will never be classified again, so a streak left
		// behind would be a permanently frozen count that no later frame can ever
		// advance or clear. No sweep beyond this one is needed — unlike
		// aslMissStreak, whose leases can vanish while their window lives, a
		// decline ref is keyed by window and a fixed probe source key, so window
		// closure is the only way an entry can become unreachable.
		h.declines.RetractWindow(id)
	}
}

// finishClosedWindows cancels the work keyed by each closed window that lives
// outside stateMu. Callers have released stateMu.
func (h *Handler) finishClosedWindows(closed map[int]struct{}) {
	for id := range closed {
		// Notifier cooldown/pending entries are keyed by window ID too. Without
		// cleanup the notifier's per-(window, action) cooldown map grows
		// linearly with closed windows, and a stale pending permission timer
		// for a dead window would fire well after the window itself is gone.
		if h.notifier != nil {
			h.notifier.PurgeWindow(id)
		}
		// State-guard entries are keyed by window ID and otherwise only removed
		// by idle/clear/user_clear events. A window closed without firing a
		// terminal hook would leak its guardEntry for the daemon's lifetime.
		if h.guard != nil {
			h.guard.Clear(id)
		}
	}
}

// recordWindowClosedLocked stamps the durable diagnostics for a closed window
// and starts (or refreshes) its bounded tombstone. Callers hold stateMu.
func (h *Handler) recordWindowClosedLocked(windowID int, now time.Time) {
	meta := h.windowMetadata[windowID]
	meta.Watchdog.LastEvent = eventWindowClosed
	meta.Watchdog.LastReason = "runtime session closed; live state garbage-collected"
	meta.Watchdog.LastAt = now.Unix()
	meta.Watchdog.ClosedAt = now.Unix()
	// The live decline maps are purged for this window in the same critical
	// section, so a retained streak here would be a count the daemon can no
	// longer explain, advance, or clear.
	meta.Watchdog.ScreenDeclines = nil
	h.windowMetadata[windowID] = meta
	if h.windowTombstones == nil {
		h.windowTombstones = make(map[int]time.Time)
	}
	if _, ok := h.windowTombstones[windowID]; !ok {
		h.tombstoneOrder = append(h.tombstoneOrder, windowID)
	}
	h.windowTombstones[windowID] = now
}

// reviveTombstoneLocked clears a window's tombstone when the ID is live again
// (slot ID reuse, or an event racing the close re-created state). Callers
// hold stateMu.
func (h *Handler) reviveTombstoneLocked(windowID int) {
	if _, ok := h.windowTombstones[windowID]; !ok {
		return
	}
	delete(h.windowTombstones, windowID)
	for i, id := range h.tombstoneOrder {
		if id == windowID {
			h.tombstoneOrder = append(h.tombstoneOrder[:i:i], h.tombstoneOrder[i+1:]...)
			break
		}
	}
	meta := h.windowMetadata[windowID]
	meta.Watchdog.ClosedAt = 0
	h.windowMetadata[windowID] = meta
}

// expireTombstonesLocked enforces the tombstone bound: entries older than
// windowTombstoneRetention, or beyond maxWindowTombstones (oldest first), are
// dropped together with their durable metadata. Callers hold stateMu.
func (h *Handler) expireTombstonesLocked(now time.Time) {
	keep := h.tombstoneOrder[:0]
	for _, id := range h.tombstoneOrder {
		closedAt, ok := h.windowTombstones[id]
		if !ok {
			continue
		}
		if now.Sub(closedAt) >= windowTombstoneRetention {
			delete(h.windowTombstones, id)
			delete(h.windowMetadata, id)
			continue
		}
		keep = append(keep, id)
	}
	h.tombstoneOrder = keep
	for len(h.tombstoneOrder) > maxWindowTombstones {
		id := h.tombstoneOrder[0]
		h.tombstoneOrder = h.tombstoneOrder[1:]
		delete(h.windowTombstones, id)
		delete(h.windowMetadata, id)
	}
}
