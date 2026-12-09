package daemon

import (
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/activity"
	"github.com/sglavoie/agentmux/internal/daemon/notification"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/gitstate"
	"github.com/sglavoie/agentmux/internal/runtimesession"
)

// SetStaleThresholds configures the per-action sweep thresholds. The global
// map keys are action names ("active", "subagent", "compact"); the
// perAccount map is keyed first by account name (case-insensitive — names
// are lowercased on insert) and then by action name. A zero or missing
// inner entry falls back to the global default for that action. The sweep
// is disabled entirely when every global value is <= 0 AND no per-account
// override supplies a positive duration.
func (h *Handler) SetStaleThresholds(global map[string]time.Duration, perAccount map[string]map[string]time.Duration) {
	h.staleThresholds = activity.NewStaleThresholds(global, perAccount)
}

// SetClaudeContextLimitProbe toggles the periodic Claude context-limit probe.
// Mirrors the [defaults.watchdog].claude_context_limit_probe config knob.
// Safe to call once before the probe ticker fires.
func (h *Handler) SetClaudeContextLimitProbe(enabled bool) {
	h.claudeContextLimitProbeEnabled = enabled
}

// SetGitProbe enables or disables the per-directory Git probe. Mirrors the
// [defaults].git_probe config knob. Disabling installs no cache at all rather
// than an idle one, so a user who turned it off pays nothing — not a
// subprocess, not a goroutine, not a map. ttl and timeout mirror
// git_probe_ttl and git_probe_timeout; zero keeps gitstate's defaults. Safe to
// call once before the watchdog loop starts.
func (h *Handler) SetGitProbe(enabled bool, ttl, timeout time.Duration) {
	if !enabled {
		h.gitState = nil
		return
	}
	h.gitState = gitstate.New(gitstate.Options{TTL: ttl, Timeout: timeout})
}

// setGitStateCache installs a specific probe cache. Tests use it to inject a
// scripted executor and clock; production goes through SetGitProbe.
func (h *Handler) setGitStateCache(cache *gitstate.Cache) {
	h.gitState = cache
}

// SetStopConfirm configures the confirmed-idle gate applied to native stops:
// delay is the quiet period a held stop must observe, timeout is the hard
// deadline past which it commits unconfirmed, and enabled false restores the
// immediate-stop behaviour. Mirrors the [defaults.stop_confirm] config block.
// Safe to call once before the hook path runs.
func (h *Handler) SetStopConfirm(delay, timeout time.Duration, enabled bool) {
	h.stopConfirmDelay = delay
	h.stopConfirmTimeout = timeout
	h.stopConfirmEnabled = enabled
}

// SetCopilotTranscriptHomes installs the Copilot home directories the transcript
// stop probe resolves a managed tab's interactive session transcript against.
// profileHomes is the ordered set of configured Copilot profile homes (the
// caller must ~-expand them; ResolveCopilotTranscript joins verbatim);
// defaultHome is harness.DefaultHomeDir(harness.Copilot). Safe to call once
// before the probe ticker fires.
func (h *Handler) SetCopilotTranscriptHomes(profileHomes []string, defaultHome string) {
	homes := make([]string, 0, len(profileHomes))
	for _, home := range profileHomes {
		if home != "" {
			homes = append(homes, home)
		}
	}
	h.copilotTranscriptHomes = homes
	h.copilotDefaultHome = defaultHome
}

// SetHookSilenceThresholds configures the global and per-account hook-silence
// thresholds consumed by SweepHookSilence. The global value applies whenever a
// per-account override is missing or zero. A global value of 0 disables the
// sweep unless a positive per-account override is supplied. Per-account keys
// are lowercased on insert; lookups also lowercase the account name.
func (h *Handler) SetHookSilenceThresholds(global time.Duration, perAccount map[string]time.Duration) {
	h.hookSilence = activity.NewHookSilenceThresholds(global, perAccount)
}

const (
	// windowTombstoneRetention bounds how long a closed window's durable
	// metadata survives for post-mortem export after its live state is GC'd.
	windowTombstoneRetention = 24 * time.Hour
	// maxWindowTombstones bounds the tombstone count; past it the oldest
	// tombstones (and their durable metadata) are evicted first.
	maxWindowTombstones = 1000
)

