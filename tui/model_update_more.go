package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/tui/commands"
)

// handleTick processes a commands.TickMsg: sweeps stale transition pulses,
// schedules the next session refresh and tick, and conditionally checks health.
func (m Model) handleTick(msg commands.TickMsg) (tea.Model, tea.Cmd) {
	_ = msg
	m.sweepRecentTransitions()
	cmds := []tea.Cmd{
		m.requestTopologyRefresh(),
		m.refreshConfig(),
		commands.Tick(m.interval),
	}
	now := time.Now()
	// A check that outlasts the tick must not be joined by another: the hooks
	// scan reads the diagnostic journal, and scans started every tick on top of
	// one another only slow each other down. The two checks run as separate
	// commands so the daemon ping never waits on that scan.
	if !m.daemonHealthInFlight && now.Sub(m.daemonHealthCheckedAt) >= daemonHealthInterval {
		m.daemonHealthInFlight = true
		cmds = append(cmds, m.runHealthCmd(true, false))
	}
	if !m.hookHealthInFlight && now.Sub(m.hookHealthCheckedAt) >= hookHealthInterval {
		m.hookHealthInFlight = true
		cmds = append(cmds, m.runHealthCmd(false, true))
	}
	if m.mode == ModeDetail && m.detailWindowID != 0 {
		cmds = append(cmds, m.runSessionDetailCmd(m.detailWindowID))
	}
	// The Runs view polls on the shared tick rather than owning a refresh key,
	// so a snapshot arriving under the cursor cannot change modes or selection.
	if m.activeRootMode() == ModeASLRuns {
		m.captureASLSelection()
		m.aslLoading = true
		m.aslRefreshSeq++
		cmds = append(cmds, m.runASLSnapshotCmd(m.aslRefreshSeq))
	}
	return m, tea.Batch(cmds...)
}

// handleHealth processes a commands.HealthMsg: updates the daemon-alive flag and/or
// hook health summary, gated by which checks were actually run.
func (m Model) handleHealth(msg commands.HealthMsg) (tea.Model, tea.Cmd) {
	now := time.Now()
	if msg.DaemonChecked {
		m.daemonAlive = msg.DaemonAlive
		m.daemonHealthCheckedAt = now
		m.daemonHealthInFlight = false
	}
	if msg.HookChecked {
		m.hookHealth = msg.HookSummary
		m.hookHealthErr = msg.HookErr
		m.hookHealthCheckedAt = now
		m.hookHealthInFlight = false
	}
	// A check that resolved can shorten the body under an open details overlay —
	// a hooks error carries three detail lines and the clean reading carries
	// none — so the offset is pulled back the same way a resize pulls it back.
	// This handler still only RECORDS what the tick-driven command observed; it
	// starts nothing, and the overlay being open changes neither of those things.
	clampHealthScroll(&m)
	return m, nil
}

// handlePreviewTick processes a previewTickMsg: schedules the chain's next beat
// and asks the read controller for a refresh of the current target.
//
// The tick re-reads the current target under the current generation. It must not
// open a new one: a read slower than the refresh interval would then be
// superseded by the next tick before it ever landed. Whether that read actually
// starts is the controller's call — while one is out the tick coalesces into the
// pending catch-up instead of stacking a second read on top of it.
func (m Model) handlePreviewTick(msg previewTickMsg) (tea.Model, tea.Cmd) {
	// A tick from a retired chain is not merely late. Acting on one would
	// schedule a second successor, and from then on two chains would beat
	// against the same pane forever, at twice the configured rate and with no
	// path back to one. Zero belongs to no chain at all.
	if msg.pollSeq == 0 || msg.pollSeq != m.previewPollSeq {
		return m, nil
	}
	if !m.activePreviewEnabled() {
		// The pane is hidden, so let the chain die here rather than poll a
		// surface nobody is looking at. Whichever path shows it again opens a
		// fresh chain through startPreviewPoll.
		return m, nil
	}
	next := previewTickCmd(previewRefreshInterval(m.cfg), msg.pollSeq)
	return m, tea.Batch(m.requestPreviewRead(), next)
}

// handlePreviewContent processes a previewContentMsg: updates the cached preview
// text or error when the message describes what the pane is pointed at, and
// settles the controller's bookkeeping when it is the read that was outstanding.
//
// Those are two independent questions and the order they are asked in is the
// point. A reply for an abandoned target is worthless as content and is still
// the settlement the controller is waiting on, so the slot is released first and
// unconditionally; only then is the content judged. Gating the settlement on the
// content test — the shape this handler used to have — would strand the slot on
// every read the operator outran and stop the pane reading at all.
func (m Model) handlePreviewContent(msg previewContentMsg) (tea.Model, tea.Cmd) {
	settled := m.settlePreviewRead(msg.requestSeq)
	if m.previewAcceptsContent(msg) {
		// Either outcome is a read that has landed for this target, which is
		// what previewLoaded records: it separates "nothing has come back yet"
		// from "this session has printed nothing", and a failure has answered
		// the question too.
		m.previewLoaded = true
		if msg.err != nil {
			m.previewError = msg.err.Error()
		} else {
			m.previewError = ""
			m.previewText = msg.text
		}
	}
	if !settled {
		return m, nil
	}
	return m, m.catchUpPreviewRead()
}
