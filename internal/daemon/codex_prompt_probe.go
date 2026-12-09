package daemon

import (
	"log/slog"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/activity"
	"github.com/sglavoie/agentmux/internal/daemon/probes"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/daemon/state"
	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/palette"
)

const (
	screenPromptProbeEvent  = "ScreenPromptProbe"
	screenClearProbeEvent   = "ScreenClearProbe"
	screenStopProbeEvent    = "ScreenStopProbe"
	screenPromptProbeSource = "codex_screen"
)

// codexScreenIdleSpec binds Codex into the shared screen idle probe body
// (screen_idle_probe.go). Codex has no pane-title evidence, so sampleBump is
// nil; the sample counts live in screen_idle_policy.go.
//
// Collapsing onto the shared body is what wires Codex up to Generation for the
// first time. It stays inert while the Codex rows of the policy table are 1 —
// a single sample is never compared against a predecessor — and goes live
// unchanged when session 8 raises them.
var codexScreenIdleSpec = screenIdleSpec{
	harness:       harness.Codex,
	sourceKey:     screenPromptProbeSource,
	event:         screenStopProbeEvent,
	eventIDPrefix: "codex-screen-stop",
	sampleBump:    nil,
	fields:        codexScreenIdleFields,
}

// codexScreenIdleFields reads the notification context straight off the title
// and user vars. Unlike Claude, it needs no per-window merge here: the caller's
// codexProbeTargetContext has already folded the target window's remembered
// session title, profile, and mute flag into the values passed in. Pipe mode is
// always false — Codex has no pipe-mode child to describe.
func codexScreenIdleFields(
	_ *state.WindowState,
	_ probes.Binding,
	titleParts palette.TitleParts,
	userVars probeWindowVars,
) screenIdleFields {
	return screenIdleFields{
		sessionTitle: titleParts.Base,
		account:      userVars.EffectiveProfile(),
		pipeMode:     false,
		muted:        titleParts.Muted || userVars.Mute != "",
	}
}

func (h *Handler) probeCodexBinding(
	now time.Time,
	binding probes.Binding,
	titleParts palette.TitleParts,
	userVars probeWindowVars,
	screens *activity.ScreenTextCache,
) {
	titleParts, userVars, ok := h.codexProbeTargetContext(binding, titleParts, userVars)
	if !ok {
		return
	}
	if titleParts.State == "stop" {
		h.probeCodexClearWindow(now, binding, titleParts, userVars, screens)
		return
	}
	if binding.TerminalProducer {
		// A terminal binding exists only to authorize the producer's routed
		// cleared-screen check. It never reopens prompt or idle classification.
		return
	}
	if !codexPromptProbeCanOverwrite(titleParts.State) {
		return
	}
	h.probeCodexWindow(now, binding, titleParts, userVars, screens)
	// Prompt classification wins first. If it found no prompt and left the
	// receipt current, the idle classifier may settle a genuinely finished bolt.
	// Both read this tick's single capture, so the prompt scan and the terminal
	// scan can never disagree about which frame they saw.
	if titleParts.State == "bolt" {
		h.probeScreenIdle(now, codexScreenIdleSpec, binding, titleParts, userVars, "", screens)
	}
}

// codexProbeTargetContext derives presentation and eligibility from the managed
// target, not from whichever pane currently renders the shared tab title. This
// preserves an inactive borrowed target's title/profile/owner metadata while
// the binding continues to read the producer pane.
func (h *Handler) codexProbeTargetContext(
	binding probes.Binding,
	titleParts palette.TitleParts,
	userVars probeWindowVars,
) (palette.TitleParts, probeWindowVars, bool) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	if !h.screenProbeBindingCurrentLocked(binding) {
		return titleParts, userVars, false
	}
	st, ok := h.windowStateLocked(binding.TargetSlot())
	if !ok || st == nil {
		return titleParts, userVars, false
	}
	titleParts.State = st.Effective.Icon
	titleParts.Muted = titleParts.Muted || st.Muted
	if st.LastSessionTitle != "" {
		titleParts.Base = st.LastSessionTitle
	}
	if st.LastAccount != "" {
		userVars.Profile = st.LastAccount
	}
	if targetHarness := harness.NormalizeKnown(st.LastHarness); targetHarness != "" {
		userVars.Harness = targetHarness
	}
	return titleParts, userVars, true
}

func codexPromptProbeCanOverwrite(iconState string) bool {
	switch iconState {
	case "", "bolt", "key", "question":
		return true
	default:
		return false
	}
}

func (h *Handler) probeCodexWindow(
	now time.Time,
	binding probes.Binding,
	titleParts palette.TitleParts,
	userVars probeWindowVars,
	screens *activity.ScreenTextCache,
) {
	targetWindowID := binding.TargetSlot()
	// The receipt was captured before the ListWindows call that produced the
	// cached eligibility evidence. Reject it before beginning the screen read if
	// any reducer event landed since; the apply path rechecks after the read.
	h.stateMu.Lock()
	fresh := h.screenProbeBindingEligibilityCurrentLocked(binding, func(icon string) bool {
		return codexPromptProbeCanOverwrite(icon)
	})
	h.stateMu.Unlock()
	if !fresh {
		slog.Debug("codex prompt probe: discarded stale snapshot", "source_window_id", binding.SourceWindowID,
			"target_window_id", targetWindowID)
		return
	}

	screen, err := probeScreenText(screens, binding)
	if err != nil {
		slog.Debug("codex prompt probe: get-text failed", "source_window_id", binding.SourceWindowID,
			"target_window_id", targetWindowID, "err", err)
		return
	}
	classification, ok := activity.ClassifyCodexPromptScreen(screen)
	if !ok {
		// No prompt on screen: withdraw any earlier probe observation so an
		// answered prompt cannot strand a key/question fact over the session's
		// real activity.
		h.retractCodexPromptObservation(now, binding)
		return
	}
	h.applyCodexPromptObservation(now, binding, titleParts, userVars, classification)
}

