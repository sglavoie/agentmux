// This file holds the plan-side message handlers and the conversation and
// background-command seam.

package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/aslbridge"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/plans"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/internal/transcript"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/history"
	tuiplans "github.com/sglavoie/agentmux/tui/plans"
)

func (m Model) handlePlansRefreshDone(msg plansRefreshDoneMsg) (tea.Model, tea.Cmd) {
	m.planRefreshErr = msg.err
	if msg.seq == m.planScanSeq {
		m.planScanSeq = 0
	}
	if msg.seq < m.planSearchSeq {
		// A newer query superseded this refresh's search; the scan itself is
		// over, so its notice is too.
		if m.planScanSeq == 0 {
			return m, m.settlePlanScanToast(msg.err)
		}
		return m, nil
	}
	if m.plansIndex == nil {
		// No search follows a refresh with no index, so the scan ends here.
		m.planLoading = false
		return m, m.settlePlanScanToast(msg.err)
	}
	return m, m.runPlanSearchCmd(msg.seq, m.plansIndex, m.currentPlanQuery())
}

// settlePlanScanToast ends the "Scanning plans…" notice with what the scan
// came to: it clears on success, since the list itself is the answer, and is
// replaced by a retained failure when the refresh could not read the plans.
func (m *Model) settlePlanScanToast(err error) tea.Cmd {
	if err == nil {
		m.clearToastByID(planScanToastID)
		return nil
	}
	return m.replaceToastByID(planScanToastID, Toast{Severity: toastError, Text: "Plan scan failed: " + err.Error()})
}

// handlePlanCacheLoadDone publishes usable warm rows from the recovering
// filesystem cache, then starts the slower source refresh. A stale load still
// installs the index, but its rows never overwrite a newer query.
func (m Model) handlePlanCacheLoadDone(msg planCacheLoadDoneMsg) (tea.Model, tea.Cmd) {
	m.planCacheLoadInFlight = false
	m.planRefreshErr = msg.loadErr
	if msg.idx == nil {
		m.planLoading = false
		m.planSearchErr = msg.searchErr
		return m, nil
	}
	m.plansIndex = msg.idx
	if msg.seq == m.planSearchSeq {
		m.planSearchErr = msg.searchErr
		if msg.searchErr == nil {
			m.publishPlanResults(msg.results)
		}
	}
	if m.activeRootMode() != ModePlanSearch {
		m.planLoading = false
		return m, nil
	}
	return m.startPlanSearchRefresh()
}

// handlePlanSearchDebounce processes a planSearchDebounceMsg: drops stale
// debounce ticks and fires the plan search for the current seq.
func (m Model) handlePlanSearchDebounce(msg planSearchDebounceMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.planSearchSeq {
		return m, nil
	}
	if m.plansIndex == nil {
		return m, nil
	}
	return m, m.runPlanSearchCmd(msg.seq, m.plansIndex, m.currentPlanQuery())
}

// handlePlanSearchDone processes a planSearchDoneMsg: updates the plan
// results list and clamps the cursor.
func (m Model) handlePlanSearchDone(msg planSearchDoneMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.planSearchSeq {
		return m, nil
	}
	m.planLoading = false
	m.planSearchErr = msg.err
	if msg.err == nil {
		m.publishPlanResults(msg.results)
	}
	if m.planScanSeq != 0 {
		// A query's search landed while the source refresh still runs.
		return m, nil
	}
	return m, m.settlePlanScanToast(m.planRefreshErr)
}

// publishPlanResults retains the selected plan across refresh reordering and
// leaves the last-good rows untouched when callers report a search failure.
func (m *Model) publishPlanResults(results []plans.Result) {
	selectedPath := ""
	if m.planCursor >= 0 && m.planCursor < len(m.planResults) {
		selectedPath = m.planResults[m.planCursor].Meta.DirPath
	}
	m.planResults = results
	// Belt-and-suspenders: Search already honours Query.Sort, but the cycle
	// keystroke mutates planSortMode without issuing a new search.
	plans.SortResults(m.planResults, m.planSortMode)
	if selectedPath != "" {
		for index, result := range m.planResults {
			if result.Meta.DirPath == selectedPath {
				m.planCursor = index
				scrollPlanSearchToCursor(m)
				return
			}
		}
	}
	if m.planCursor >= len(m.planResults) {
		m.planCursor = len(m.planResults) - 1
		if m.planCursor < 0 {
			m.planCursor = 0
		}
	}
	scrollPlanSearchToCursor(m)
}

