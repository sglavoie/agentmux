// This file is how the root model reacts to work it started: the fetch and
// action results that land back as messages, the commands it issues to run
// conversation and status work off the UI goroutine, and the injectable
// background-command seam the scenario harness substitutes.

package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/transcript"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// The live-topology refresh controller. Every refresh the dashboard performs —
// the startup load, each interval tick, and the follow-up after an action
// changed a session — enters through requestTopologyRefresh, which is what makes
// "at most one refresh in flight" a property of the model rather than a habit
// of its callers.

// requestTopologyRefresh asks for a refresh of the live window tree. If one is
// already running the request collapses into the pending bit and no command is
// returned: a burst of ticks arriving while a slow refresh is out costs exactly
// one catch-up, not one fetch each.
func (m *Model) requestTopologyRefresh() tea.Cmd {
	if m.topologyRefreshInFlight {
		m.topologyRefreshPending = true
		return nil
	}
	return m.startTopologyRefresh()
}

// startTopologyRefresh draws the next sequence and dispatches the fetch. It
// assumes the caller has established that nothing is in flight.
func (m *Model) startTopologyRefresh() tea.Cmd {
	m.topologyRefreshNextSeq++
	m.topologyRefreshActiveSeq = m.topologyRefreshNextSeq
	m.topologyRefreshInFlight = true
	m.topologyRefreshPending = false
	return m.runTopologyRefreshCmd(m.topologyRefreshActiveSeq, m.initialSourceWindowID)
}

// settleTopologyRefresh reports whether a completion with this sequence belongs
// to the refresh currently in flight, marking it finished when it does. A
// completion that arrives when nothing is outstanding was already settled, and
// one carrying a sequence other than the active one was superseded before it
// landed; both are obsolete and neither is allowed to touch the list.
func (m *Model) settleTopologyRefresh(seq int) bool {
	if !m.topologyRefreshInFlight || seq != m.topologyRefreshActiveSeq {
		return false
	}
	m.topologyRefreshInFlight = false
	return true
}

// catchUpTopologyRefresh starts the single refresh that requests coalesced
// while the one just finished was out. It is called only after a success: a
// failed refresh clears the pending bit instead, so a run of ticks that piled
// up during an outage cannot turn into an immediate retry storm against a
// daemon or a terminal that is still down. The next scheduled tick asks again.
func (m *Model) catchUpTopologyRefresh() tea.Cmd {
	if m.topologyRefreshInFlight || !m.topologyRefreshPending {
		return nil
	}
	return m.startTopologyRefresh()
}