// Synthetic daemon-emitted event names. They never cross the IPC wire as
// requests; the watchdog, reconciliation, and closed-window GC append them so
// the per-window event log and the durable export metadata record why the
// daemon changed state on its own.
const (
	eventWatchdogStale     = "WatchdogStale"
	eventSourceExpired     = "SourceExpired"
	eventASLReconciled     = "ASLReconciled"
	eventWindowClosed      = "WindowClosed"
	eventAuthoritativeIdle = "AuthoritativeIdle"
)

// appendWatchdogEventLocked records one synthetic daemon event atomically in
// both diagnostic surfaces: the current per-window event ring (via
// appendEventLocked, which also maintains the durable Stats counters) and the
// durable watchdog section of the export metadata. Callers hold stateMu.
func (h *Handler) appendWatchdogEventLocked(windowID, originWindowID int, at time.Time, event, action, source, reason string) {
	if originWindowID <= 0 {
		originWindowID = windowID
	}
	h.appendEventLocked(windowID, protocol.SessionEvent{
		At:             at.Unix(),
		Event:          event,
		Action:         action,
		Source:         source,
		Reason:         reason,
		OriginWindowID: originWindowID,
	})
	meta := h.windowMetadata[windowID]
	meta.Watchdog.LastEvent = event
	meta.Watchdog.LastReason = reason
	meta.Watchdog.LastAt = at.Unix()
	switch event {
	case eventSourceExpired:
		meta.Watchdog.SourceExpiries++
	case eventWatchdogStale:
		meta.Watchdog.StaleSweeps++
	case eventASLReconciled:
		meta.Watchdog.Reconciles++
	}
	h.windowMetadata[windowID] = meta
}

// sweepHookSilence evaluates account-level hook silence on the same monotonic
// accumulation the stale sweep uses: an account's silence grows only by
// in-process observed elapsed time (seeded from wall-clock age on first
// observation), so a system sleep cannot fire a false "hooks silent"
// notification the moment the daemon wakes.
func (h *Handler) sweepHookSilence(now time.Time, running map[string]bool, credit time.Duration, gapTick bool) {
	if running == nil {
		running = make(map[string]bool)
	}

	type silentEntry struct {
		account string
	}
	var silent []silentEntry

	h.stateMu.Lock()
	// A tmux session's profile is its account for as long as it holds a slot.
	for _, b := range h.runtimeRoutes.bySlot {
		if b.target.backend != string(runtimesession.BackendTmux) {
			continue
		}
		if profile := h.runtimeLabels[b.runtime].profile; profile != "" && !runningAccount(running, profile) {
			running[profile] = true
		}
	}
	for account := range running {
		threshold := h.hookSilence.Resolve(account)
		if threshold <= 0 {
			continue
		}
		accountKey := strings.ToLower(account)
		last, ok := h.lastSeenEventAt[accountKey]
		if !ok {
			// No event has ever been seen for this account during the
			// daemon's lifetime — skip. The first event from this account
			// will seed lastSeenEventAt and arm the detector.
			continue
		}
		entry := h.hookSilenceIdle[accountKey]
		if entry == nil || !entry.Anchor.Equal(last) {
			entry = &activity.AccountIdle{Anchor: last}
			if !gapTick {
				if age := now.Sub(last); age > 0 {
					entry.Idle = age
				}
			}
			h.hookSilenceIdle[accountKey] = entry
		} else {
			entry.Idle += credit
		}
		if entry.Idle < threshold {
			continue
		}
		if h.notifiedHookSilence[accountKey] {
			continue
		}
		h.notifiedHookSilence[accountKey] = true
		silent = append(silent, silentEntry{account: account})
	}
	h.stateMu.Unlock()

	for _, s := range silent {
		if h.notifier != nil {
			h.notifier.MaybeNotifyTarget(notification.NotificationTarget{
				WindowID: activity.HookSilenceWindowID(s.account), Account: s.account,
			}, s.account, "hook_silence", false)
		}
	}
}

// runningAccount reports whether account is already in running under another
// spelling: thresholds and silence are kept per lowercased account, so two
// spellings of one must not be judged, or notified, twice.
func runningAccount(running map[string]bool, account string) bool {
	for known := range running {
		if strings.EqualFold(known, account) {
			return true
		}
	}
	return false
}