// applyCodexPromptObservation folds one classified screen prompt into the
// window atomically under stateMu. The receipt recheck runs before ANY
// mutation — guard, reducer, audit, renderer, or notification — so a stale
// observation is discarded completely and a concurrent reducer event always
// outranks the stale screen evidence. Holding stateMu across the guard calls
// is safe: stateMu → guard.mu is an established ordering
// (markWindowStateDirtyLocked snapshots the guard under stateMu) and keeps the
// guard mutation atomic with the recheck.
//
// The audit row and the notification both derive from the ACTUAL reduced
// transition, never the requested prompt icon: a prompt masked by a
// higher-precedence fact records the icon that actually won and does not
// notify.
func (h *Handler) applyCodexPromptObservation(
	now time.Time,
	binding probes.Binding,
	titleParts palette.TitleParts,
	userVars probeWindowVars,
	classification activity.CodexPromptClassification,
) {
	windowID := binding.TargetSlot()
	h.stateMu.Lock()
	if !h.screenProbeBindingEligibilityCurrentLocked(binding, func(icon string) bool {
		return codexPromptProbeCanOverwrite(icon)
	}) {
		h.stateMu.Unlock()
		slog.Debug("codex prompt probe: discarded stale observation", "window_id", windowID)
		return
	}
	if classification.Action == "elicitation" {
		h.guard.Clear(windowID)
	}
	allowed, effectiveAction := h.guard.TryUpdate(windowID, classification.Action, true)
	if !allowed {
		h.appendCodexPromptProbeEventLocked(now, windowID, titleParts.Base, titleParts.State, userVars,
			classification, protocol.IconStatePreserve, true, binding.StoppedCodexRecovery, binding.SourceSlot())
		h.stateMu.Unlock()
		return
	}

	iconState := protocol.IconState(effectiveAction)
	if iconState == "" {
		iconState = classification.IconState
	}
	before, effective := h.recordCodexPromptProbeStateLocked(now, windowID, titleParts.Base, titleParts.State,
		userVars, classification, binding.StoppedCodexRecovery, binding.SourceSlot())
	h.stateMu.Unlock()

	if effective.Icon == iconState && before.Icon != effective.Icon {
		// Notify only when the reduced visible state actually transitioned to the
		// prompt's icon, so a still-visible prompt does not re-dispatch every
		// probe tick and a prompt masked by a higher-precedence fact never
		// reports itself; the notifier's per-(window, action) cooldown and
		// permission debounce dedupe against any hook-path notification for the
		// same prompt. pipeMode is deliberately false: the probe only scans
		// interactive Codex windows.
		h.maybeNotify(windowID, titleParts.Base, userVars.EffectiveProfile(), classification.Action, false)
	}
}

// retractCodexPromptObservation withdraws the screen probe's own fact once
// the prompt it observed is gone, then republishes the reduced state. The
// no-prompt read happened off-lock, so it is discarded like any other stale
// observation when the window's reducer receipt moved past capturedSeq: the
// reducer event that landed during the read owns the window's state, and a
// prompt it may have re-created must not be withdrawn on stale evidence.
func (h *Handler) retractCodexPromptObservation(now time.Time, binding probes.Binding) {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	if !h.screenProbeBindingCurrentLocked(binding) {
		return
	}
	windowID := binding.TargetSlot()
	st, ok := h.windowStateLocked(windowID)
	if !ok || st.Reducer == nil {
		return
	}
	source := protocol.SourceID{Kind: protocol.SourceProbe, Key: screenPromptProbeSource}
	if !st.Reducer.CanRetract(source) {
		return
	}
	nextSeq := st.ShadowSeq + 1
	if !st.Reducer.Retract(source, nextSeq, now.Unix()) {
		return
	}
	// The screen probe installed the elicitation guard together with its fact.
	// If Codex never emits PostToolUse, withdrawing only the reducer fact would
	// leave ordinary activity suppressed behind a question that is no longer
	// visible. The receipt check above proves no newer hook state landed during
	// the read, so it is safe to withdraw the matching guard as well.
	h.guard.Clear(windowID)
	st.ShadowSeq = nextSeq
	effective := st.Reducer.Reduce(now.Unix())
	st.LastAction = processLifecycleActionForIcon(effective.Icon)
	meta := h.windowMetadata[windowID]
	meta.Durable.LastAction = st.LastAction
	h.windowMetadata[windowID] = meta
	h.publishEffectiveLocked(windowID, st, effective)
	h.syncRendererMetadataLocked(windowID)
	h.markWindowDirtyLocked(windowID)
}