// handleSessionsMsg processes a commands.SessionsMsg: rebuilds the session list,
// restores the cursor position, and clamps scroll offsets.
func (m Model) handleSessionsMsg(msg commands.SessionsMsg) (tea.Model, tea.Cmd) {
	// A completion that is not the refresh we are waiting on is an obsolete
	// one: it was superseded before it landed, and applying it would move the
	// list backwards.
	if !m.settleTopologyRefresh(msg.Seq) {
		return m, nil
	}
	// Freshness is stamped with the tree it describes. Age is rendered later as
	// this reading plus everything elapsed since, so a newer tree — even one the
	// daemon already marked stale — resets the displayed age and, with it, any
	// staleness warning the previous one had raised.
	m.topology = msg.Topology
	m.topologyObservedAt = modelNow(m)
	// The source window has now been resolved against a real window tree, so
	// the startup selection is spent. Retaining it until here is what lets a
	// failed first refresh still select the caller's tab on the retry.
	m.initialSourceWindowID = 0
	m.err = nil
	m.portableErr = msg.PortableErr
	// Capture the prior cursor's item identity before the list is rebuilt so we
	// can restore it post-refresh. An empty list, or a cursor that is not on an
	// item, yields the zero identity — there is no prior selection to preserve.
	prior := dashboard.CaptureItemIdentity(m.items, m.cursor)
	m.lastActivity = msg.Activity
	m.watchdog = msg.Watchdog
	m.sessions = msg.Sessions
	m.recordTransitions()
	m.filtered = dashboard.ApplyFilter(m.sessions, m.activeFilter, m.lastActivity, m.idleThreshold)
	m.sortFiltered()
	m.cursor = dashboard.RestoreItemCursor(m.items, prior, m.lastActivity, m.idleThreshold)
	selectionIsNew := msg.SelectionToken == "" || msg.SelectionToken != m.lastSelectionRequestToken
	if msg.SelectionTabID > 0 && selectionIsNew {
		// The requested tab is named by a session, but the cursor addresses a
		// line: resolve the session through the projection rather than
		// assuming the two are indexed alike.
		for i := range m.items.Items {
			running, ok := m.items.SessionAt(i)
			if ok && running.TabID == msg.SelectionTabID {
				m.cursor = i
				break
			}
		}
	}
	if msg.SelectionToken != "" {
		m.lastSelectionRequestToken = msg.SelectionToken
	}
	// The hosting tab is republished by every refresh rather than resolved once,
	// because a window can be moved between tabs while the dashboard is running.
	// A refresh that could not resolve it at all reports zero, which is "unknown"
	// and must not overwrite an answer an earlier refresh did have.
	if msg.HostWindowID > 0 {
		m.actionHost = sessionactions.Host{WindowID: msg.HostWindowID, TabID: msg.HostTabID}
	}
	clampListOffset(&m)
	scrollListToCursor(&m)
	// The preview is retargeted last, once the projection, the restored cursor,
	// and the selection token have all had their say. A refresh can move the
	// cursor onto a different session — or, in the Projects view, off a folded
	// family and onto its summary — and the pane must follow the selection the
	// refresh ended on rather than the one it started from.
	cmds := []tea.Cmd{m.catchUpTopologyRefresh()}
	if cmd := m.refreshPreviewForCursor(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

// handleRefreshErr processes a commands.ErrMsg: a refresh that could reach
// neither the daemon nor the terminal. The session list is deliberately left as it
// was — a dashboard showing a slightly old list beats one that empties itself
// because a subprocess timed out — and the pending bit is dropped so the retry
// waits for the next tick rather than firing immediately.
//
// The error is recorded but the topology and its stamp are not touched, so the
// rows on screen keep aging from their own last successful capture. How loudly
// this failure is rendered is decided at render time by whether there is a
// usable tree to keep showing at all: see topologyStatus.
func (m Model) handleRefreshErr(msg commands.ErrMsg) (tea.Model, tea.Cmd) {
	if !m.settleTopologyRefresh(msg.Seq) {
		return m, nil
	}
	m.topologyRefreshPending = false
	m.err = msg.Err
	return m, nil
}

// handleActionDone processes an commands.ActionDoneMsg: records any action error and
// triggers an immediate session refresh so the list reflects the new state.
//
// A completion carrying a request is one the shared controller dispatched, and
// it is retired from the correlation record before anything else happens. One
// that carries none was started outside the controller — a worktree mutation, a
// direct key that predates the controller — and is handled exactly as it always
// was. Either way the error goes to the header and a refresh follows, because
// the list is stale in both cases.
//
// The correlated Result is what the operator's feedback is built from. It names
// the action, the row as captured at dispatch, and an outcome that keeps "the
// tab was seen to go" apart from "nobody could say" — which is the difference
// between a recovery worth offering and one that would launch a second copy of a
// session still running.
func (m Model) handleActionDone(msg commands.ActionDoneMsg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	completion := sessionactions.Completion{Err: msg.Err, Unconfirmed: msg.Unconfirmed}
	if updated, result, correlated := sessionActionController(m).Complete(m, sessionactions.RequestID(msg.Request), completion); correlated {
		m = updated
		if c := m.applySessionActionResult(result); c != nil {
			cmds = append(cmds, c)
		}
	}
	m.actionErr = msg.Err
	// Trigger a refresh so the list reflects the new state.
	cmds = append(cmds, m.requestTopologyRefresh())
	return m, tea.Batch(cmds...)
}

// applySessionActionResult is what one completed dispatch does to this surface:
// the close's recovery bookkeeping, and the sentence the operator reads.
func (m *Model) applySessionActionResult(result sessionactions.Result) tea.Cmd {
	if result.Action == commands.CloseSession {
		return m.applyCloseOutcome(result)
	}
	return m.reportActionOutcome(result)
}

// handleCopyDone processes a commands.CopyDoneMsg without refreshing live sessions.
// Both outcomes are rendered as toasts so they remain visible inside full
// transcript and plan viewer layouts: a clipboard write is otherwise invisible,
// and a key that seems to do nothing gets pressed again.
func (m Model) handleCopyDone(msg commands.CopyDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err == nil {
		return m, m.pushToast(Toast{Severity: toastSuccess, Text: "Copied: " + copyExcerpt(msg.Text)})
	}
	if c := m.pushToast(Toast{Severity: toastError, Text: "Copy failed: " + msg.Err.Error()}); c != nil {
		return m, c
	}
	return m, nil
}

// handlePickerOpenDone processes a single or aggregate commands.PickerOpenDoneMsg.
// The opened view returns to this surface, which refreshes its session list.
func (m Model) handlePickerOpenDone(msg commands.PickerOpenDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.actionErr = msg.Err
		return m, m.requestTopologyRefresh()
	}
	return m, m.requestTopologyRefresh()
}

// handleAttachDone processes a commands.AttachDoneMsg: the operator came back
// from an attached session, so the dashboard carries on and re-reads a list
// that may have changed while it was not looking. A dashboard that is a popup
// over the terminal it just switched ends instead.
func (m Model) handleAttachDone(msg commands.AttachDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.actionErr = msg.Err
	}
	// The terminal under this popup now shows the session: leaving is what
	// uncovers it, as focusing a session leaves the dashboard behind.
	if msg.Switched {
		return m, tea.Quit
	}
	return m, m.requestTopologyRefresh()
}

