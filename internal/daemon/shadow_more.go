package daemon

import (
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/state"
)

// publishEffectiveLocked writes the reduced effective state as the window's
// authoritative visible state. Looping is only asserted when the reducer
// holds ASL knowledge; discovery-driven loop markers (restored titles,
// sibling routing bookkeeping) keep their writers otherwise. Icon or Unseen
// changes stamp one shared PresentationChangedAt; source and looping churn at
// the same icon do not. It also stamps the shadow export metadata: the
// shadow_current_mismatch invariant compares
// the renderer's desired icon against Shadow.EffectiveIcon, so every publish
// path — events, restore, watchdog sweeps, ASL reconciliation, screen probes
// — must move both together or the non-event paths pin a false-positive
// doctor/audit failure until the window's next real event (observed live
// twice: restored windows after a restart, and watchdog-expired windows
// during the 30-minute monitored audit). Callers hold stateMu.
func (h *Handler) publishEffectiveLocked(windowID int, st *state.WindowState, effective state.EffectiveState) {
	observeReviewTurn(st)
	previousIcon := st.Effective.Icon
	if effective.Icon != previousIcon && reviewAttentionIcon(effective.Icon) {
		advanceReviewEpoch(st)
	}
	previousUnseen := st.Unseen
	now := time.Now()
	// The unseen bit is a transition rule, not an invariant of the new icon
	// (see stampUnseenLocked), so it must read st.Effective.Icon while that is
	// still the PREVIOUS icon — before the write below overwrites it.
	h.recordFlightStateLocked(windowID, st, effective, now)
	stampUnseenLocked(st, effective.Icon, false)
	if effective.Icon != previousIcon || st.Unseen != previousUnseen {
		// One publication owns one transition instant even when the icon and unseen
		// bit change together.
		st.PresentationChangedAt = now
	}
	if effective != st.Effective {
		st.Effective = effective
		st.EffectiveGen++
	}
	st.DesiredIcon = effective.Icon
	st.StateSet = true
	if st.Reducer != nil && st.Reducer.LoopStateKnown() {
		st.Looping = effective.Looping
		st.LoopingSet = true
	}
	meta := h.windowMetadata[windowID]
	meta.Shadow.EffectiveIcon = effective.Icon
	meta.Shadow.EffectiveLooping = effective.Looping
	meta.Shadow.EffectiveGen = st.EffectiveGen
	h.windowMetadata[windowID] = meta
	stampBusySinceLocked(st, effective.Icon, now)
	stampPromptKindLocked(st, effective.Icon)
	// The screen idle probe only classifies a ⚡ window, so a decline streak
	// stops describing anything the instant the reduced icon leaves it. This runs
	// AFTER the metadata write above because it republishes the same entry.
	h.retractScreenDeclinesForIconLocked(windowID, effective.Icon)
	h.companionDirty()
}

// stampBusySinceLocked maintains the busy-stretch anchor as an idempotent
// invariant of the visible icon rather than as a transition rule: an
// active-class icon stamps only when the anchor is zero, and every other icon
// zeroes it. That gets each case right without any "previous state" reasoning
// — entering the class stamps because leaving it already zeroed, bolt →
// subagent → bolt inside one turn leaves the original anchor alone, and a
// restored anchor survives its first republish because it is non-zero.
// Reading the clock under stateMu matches markWindowStateDirtyLocked.
// Callers hold stateMu.
func stampBusySinceLocked(st *state.WindowState, icon string, now time.Time) {
	switch icon {
	case "bolt", "subagent", "compact":
		if st.BusySince.IsZero() {
			st.BusySince = now
		}
	default:
		st.BusySince = time.Time{}
		st.ActiveTool = ""
	}
}

// promptKindBlockingIcon reports whether an icon is one a prompt reason may
// describe. The blocking class is the two icons a visible harness prompt can
// two icons a visible harness prompt can raise. Any other icon means no prompt
// is on screen, so no reason is available to explain the row.
func promptKindBlockingIcon(icon string) bool {
	return icon == "key" || icon == "question"
}

// stampPromptKindLocked maintains the blocked-reason string as an invariant of
// the visible icon, in stampBusySinceLocked's shape rather than
// stampUnseenLocked's: it needs no "previous state" reasoning because the
// question it answers — is a prompt on screen right now — is fully settled by
// the icon this publish installs.
//
// It is HALF a writer on purpose. It only ever clears; the kind itself is
// supplied by the screen probe that read it, under the same stateMu critical
// section that folded the prompt into the reducer (see
// recordCodexPromptProbeStateLocked). That split is what keeps a stale reason
// from outliving its prompt. A prompt kind is written on exactly one path — a
// probe that saw the prompt — but the icon can leave the blocking class on
// paths the probe never runs: a hook stop, a watchdog expiry, a process exit, an
// ASL reconciliation, a restore. Putting the clear at the choke point every one
// of those already moves through is what makes "the row shows no reason unless
// one is visible" a property rather than a list of remembered call sites.
//
// The kind is left alone while the icon stays blocking, which is what lets a
// re-probe of a still-visible prompt overwrite it with a fresher reading —
// including a different kind at the same icon, since command_approval and
// permission_grant both raise 🔑. Callers hold stateMu.
func stampPromptKindLocked(st *state.WindowState, icon string) {
	if !promptKindBlockingIcon(icon) {
		st.PromptKind = ""
	}
}

// stampUnseenLocked maintains the unseen bit from the icon this publish is about
// to install. Unlike stampBusySinceLocked it cannot be an invariant of the new
// icon alone, because "resting and unread" and "resting and already read" are the
// same icon: only the transition into rest carries the news. So it reads
// st.Effective.Icon as the PREVIOUS icon and must be called before
// publishEffectiveLocked overwrites it. Three rules, in the order a reader wants
// them:
//
//   - any icon that is not resting clears the bit — a window that went back to
//     work has nothing unread about it;
//   - entering rest from anywhere else records whether the user was looking:
//     unfocused means the finished turn went unwitnessed, focused means they
//     watched it land;
//   - resting and staying resting leaves the bit exactly as it is. This is the
//     load-bearing case. A republish is not new news, and the focus observation
//     clears the bit out of band, so re-deriving it here would let any watchdog
//     sweep, restore, or probe re-raise a row the user just cleared by looking
//     at it. It is also what makes a daemon restart quiet: a restored stop
//     republishes as stop and keeps the seen state it persisted with.
//
// It deliberately fires INDEPENDENTLY OF MUTE. Mute suppresses a notification;
// it says nothing about whether the user has seen the row, and a muted window
// that finished unwatched is exactly as unread as a loud one. herdr entangles
// the two (its completion transition assigns seen from the notification
// suppression flag) and inherits the bug where muting a pane silently marks its
// output read. Callers hold stateMu.
func stampUnseenLocked(st *state.WindowState, icon string, focused bool) {
	const resting = "stop"
	switch {
	case icon != resting:
		st.Unseen = false
	case st.Effective.Icon == resting:
		// Already at rest: not news. Leave the bit alone.
	default:
		st.Unseen = !focused
	}
}
