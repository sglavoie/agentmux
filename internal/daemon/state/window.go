package state

import (
	"time"

	"github.com/sglavoie/agentmux/internal/conversation"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// WindowState is the daemon's mutable per-window state. Handler.stateMu remains
// the single guard for all access.
type WindowState struct {
	Activity                   time.Time
	LastAction                 string
	LastAccount                string
	LastHarness                string
	LastActiveEvent            string
	CopilotToolPermissionState CopilotToolPermissionState
	SubagentCount              int
	PendingReset               ResetFlowState
	NotifiedStale              bool
	ContextLimitNotified       bool
	LastSessionTitle           string
	LastPipeMode               bool
	Muted                      bool
	EventLog                   []protocol.SessionEvent
	Looping                    bool
	LoopingSet                 bool
	DesiredIcon                string
	StateSet                   bool
	Dirty                      bool
	Seq                        uint64
	RenderFailures             int
	LastRenderError            string
	GuardAction                string
	GuardExpiresAt             time.Time

	// BusySince is the start of the window's current active-class stretch —
	// the moment the reduced effective icon entered bolt/subagent/compact —
	// and is zero whenever the window is not busy.
	BusySince time.Time
	// ActiveTool is the current tool name only; transient and never persisted.
	ActiveTool string

	// PresentationChangedAt is the last time the dashboard-visible icon or unseen
	// bit changed. It is deliberately independent of Activity and BusySince: a
	// maintenance republish must not make old attention look new, while a focus
	// observation that marks a resting row read is itself a visible transition.
	PresentationChangedAt time.Time
	// ReviewEpoch changes for meaningful new attention, independently of activity.
	ReviewEpoch string
	ReviewTurn  string

	// Unseen marks a window that came to rest on a turn the user has not looked
	// at yet. The polarity is deliberately inverted: the ZERO VALUE MEANS SEEN.
	// Every writer that predates the field — a daemon restart, a schema-v1
	// payload, a test constructing a WindowState literal — therefore demotes the
	// row quietly instead of flooding Needs Attention with every already-read
	// stop, which is the failure the inversion exists to prevent. It follows the
	// BusySince precedent below (added inside schema v4 without a bump; an
	// absent key restores zero and self-heals on the next publish).
	//
	// publishEffectiveLocked is the only writer that raises it
	// (stampUnseenLocked); the snapshot focus observation
	// (refreshFocusFromSnapshotLocked) is the only one that clears it out of
	// band.
	Unseen bool

	// PromptKind names WHY the window is blocked, when it is: the harness
	// prompt kind a screen probe classified (screenstate.CodexPromptKind's five
	// values today) for the icon the window currently shows. It is empty
	// whenever the window is not blocked, and stampPromptKindLocked — which
	// every publish path runs — is what guarantees that: the probe supplies the
	// kind, the stamp owns the clear.
	//
	// IT IS DELIBERATELY ABSENT FROM windowStatePayload, and that asymmetry with
	// Unseen just above is the point. Unseen is news that exists nowhere else —
	// lose it on restart and the fact that a turn went unwatched is gone for
	// good — so it is persisted. A prompt kind is not news: the prompt is still
	// on the pane's screen, so the next screen probe re-derives the kind within
	// one sweep. Persisting it would only add a way to be wrong, since a kind
	// restored against a prompt the user answered while the daemon was down is a
	// stale reason attached to a live row, which reads worse than no reason at
	// all. Absent for a sweep, then correct, beats confident and wrong.
	PromptKind string

	// GitDirectory, GitBranch and GitDirty are the advisory Git facts the
	// per-directory probe (internal/gitstate) last read for this window, and
	// the directory it read them from. They describe the checkout a session is
	// sitting in, not the session: nothing in the reducer, the renderer or the
	// notifier consults them, and a wrong value costs a wrong word in a
	// dashboard column and nothing else.
	//
	// GitDirectory is not redundant with the two facts it accompanies. The
	// probe runs off stateMu, so its result arrives describing the directory
	// the window was in when the sweep collected it; keeping that directory
	// here is what lets the write-back notice that the pane moved (or that the
	// window ID was reused) while git was running, and drop the answer instead
	// of stamping it onto the wrong checkout.
	//
	// Like PromptKind they are DELIBERATELY ABSENT from windowStatePayload. A
	// branch is not news: the checkout is still on disk, so the next sweep
	// re-reads it within one probe TTL, and a branch restored from before a
	// daemon restart would be a confident claim about a directory nobody looked
	// at since. Absent for a sweep, then correct, beats confident and wrong.
	GitDirectory string
	GitBranch    string
	GitDirty     bool

	// Edits are the files this window's agent changed recently, keyed by
	// clean absolute path: the collision radar's evidence. Transient and never
	// persisted; the record goes with the window when it closes.
	Edits map[string]EditRecord

	// Render-generation diagnostics. Seq is the window's generation counter;
	// these track how far each stage of the render pipeline has advanced so
	// exports can show where a window is stuck. DirtySince is when the current
	// dirty stretch began (zero when clean); LastRenderLatency measures
	// mark-dirty → fully-rendered for the most recent successful pass.
	QueuedGen         uint64
	AttemptedGen      uint64
	PersistedGen      uint64
	RenderedGen       uint64
	FailedGen         uint64
	DirtySince        time.Time
	LastRenderLatency time.Duration
	RenderGenerations []protocol.RenderGenerationTrace

	// Shadow reducer state (source-scoped facts).
	// Reducer is the authoritative source for this window's visible icon and
	// loop state: handleStateUpdate feeds it, and reduceStateUpdate publishes
	// its reduced effective state through publishEffectiveLocked as the visible
	// icon and looping. Schema-v4 persistence carries it across restarts. The
	// legacy scalar machine above (LastAction, Looping, DesiredIcon, …) is
	// retained for wire/restore compatibility and as divergence evidence
	// (mismatches recorded against the reduced outcome), not as the visible-state
	// writer. Reducer is nil until the first shadow-reduced event (or a v2/v1
	// restore) touches this window.
	Reducer *Reducer
	// Effective is the last shadow-reduced outcome; EffectiveGen increments
	// each time it changes so restarts and exports can order generations.
	Effective    EffectiveState
	EffectiveGen uint64
	// ShadowSeq is the daemon-assigned per-window receipt generation. It
	// advances for every receipt-relevant state transition, including a
	// reset-sensitive stop held for deferred application; reduced events that
	// carry no source_sequence also use it as their per-source sequence.
	ShadowSeq uint64

	// notifiedSourceEvents dedupes reducer-transition notification decisions
	// by upstream source event ID; notifiedSourceOrder is its bounded eviction
	// ring. Unexported and never persisted: a daemon restart re-arms at most
	// one duplicate notification per retried upstream event.
	notifiedSourceEvents map[string]struct{}
	notifiedSourceOrder  []string

	// Watchdog idle accounting (unexported, never persisted). The watchdog
	// measures staleness by accumulating in-process observed elapsed time
	// instead of comparing wall-clock timestamps, so a system sleep or clock
	// jump can never expire a session that produced no in-process idle time.
	// watchdogIdle accumulates while watchdogAnchor (the Activity value the
	// accumulation is anchored to) is unchanged; fresh activity re-anchors and
	// reseeds. watchdogFactIdle tracks the same accumulation per source fact.
	watchdogSeeded   bool
	watchdogAnchor   time.Time
	watchdogIdle     time.Duration
	watchdogFactIdle map[protocol.SourceID]*factIdle

	// promotedBusyBody is the marker body of the Claude pane title the busy-title
	// probe last promoted to ⚡ from (unexported, never persisted). The watchdog
	// expires a title-promoted fact on its own threshold, so without this a window
	// whose title is stale — Claude leaves the last description behind — would be
	// re-promoted from the same unchanged body on the next probe tick and cycle
	// through ⚡ forever. The marker rune is excluded because it is a frozen
	// animation frame: keying on the raw title re-arms on frame rotation alone.
	// Real activity through reduceStateUpdate clears it.
	promotedBusyBody string
	// busyPromotionHeld suppresses busy-title promotion entirely after an
	// operator clears a settled (non-⚡) icon (unexported, never persisted). The
	// clear acknowledges whatever the pane shows, including a stale title, so
	// the unchanged title must not re-promote the emptied icon. Real activity through
	// reduceStateUpdate releases it together with promotedBusyBody.
	busyPromotionHeld bool
	// userActiveSawWork arms the operator's forced ⚡ (user_active) for probe
	// retirement (unexported, never persisted). The mark holds against the idle
	// screen it was pressed on; once a screen probe has seen the pane working
	// since the press, a later stabilized terminal screen is new evidence and
	// may settle 🛑 over it. Each user_active resets it.
	userActiveSawWork bool
}

// CurrentConversation derives this window's current parent conversation from
// the reducer facts. It deliberately does not consult LastHarness or any
// separately persisted identity: both are descriptive metadata and can outlive
// a reused pane.
func (s WindowState) CurrentConversation(now int64) (conversation.Identity, bool) {
	if s.Reducer == nil {
		return conversation.Identity{}, false
	}
	return s.Reducer.CurrentConversation(now)
}

// CurrentInteractiveConversation derives this window's current interactive parent
// conversation, never falling back to a sole pipe-mode child. It shares the
// descriptive-metadata caveats of CurrentConversation.
func (s WindowState) CurrentInteractiveConversation(now int64) (conversation.Identity, bool) {
	if s.Reducer == nil {
		return conversation.Identity{}, false
	}
	return s.Reducer.CurrentInteractiveConversation(now)
}