// handlePeekDone processes a commands.PeekDoneMsg: records any error from the overlay
// pager launch.
func (m Model) handlePeekDone(msg commands.PeekDoneMsg) (tea.Model, tea.Cmd) {
	if msg.Err != nil {
		m.actionErr = msg.Err
	}
	return m, nil
}

// handleDetailEvents processes a commands.DetailEventsMsg: updates the detail pane
// event list, dropping stale responses from a previous mode or window.
func (m Model) handleDetailEvents(msg commands.DetailEventsMsg) (tea.Model, tea.Cmd) {
	// Stale responses (mode changed or different window than the one
	// currently shown in the pane) are dropped silently so a slow
	// daemon roundtrip cannot overwrite a fresh request's loading
	// state or repopulate the pane after the user closed it.
	if m.mode != ModeDetail || msg.WindowID != m.detailWindowID {
		return m, nil
	}
	m.detailEvents = msg.Events
	m.detailErr = msg.Err
	m.detailLoading = false
	// A refresh that shrinks the event ring (daemon GC, or an empty
	// reply) can leave detailScroll above the new maxOffset. The
	// renderer clamps for display, but the next j/k/pgup/pgdn press
	// would operate on the stale offset and chew through dead rows
	// before the viewport reacts — mirror the WindowSizeMsg clamp.
	clampDetailScroll(&m)
	return m, nil
}

func (m Model) handleSessionCacheLoadStarted(sessionCacheLoadStartedMsg) (tea.Model, tea.Cmd) {
	m.sessionCacheLoadInFlight = true
	m.sessionRefreshErr = nil
	return m, nil
}

// handleSessionCacheLoadDone publishes a usable filesystem snapshot even when
// loading returned a recovery warning, then starts the slower refresh/prune.
func (m Model) handleSessionCacheLoadDone(msg sessionCacheLoadDoneMsg) (tea.Model, tea.Cmd) {
	m.sessionCacheLoadInFlight = false
	m.sessionRefreshErr = msg.loadErr
	if msg.idx == nil {
		m.sessionSearchErr = nil
		m.sessionLoading = false
		return m, nil
	}

	m.transcriptIndex = msg.idx
	m.transcriptReaders = msg.readers

	var cmds []tea.Cmd
	publishCachedResults := msg.seq == m.sessionSearchSeq && sessionQueryIsEmpty(m.currentSessionQuery())
	if publishCachedResults {
		m.sessionSearchErr = msg.searchErr
		if msg.searchErr == nil {
			m.publishSessionResults(msg.results)
		}
		m.sessionLoading = false
	} else if m.activeRootMode() == ModeSessionSearch {
		m.sessionLoading = true
		cmds = append(cmds, m.runSessionSearchCmd(m.sessionSearchSeq, m.transcriptIndex, m.transcriptReaders, m.currentSessionQuery()))
	} else {
		m.sessionLoading = false
	}

	if !m.sessionRefreshInFlight {
		m.sessionRefreshInFlight = true
		warmSeq := msg.seq
		warmQuery := transcript.Query{MainOnly: true}
		if !publishCachedResults {
			if m.activeRootMode() == ModeSessionSearch {
				warmSeq = m.sessionSearchSeq
				warmQuery = m.currentSessionQuery()
			} else {
				warmSeq = -1
			}
		}
		cmds = append(cmds, m.runSessionWarmRefreshCmd(m.transcriptIndex, m.cfg, m.transcriptReaders, warmSeq, warmQuery))
	}
	return m, tea.Batch(cmds...)
}