// handlePlanEditorErr processes a planEditorErrMsg: pushes an error toast.
func (m Model) handlePlanEditorErr(msg planEditorErrMsg) (tea.Model, tea.Cmd) {
	if c := m.pushToast(Toast{Severity: toastError, Text: "Open editor failed: " + msg.err.Error()}); c != nil {
		return m, c
	}
	return m, nil
}

// handlePlanFilesLoaded processes a planFilesLoadedMsg: populates the plan
// viewer, dropping stale loads from a previous viewer session.
func (m Model) handlePlanFilesLoaded(msg planFilesLoadedMsg) (tea.Model, tea.Cmd) {
	// Drop stale loads: either the user already left the viewer, or
	// pressed Enter on a different plan before this one finished. An overlay
	// raised over the viewer is a detour, not an exit, so its return mode
	// still owns the result.
	if m.activeRootMode() != ModePlanView || msg.seq != m.planViewerLoadSeq {
		return m, nil
	}
	m.planViewerLoading = false
	m.planViewerLoadErr = msg.err
	m.planViewerLines = msg.lines
	m.planViewerMatchLines = tuiplans.ViewerMatches(m.planViewerLines, m.planQuery)
	m.planViewerMatchIdx = 0
	m.planViewerScroll = 0
	m.planViewerCursor = 0
	if len(m.planViewerMatchLines) > 0 {
		m.planViewerCursor = m.planViewerMatchLines[0]
	}
	scrollPlanViewerToCursor(&m)
	return m, nil
}

// handleViewerMessagesLoaded processes a viewerMessagesLoadedMsg: populates
// the session transcript viewer, dropping stale loads.
func (m Model) handleViewerMessagesLoaded(msg viewerMessagesLoadedMsg) (tea.Model, tea.Cmd) {
	// Drop stale loads: either the user already left the viewer, or
	// pressed Enter on a different row before this one finished. An overlay
	// raised over the viewer is not an exit, so its return mode owns the
	// result — otherwise a load finishing behind help or the handoff picker
	// would leave the viewer stuck on "loading" after the detour.
	if m.activeRootMode() != ModeSessionView || msg.seq != m.viewerLoadSeq {
		return m, nil
	}
	m.viewerLoading = false
	m.viewerLoadErr = msg.err
	m.viewerMessages = msg.messages
	m.viewerMatchLines = history.ComputeMatchesForSource(m.viewerMessages, m.sessionQuery, m.filterMessageSource)
	m.viewerMatchIdx = 0
	m.viewerScroll = 0
	m.viewerCursor = 0
	if len(m.viewerMatchLines) > 0 {
		m.viewerCursor = m.viewerMatchLines[0]
	}
	scrollViewerToCursor(&m)
	return m, nil
}

// This file is the model-bound half of the effect layer. The tea.Cmd builders
// themselves live in tui/commands, which knows nothing about the root model;
// what remains here is the wiring that charges the model's injected seams — the
// daemon transport, the tmux client, the transcript readers, the handoff and
// worktree runners — against those builders.

func (m Model) clearStatusCmd(s session.RunningSession) tea.Cmd {
	return commands.ClearStatusWithDaemon(m.actionDaemon(), s)
}

func (m Model) markActiveCmd(s session.RunningSession) tea.Cmd {
	return commands.MarkActiveWithDaemon(m.actionDaemon(), s)
}

// conversationDependencies collects the injected seams every
// indexed-conversation action needs. A nil handoff or worktree runner tells the
// registry to use its real workflow.
func (m Model) conversationDependencies(readers map[string]transcript.Reader) actions.Dependencies {
	deps := commands.TerminalDependencies(m.cfg)
	deps.Readers = readers
	deps.Daemon = m.actionDaemon()
	deps.Handoff = m.handoffRunner
	deps.Worktree = m.worktreeRunner
	return deps
}

func (m Model) conversationActionCmd(readers map[string]transcript.Reader, meta transcript.SessionMeta, actionID actions.ID) tea.Cmd {
	return commands.ConversationAction(m.conversationDependencies(readers), meta, actionID)
}

func (m Model) conversationWorktreeForkCmd(meta transcript.SessionMeta) tea.Cmd {
	return commands.ConversationWorktreeFork(m.conversationDependencies(m.transcriptReaders), meta)
}

func (m Model) conversationHandoffCmd(meta transcript.SessionMeta, profile string, edit bool) tea.Cmd {
	return commands.ConversationHandoff(m.conversationDependencies(m.transcriptReaders), meta, profile, edit)
}

func (m Model) actionDaemon() func(protocol.Request) (protocol.Response, error) {
	if m.daemonCommand != nil {
		return m.daemonCommand
	}
	return commands.DaemonRequest
}

