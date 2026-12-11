// This file is the Bubble Tea entry point of the root model: construction,
// Init, the Update switch every message passes through, the window-resize
// arithmetic that reflows the layout, and the periodic tick that drives
// refresh, pulse decay, and toast expiry.

package tui

import (
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/conversation"
	"github.com/sglavoie/agentmux/internal/transcript"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/theme"
)

// Root model construction and the Bubble Tea entry points. Update is a pure
// dispatch table: every case hands off to the handler owned by the view that
// declared the message, so adding a message type never grows this file's
// logic. The state those handlers read lives in model.go.

// NewModel creates a dashboard model.
func NewModel(cfg *config.Config, client any) Model {
	return newModel(cfg, client, 0, ModeList)
}

// NewModelFromWindow creates a dashboard model that initially selects the
// running session in the session containing sourceWindowID. A zero or
// unmapped ID leaves the dashboard's normal initial selection unchanged.
func NewModelFromWindow(cfg *config.Config, client any, sourceWindowID int) Model {
	return newModel(cfg, client, sourceWindowID, ModeList)
}

// NewHistoryModel creates a model that starts in Past Sessions, across all
// projects, and selects the conversation wanted when the results list it.
func NewHistoryModel(cfg *config.Config, client any, wanted conversation.Identity) Model {
	m := newModel(cfg, client, 0, ModeSessionSearch)
	m.historyOnly = true
	// The zero identity is Past Sessions with nothing to select.
	if wanted.Harness != "" && wanted.SessionID != "" {
		m.sessionWantedKey = transcript.IndexKey(wanted.Harness, wanted.SessionID)
	}
	// The entry every other route takes, for its loading state. Its command
	// is dropped: it is the cache load Init dispatches, and marking that load
	// in flight here keeps a second one from starting beside it.
	entered, _ := m.enterAllSessionSearch()
	return entered.(Model)
}

// NewHistoryModelWithQuery is the native browser's exact-conversation bridge.
func NewHistoryModelWithQuery(cfg *config.Config, client any, wanted conversation.Identity, query string) Model {
	m := NewHistoryModel(cfg, client, wanted)
	m.sessionQuery = query
	m.historyConversation = m.sessionWantedKey
	return m
}

func newModel(cfg *config.Config, client any, sourceWindowID int, initialMode Mode) Model {
	interval := time.Duration(cfg.Defaults.RefreshInterval) * time.Second
	if interval <= 0 {
		interval = 2 * time.Second
	}
	sort := cfg.Defaults.Sort
	if sort == "" {
		sort = "alpha"
	}
	idle := time.Duration(cfg.Defaults.IdleThreshold) * time.Second
	if idle <= 0 {
		idle = 5 * time.Minute
	}
	amxBin, err := os.Executable()
	if err != nil {
		amxBin = "amx"
	}
	// cfg.Defaults.Jump is deliberately not read here. The attention set it
	// carries drove the retired bracket-key navigation; `n`/`N` asks
	// dashboard.NeedsYou instead, which is the same judgement the queue heading
	// and the count are drawn from rather than a second, user-editable list of
	// state names. The configuration is still accepted and still validated —
	// internal/config raises a deprecation for it — but nothing on the dashboard
	// navigates by it.
	return Model{
		client:             client,
		cfg:                cfg,
		interval:           interval,
		sortMode:           sort,
		backgroundCommands: defaultModelBackgroundCommands(),
		daemonCommand:      commands.DaemonRequest,
		now:                time.Now,
		idleThreshold:      idle,
		amxBin:             amxBin,
		deprecations:       cfg.Deprecations,
		modelHistoryState: modelHistoryState{
			messageDetailIdx: -1,
		},
		initialSourceWindowID: sourceWindowID,
		mode:                  initialMode,
		// Arm the first refresh here rather than in Init. Init has a value
		// receiver, so the sequence it drew and the in-flight bit it set would
		// be discarded with its copy of the model, and the first tick would
		// start a second concurrent refresh against the same startup one.
		topologyRefreshNextSeq:   firstTopologyRefreshSeq,
		topologyRefreshActiveSeq: firstTopologyRefreshSeq,
		topologyRefreshInFlight:  true,
	}
}

// firstTopologyRefreshSeq is the sequence the constructor arms. Sequences start
// at one so that zero can mean "unsequenced" on the wire between the refresh
// command and the update loop.
const firstTopologyRefreshSeq = 1