// handleSessionWarmRefreshDone publishes the background refresh result if no
// newer user search has superseded the query captured at refresh start. When
// the query did change, the refresh still updated the shared index, so issue a
// new search against that index instead of leaving the visible rows stale.
func (m Model) handleSessionWarmRefreshDone(msg sessionWarmRefreshDoneMsg) (tea.Model, tea.Cmd) {
	m.sessionRefreshInFlight = false
	m.sessionRefreshErr = msg.refreshErr
	if msg.seq != m.sessionSearchSeq {
		return m, m.searchCurrentSessionsAfterRefresh()
	}
	m.sessionSearchErr = msg.searchErr
	if msg.searchErr == nil {
		m.publishSessionResults(msg.results)
	}
	m.sessionLoading = false
	return m, nil
}

// handleSessionsRefreshDone processes a sessionsRefreshDoneMsg: records any
// refresh error and follows up with a search dispatch.
func (m Model) handleSessionsRefreshDone(msg sessionsRefreshDoneMsg) (tea.Model, tea.Cmd) {
	m.sessionRefreshInFlight = false
	m.sessionRefreshErr = msg.err
	// Always follow a refresh with a search dispatch — even on error,
	// because Refresh updates whatever profiles succeeded and the old
	// index entries are still usable. Start a new generation so any search
	// that raced with the refresh cannot publish its pre-refresh snapshot
	// after this follow-up completes.
	return m, m.searchCurrentSessionsAfterRefresh()
}

// searchCurrentSessionsAfterRefresh invalidates searches that may have read
// the pre-refresh index and immediately runs the latest text/chip query against
// the refreshed snapshot. It intentionally skips the normal debounce: the
// user has already waited for the filesystem scan to finish.
func (m *Model) searchCurrentSessionsAfterRefresh() tea.Cmd {
	if m.transcriptIndex == nil {
		m.sessionLoading = false
		return nil
	}
	if m.transcriptReaders == nil {
		m.transcriptReaders = buildTranscriptReaders()
	}
	m.sessionSearchSeq++
	seq := m.sessionSearchSeq
	m.sessionLoading = true
	m.sessionSearchErr = nil
	return m.runSessionSearchCmd(seq, m.transcriptIndex, m.transcriptReaders, m.currentSessionQuery())
}

// handleSessionSearchDebounce processes a sessionSearchDebounceMsg: drops
// stale debounce ticks and fires the search for the current seq.
func (m Model) handleSessionSearchDebounce(msg sessionSearchDebounceMsg) (tea.Model, tea.Cmd) {
	// Stale debounce ticks (the user kept typing) are silently dropped.
	if msg.seq != m.sessionSearchSeq {
		return m, nil
	}
	if m.transcriptIndex == nil {
		if m.sessionCacheLoadInFlight {
			return m, nil
		}
		m.sessionCacheLoadInFlight = true
		return m, startupSessionWarmupCmd(m.sessionSearchSeq)
	}
	if m.transcriptReaders == nil {
		m.transcriptReaders = buildTranscriptReaders()
	}
	return m, m.runSessionSearchCmd(msg.seq, m.transcriptIndex, m.transcriptReaders, m.currentSessionQuery())
}

// handleSessionSearchDone processes a sessionSearchDoneMsg: updates the
// session results list and clamps the cursor.
func (m Model) handleSessionSearchDone(msg sessionSearchDoneMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.sessionSearchSeq {
		return m, nil
	}
	m.sessionLoading = false
	m.sessionSearchErr = msg.err
	if msg.err == nil {
		m.publishSessionResults(msg.results)
	}
	return m, nil
}

// publishSessionResults keeps the currently selected transcript selected when
// a same-query refresh changes row ordering, then clamps if it disappeared. A
// conversation the view was opened on is preferred until it has been found.
func (m *Model) publishSessionResults(results []transcript.Result) {
	selectedKey := ""
	if m.sessionCursor >= 0 && m.sessionCursor < len(m.sessionResults) {
		meta := m.sessionResults[m.sessionCursor].Meta
		selectedKey = transcript.IndexKey(meta.Harness, meta.ID)
	}
	m.sessionResults = results
	for _, key := range []string{m.sessionWantedKey, selectedKey} {
		if key == "" {
			continue
		}
		for index, result := range m.sessionResults {
			if transcript.IndexKey(result.Meta.Harness, result.Meta.ID) == key {
				if key == m.sessionWantedKey {
					m.sessionWantedKey = ""
				}
				m.sessionCursor = index
				scrollSessionSearchToCursor(m)
				return
			}
		}
	}
	if m.sessionCursor >= len(m.sessionResults) {
		m.sessionCursor = len(m.sessionResults) - 1
		if m.sessionCursor < 0 {
			m.sessionCursor = 0
		}
	}
	scrollSessionSearchToCursor(m)
}

// handlePlansRefreshDone processes a plansRefreshDoneMsg: records any refresh
// error and follows up with a plan search dispatch.