// modelBackgroundCommands contains the long-running environment-facing
// effects started by the model. Production uses the normal tmux, daemon,
// and hook implementations; the in-process UI harness replaces
// every entry with a deterministic fixture command.
type modelBackgroundCommands struct {
	// topologyRefresh takes the refresh sequence and the startup source window
	// ID; the message it produces carries that sequence back so the controller
	// can tell its own completion from an obsolete one.
	topologyRefresh func(Model, int, int) tea.Cmd
	health          func(Model, bool, bool) tea.Cmd
	detail          func(int) tea.Cmd
	worktrees       func(Model, int) tea.Cmd
	worktreeAction  func(Model, actions.ID, actions.Request) tea.Cmd
	aslSnapshot     func(Model, int) tea.Cmd
	// aslQuestion fetches exactly one question body.
	aslQuestion func(Model, int, string, string) tea.Cmd
	// aslAction submits one explicit mutation. The request carries the operator's
	// answer, so no layer between here and the protocol writer may format it.
	aslAction func(Model, int, bool, string, aslbridge.ActionRequest) tea.Cmd
	// scrollback reads one pane's scrollback for the inspector. Nil is
	// production: the read goes to the backend hosting the pane. The UI harness
	// sets it for a fixture whose sessions no fake tmux client can answer for.
	scrollback func(windowID int) (string, error)
	// pageText suspends the surface for a pager over text it already holds.
	// Nil is production; the UI harness has no terminal to hand a pager.
	pageText func(text string, done func(error) tea.Msg) tea.Cmd
}

func defaultModelBackgroundCommands() modelBackgroundCommands {
	return modelBackgroundCommands{
		topologyRefresh: func(m Model, seq, sourceWindowID int) tea.Cmd {
			return commands.Refresh(m.cfg, m.sortMode, seq, sourceWindowID)
		},
		health: func(m Model, checkDaemon, checkHooks bool) tea.Cmd {
			return commands.Health(m.cfg, m.amxBin, checkDaemon, checkHooks)
		},
		detail: sessionDetailCmd,
		worktrees: func(m Model, seq int) tea.Cmd {
			return worktreeListCmd(m, seq)
		},
		worktreeAction: func(m Model, id actions.ID, request actions.Request) tea.Cmd {
			return worktreeLifecycleActionCmd(m, id, request)
		},
		aslSnapshot: func(_ Model, seq int) tea.Cmd {
			return aslSnapshotCmd(seq)
		},
		aslQuestion: func(_ Model, seq int, planDir, questionID string) tea.Cmd {
			return aslQuestionCmd(seq, planDir, questionID)
		},
		aslAction: func(_ Model, seq int, control bool, rowID string, req aslbridge.ActionRequest) tea.Cmd {
			return aslActionCmd(seq, control, rowID, req)
		},
	}
}

func (m Model) runWorktreeListCmd(seq int) tea.Cmd {
	if m.backgroundCommands.worktrees != nil {
		return m.backgroundCommands.worktrees(m, seq)
	}
	return defaultModelBackgroundCommands().worktrees(m, seq)
}

func (m Model) runWorktreeActionCmd(id actions.ID, request actions.Request) tea.Cmd {
	if m.backgroundCommands.worktreeAction != nil {
		return m.backgroundCommands.worktreeAction(m, id, request)
	}
	return defaultModelBackgroundCommands().worktreeAction(m, id, request)
}

func (m Model) runPageTextCmd(text string, done func(error) tea.Msg) tea.Cmd {
	if m.backgroundCommands.pageText != nil {
		return m.backgroundCommands.pageText(text, done)
	}
	return commands.PageText(text, done)
}

func (m Model) runTopologyRefreshCmd(seq, sourceWindowID int) tea.Cmd {
	if m.backgroundCommands.topologyRefresh != nil {
		return m.backgroundCommands.topologyRefresh(m, seq, sourceWindowID)
	}
	return defaultModelBackgroundCommands().topologyRefresh(m, seq, sourceWindowID)
}

func (m Model) runHealthCmd(checkDaemon, checkHooks bool) tea.Cmd {
	if m.backgroundCommands.health != nil {
		return m.backgroundCommands.health(m, checkDaemon, checkHooks)
	}
	return defaultModelBackgroundCommands().health(m, checkDaemon, checkHooks)
}

func (m Model) runSessionDetailCmd(windowID int) tea.Cmd {
	if m.backgroundCommands.detail != nil {
		return m.backgroundCommands.detail(windowID)
	}
	return defaultModelBackgroundCommands().detail(windowID)
}