// Init starts the refresh ticker and fetches the first session list. The
// topology refresh it dispatches is the one newModel already armed.
func (m Model) Init() tea.Cmd {
	theme.ConfigureFromEnvironment()
	cmds := []tea.Cmd{
		tea.RequestBackgroundColor,
		m.runTopologyRefreshCmd(m.topologyRefreshActiveSeq, m.initialSourceWindowID),
		commands.Tick(m.interval),
		m.runHealthCmd(true, true),
		startupSessionWarmupCmd(m.sessionSearchSeq),
	}
	return tea.Batch(cmds...)
}

// Update handles incoming messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	updated, cmd := m.dispatch(msg)
	if next, ok := updated.(Model); ok {
		if refresh := next.applyPendingConfig(); refresh != nil {
			cmd = tea.Batch(cmd, refresh)
		}
		updated = next
	}
	// A history view has no session list: whatever would settle on it — a
	// closed palette, a dismissed prompt, a finished action — settles on Past
	// Sessions instead. Leaving Past Sessions itself quits (exitSessionSearch).
	if next, ok := updated.(Model); ok && next.historyOnly && next.mode == ModeList {
		next.mode = ModeSessionSearch
		return next, cmd
	}
	return updated, cmd
}

func (m Model) dispatch(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		theme.ObserveBackground(msg.IsDark())
		return m, nil
	case tea.PasteMsg:
		if handle := m.focusedPrompt(); handle != nil {
			return handle(promptInput{text: msg.Content})
		}
		if m.mode == ModeReviewNote {
			if !m.reviewBusy {
				m.insertReviewNote(msg.Content)
			}
			return m, nil
		}
		return m.handleSendPaste(msg)

	case tea.WindowSizeMsg:
		return m.handleWindowSize(msg)

	case commands.TickMsg:
		return m.handleTick(msg)
	case configReloadMsg:
		return m.handleConfigReload(msg)

	case commands.HealthMsg:
		return m.handleHealth(msg)
	case commands.FlightLogMsg:
		return m.handleFlightLog(msg)

	case previewTickMsg:
		return m.handlePreviewTick(msg)

	case previewContentMsg:
		return m.handlePreviewContent(msg)

	case commands.SessionsMsg:
		return m.handleSessionsMsg(msg)

	case commands.ErrMsg:
		return m.handleRefreshErr(msg)

	case reviewDoneMsg:
		return m.handleReviewDone(msg)
	case commands.ActionDoneMsg:
		return m.handleActionDone(msg)

	case commands.CopyDoneMsg:
		return m.handleCopyDone(msg)

	case launchProgressMsg:
		return m.handleLaunchProgress(msg)

	case pickerDirProblemsMsg:
		return m.handlePickerDirProblems(msg)

	case pickerDirCompletedMsg:
		return m.handlePickerDirCompleted(msg)

	case pickerStateSavedMsg:
		return m.handlePickerStateSaved(msg)

	case recoveryDoneMsg:
		return m.handleRecoveryDone(msg)

	case toastTickMsg:
		m.sweepRecovery()
		return m, m.sweepToasts()

	case commands.PickerOpenDoneMsg:
		return m.handlePickerOpenDone(msg)

	case commands.PeekDoneMsg:
		return m.handlePeekDone(msg)

	case commands.AttachDoneMsg:
		return m.handleAttachDone(msg)

	case commands.SendDoneMsg:
		return m.handleSendDone(msg)

	case commands.SendScreenMsg:
		return m.handleSendScreen(msg)

	case commands.DetailEventsMsg:
		return m.handleDetailEvents(msg)

	case sessionCacheLoadStartedMsg:
		return m.handleSessionCacheLoadStarted(msg)

	case sessionCacheLoadDoneMsg:
		return m.handleSessionCacheLoadDone(msg)

	case sessionWarmRefreshDoneMsg:
		return m.handleSessionWarmRefreshDone(msg)

	case sessionsRefreshDoneMsg:
		return m.handleSessionsRefreshDone(msg)

	case sessionSearchDebounceMsg:
		return m.handleSessionSearchDebounce(msg)

	case sessionSearchDoneMsg:
		return m.handleSessionSearchDone(msg)

	case transcriptDeleteDoneMsg:
		return m.handleTranscriptDeleteDone(msg)

	case plansRefreshDoneMsg:
		return m.handlePlansRefreshDone(msg)

	case planCacheLoadDoneMsg:
		return m.handlePlanCacheLoadDone(msg)

	case planSearchDebounceMsg:
		return m.handlePlanSearchDebounce(msg)

	case planSearchDoneMsg:
		return m.handlePlanSearchDone(msg)

	case planEditorErrMsg:
		return m.handlePlanEditorErr(msg)

	case planRunDoneMsg:
		return m.handlePlanRunDone(msg)

	case planFilesLoadedMsg:
		return m.handlePlanFilesLoaded(msg)

	case viewerMessagesLoadedMsg:
		return m.handleViewerMessagesLoaded(msg)

	case worktreesLoadedMsg:
		return m.handleWorktreesLoaded(msg)

	case worktreeActionDoneMsg:
		return m.handleWorktreeActionDone(msg)

	case aslSnapshotLoadedMsg:
		return m.handleASLSnapshotLoaded(msg)

	case aslQuestionLoadedMsg:
		return m.handleASLQuestionLoaded(msg)

	case aslActionDoneMsg:
		return m.handleASLActionDone(msg)

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case mouseActionMsg:
		return m.handleMouseAction(msg)
	}

	return m, nil
}

// Health-pip refresh cadences. Daemon checks are a cheap socket round-trip
// (5s), hook checks read each profile's settings.json so they run on a
// longer interval (15s).
const (
	daemonHealthInterval = 5 * time.Second
	hookHealthInterval   = 15 * time.Second
)

func (m Model) handleWindowSize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	// What the inspector was doing before the terminal changed size. The resize
	// itself decides nothing about the operator's intent — m.inspectorDisplay is
	// deliberately not touched anywhere in this function — so the only question is
	// whether the new geometry still honours it.
	wasActive := m.inspectorActive()
	m.width = msg.Width
	m.height = msg.Height
	cfg := m.cfg.Defaults.Preview
	var cmds []tea.Cmd
	// Nothing reconciles the focus here, and that is the point. A split that no
	// longer fits gives its keys back to the queue because inspectorFocused asks
	// whether the pane is on screen, not because anything rewrote the bit — so
	// widening restores the pane, the focus, and the scroll scope together. The
	// operator's own Tab, Escape, and mouse are the only things that move it.
	if !wasActive && m.inspectorActive() {
		// The pane just came back. Its polling chain died the first time a tick
		// found it hidden and nothing else revives one, so the resize has to — and
		// startPreviewPoll retires whatever chain the model still names, which is
		// what keeps a fast shrink/grow cycle from ending with two.
		//
		// It goes through reshowPreview rather than retargetPreview because a
		// resize is not a selection. Retargeting unconditionally would resume a
		// paused inspector every time the terminal crossed the split's floor and
		// came back, losing the place the operator was reading for a reason they
		// never asked for.
		if c := m.reshowPreview(); c != nil {
			cmds = append(cmds, c)
		}
	}
	// Only while the launcher is the surface on screen. pickerPreviewEnabled is
	// the launcher's remembered visibility and outlives the visit that set it, so
	// an unguarded check here would let a shrink of the DASHBOARD disable a pane
	// nobody is looking at — and, because the two share one target, retarget the
	// inspector the operator is reading.
	if launcherOwnsPreview(m) && m.pickerPreviewEnabled {
		if !previewFits(m.width, m.height, footerBudgetLines(m), cfg.MinCols, cfg.MinRows, cfg.Direction) {
			if c := m.disablePickerPreviewWithNotice("preview disabled: terminal too small"); c != nil {
				cmds = append(cmds, c)
			}
		}
	}
	// Clamp scroll offsets to the new viewport. Without this, a resize
	// that shrinks the visible window leaves the persisted offset above
	// maxOffset; the renderer clamps for display but the next j/k press
	// operates on the stale value, so the user has to scroll through
	// dead rows before the viewport reacts.
	clampDetailScroll(&m)
	clampHealthScroll(&m)
	clampHelpOffset(&m)
	clampActionsSelection(&m)
	clampCommandPaletteOffset(&m)
	scrollCommandPaletteToCursor(&m)
	clampMessageDetailScroll(&m)
	clampListOffset(&m)
	scrollListToCursor(&m)
	scrollProjectSwitcherToCursor(&m)
	clampPickerOffset(&m)
	scrollPickerToCursor(&m)
	scrollSessionSearchToCursor(&m)
	scrollPlanSearchToCursor(&m)
	clampViewerScroll(&m)
	scrollViewerToCursor(&m)
	clampPlanViewerScroll(&m)
	scrollPlanViewerToCursor(&m)
	scrollChipPickerToCursor(&m)
	scrollWorktreesToCursor(&m)
	scrollLivePickerToCursor(&m)
	scrollASLToCursor(&m)
	if len(cmds) > 0 {
		return m, tea.Batch(cmds...)
	}
	return m, nil
}
