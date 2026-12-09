// This file is the root's own overlays — the ones that belong to no single
// domain leaf. It holds the config picker, the per-row actions overlay, the
// session detail pane, the help sheet, the transcript delete choice, and the
// live-session picker: entering each, handling its keys, and leaving it.

package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/daemon/ipc"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/launch"
)

// activeRootMode resolves the root view that currently owns the model's async
// state. Help, confirmations, and the profile/handoff picker replace m.mode for
// the duration of the detour but return to the view they were raised from, so a
// load completing behind one of them still belongs to that view.
func (m Model) activeRootMode() Mode {
	switch m.mode {
	case ModeHelp:
		return m.helpReturnMode
	case ModeConfirm:
		return m.confirmReturnMode
	case ModeConfigPicker:
		return m.configPickerReturnMode
	case ModeLiveSessionPicker:
		return m.livePickerReturnMode
	case ModeFeedback:
		return m.feedbackReturnMode
	case ModeHealth:
		return m.healthReturnMode
	case ModeASLResponse:
		return ModeASLRuns
	case ModeReviewNote, ModeSend:
		return ModeList
	case ModePlanRun:
		return ModePlanSearch
	default:
		return m.mode
	}
}

func (m Model) handleConfigPickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case keyEsc, keyQ:
		// A session action waiting on this picker owns the cancellation: it has
		// a captured origin to return to, which the picker's own return mode
		// cannot express. Every other purpose keeps the path it had.
		if m.sessionActionAwaitingProfile() {
			next, cmd, cancelled := m.cancelSessionAction()
			if cancelled {
				return next, cmd
			}
		}
		if m.activeConfigPickerPurpose() == launch.ConfigPickerHandoff {
			m.handoffConversation = nil
			m.handoffEdit = false
		}
		m.mode = m.configPickerReturnMode
		if m.activeConfigPickerPurpose() == launch.ConfigPickerWorktreeReopen {
			m.worktreeActionTarget = nil
		}
	case keyCtrlC:
		return m, tea.Quit
	case keyJ, keyDown:
		m.configPickerCursor = clamp(m.configPickerCursor+1, 0, len(m.configPickerAccounts)-1)
		// The centered overlay changes this row from ANSI-free selection text
		// back to its semantic colors. Force a complete repaint so terminal
		// diffing cannot retain a cell from the prior reverse-video span.
		return m, tea.ClearScreen
	case keyK, keyUp:
		m.configPickerCursor = clamp(m.configPickerCursor-1, 0, len(m.configPickerAccounts)-1)
		return m, tea.ClearScreen
	case keyEnter:
		if m.configPickerCursor >= 0 && m.configPickerCursor < len(m.configPickerAccounts) {
			acc := m.configPickerAccounts[m.configPickerCursor]
			purpose := m.activeConfigPickerPurpose()
			// Same division as Esc above: a pending session action answers its
			// own profile question, because what follows the answer — a
			// confirmation, a refusal, a dispatch correlated with a request — is
			// the controller's to decide and not this handler's.
			if m.sessionActionAwaitingProfile() {
				return m.chooseSessionActionProfile(acc.Name)
			}
			m.mode = m.configPickerReturnMode
			if purpose == launch.ConfigPickerHandoff {
				if m.handoffConversation == nil {
					return m, nil
				}
				meta := *m.handoffConversation
				edit := m.handoffEdit
				m.handoffConversation = nil
				m.handoffEdit = false
				return m, m.conversationHandoffCmd(meta, acc.Name, edit)
			}
			if purpose == launch.ConfigPickerWorktreeReopen {
				return m.reopenWorktreeWithParameters(map[string]string{"profile": acc.Name})
			}
			if purpose == launch.ConfigPickerLauncherOverride && m.configPickerProjectIdx >= 0 && m.configPickerProjectIdx < len(m.pickerSessions) {
				defaultProfile := m.pickerSessions[m.configPickerProjectIdx].EffectiveProfile()
				if strings.EqualFold(acc.Name, defaultProfile) {
					delete(m.pickerProfileOverride, m.configPickerProjectIdx)
				} else {
					if m.pickerProfileOverride == nil {
						m.pickerProfileOverride = make(map[int]string)
					}
					m.pickerProfileOverride[m.configPickerProjectIdx] = acc.Name
				}
				save := m.savePickerOverridesCmd()
				return m, tea.Batch(save, m.refreshPreviewForPickerCursor())
			}
			// The restart-profile and dashboard-launch purposes are answered
			// above, by the controller that opened the picker for them. Reaching
			// here with one of them means the overlay is open with nothing
			// pending — the unspecified-purpose fallback resolves to
			// ConfigPickerRestartProfile — and there is no captured row to
			// restart, so the picker simply closes. A second dispatch path for a
			// profile replacement is exactly the duplication the shared
			// controller exists to remove.
			return m, nil
		}
	}
	return m, nil
}

// handleActionsKey dispatches the per-row session menu.
//
// The menu owns the keyboard while it is open: every key is answered here, and
// nothing falls through to the dashboard underneath. That is why the navigation
// keys are spelled out rather than delegated — j and k move the SELECTION here
// while they move the dashboard cursor one layer down, and a menu that let
// either through would move a list the operator cannot see.
//
// Three groups of keys, in the order they are taken:
//
//   - Dismissal and navigation. The paging and end-navigation aliases the
//     scrolling overlay answered (PgDn/Ctrl+F, PgUp/Ctrl+B, Ctrl+D/U, g/G) are
//     all preserved, but they now move the cursor rather than the window: the
//     window follows the cursor, so scrolling past the selection is a state the
//     menu no longer has.
//   - Enter, which runs whatever is SELECTED. It is taken before the mnemonics
//     because one action declares it as its own — focus-session, which is also
//     the initial selection, so enter on an untouched menu still focuses the
//     session and enter after moving runs the entry under the cursor. Letting it
//     reach the scan below would make it focus the session from any selection,
//     which is the collision the menu has to resolve rather than inherit.
//   - The immediate mnemonics, unchanged: a letter still runs its action from
//     wherever the cursor is.
//
// An unavailable entry is selectable but not runnable: both enter and its own
// mnemonic leave the model alone, and the detail block under the list is where
// the operator reads why.
func (m Model) handleActionsKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	s := msg.String()
	in := actionsInput(m)
	page := in.PageSize()

	move := func(delta int) (tea.Model, tea.Cmd) {
		m.actionsCursor = in.MoveCursor(delta)
		clampActionsSelection(&m)
		return m, nil
	}

	switch s {
	case keyEsc, keyQ:
		m.exitActionsMode()
		m.actionsOffset = 0
		m.actionsCursor = 0
		return m, nil
	case keyCtrlC:
		return m, tea.Quit
	case keyJ, keyDown:
		return move(1)
	case keyK, keyUp:
		return move(-1)
	case keyPgDown, keyCtrlF:
		return move(page)
	case keyPgUp, keyCtrlB:
		return move(-page)
	case keyCtrlD:
		return move(max(page/2, 1))
	case keyCtrlU:
		return move(-max(page/2, 1))
	case keyG, keyHome:
		return move(-len(in.Actions))
	case keyGG, keyEnd:
		return move(len(in.Actions))
	case commands.MenuExecuteKey:
		selected, ok := in.SelectedAction()
		if !ok {
			return m, nil
		}
		return runMenuAction(m, selected)
	}

	for _, a := range in.Actions {
		if s != a.KeyMatch {
			continue
		}
		return runMenuAction(m, a)
	}
	return m, nil
}

// runMenuAction runs one menu entry against the model, refusing an unavailable
// one. Both the selection key and the immediate mnemonics go through it so the
// two cannot disagree about what pressing a disabled entry does.
func runMenuAction(m Model, action commands.Action[Model]) (tea.Model, tea.Cmd) {
	if !action.Available(m) {
		return m, nil
	}
	next, cmd := action.Run(m)
	next.actionsOffset = 0
	return next, cmd
}

// enterDetailMode switches to ModeDetail for the given window, marks the
// pane as loading, and returns a command that fetches the event ring from
// the daemon. Callers must guard against an empty session list.
func (m Model) enterDetailMode(windowID int, startInTimeline bool) (tea.Model, tea.Cmd) {
	m.mode = ModeDetail
	m.detailWindowID = windowID
	m.detailEvents = nil
	m.detailScroll = 0
	m.detailMetadata = false
	m.detailLoading = true
	m.detailErr = nil
	m.detailViewTimeline = startInTimeline
	return m, sessionDetailCmd(windowID)
}

// exitDetailMode returns to ModeList and clears every detail-pane field so
// the next entry starts from a clean state. No-op when the model is not in
// ModeDetail.
func (m *Model) exitDetailMode() {
	m.mode = ModeList
	m.detailWindowID = 0
	m.detailEvents = nil
	m.detailScroll = 0
	m.detailMetadata = false
	m.detailLoading = false
	m.detailErr = nil
	m.detailViewTimeline = false
	m.detailTimelineScroll = 0
	m.detailTimelineFold = nil
	m.detailShowSuppressed = false
	m.detailShowTimestamps = false
}

func (m Model) handleDetailKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	total, visible := detailScrollBounds(m, detailVisibleHeight(m))
	maxOffset := total - visible
	if maxOffset < 0 {
		maxOffset = 0
	}

	switch msg.String() {
	case keyEsc, keyQ, keyD:
		m.exitDetailMode()
		return m, nil
	case keyCtrlC:
		return m, tea.Quit
	case keyQuestion:
		// Help opens at the Session detail section and esc comes back here, with
		// the detail state the overlay was showing untouched.
		m.openHelp(ModeDetail)
		return m, nil
	case "m":
		m.detailMetadata = !m.detailMetadata
		m.detailViewTimeline = false
		m.detailScroll = 0
		return m, nil
	case keyToggleTimeline:
		m.detailMetadata = false
		m.detailViewTimeline = !m.detailViewTimeline
		m.detailTimelineScroll = 0
		return m, nil
	case keyToggleTimestamps:
		if m.detailViewTimeline {
			m.detailShowTimestamps = !m.detailShowTimestamps
		}
		return m, nil

	case keyPhasePrev:
		if !m.detailViewTimeline {
			return m, nil
		}
		m.detailTimelineScroll = historyDetailInput(m).TimelinePrevPhaseScroll()
		return m, nil

	case keyPhaseNext:
		if !m.detailViewTimeline {
			return m, nil
		}
		m.detailTimelineScroll = historyDetailInput(m).TimelineNextPhaseScroll()
		return m, nil

	case keyEnter:
		if !m.detailViewTimeline {
			return m, nil
		}
		fold, ok := historyDetailInput(m).TimelineToggleFold()
		if !ok {
			return m, nil
		}
		m.detailTimelineFold = fold
		m.detailTimelineScroll = historyDetailInput(m).ClampTimelineScroll()
		return m, nil

	case "s":
		if !m.detailViewTimeline {
			return m, nil
		}
		m.detailShowSuppressed = !m.detailShowSuppressed
		m.detailTimelineScroll = historyDetailInput(m).ClampTimelineScroll()
		return m, nil

	case "z":
		if !m.detailViewTimeline {
			return m, nil
		}
		m.detailTimelineFold = historyDetailInput(m).TimelineFoldAll(false)
		m.detailTimelineScroll = historyDetailInput(m).ClampTimelineScroll()
		return m, nil

	case "Z":
		if !m.detailViewTimeline {
			return m, nil
		}
		m.detailTimelineFold = historyDetailInput(m).TimelineFoldAll(true)
		return m, nil
	}

	if m.detailViewTimeline {
		tlIn := historyDetailInput(m)
		tlMax := tlIn.TimelineMaxScroll()
		tlVisible := tlIn.TimelineVisibleHeight()
		switch msg.String() {
		case keyJ, keyDown:
			if m.detailTimelineScroll < tlMax {
				m.detailTimelineScroll++
			}
		case keyK, keyUp:
			if m.detailTimelineScroll > 0 {
				m.detailTimelineScroll--
			}
		case keyPgDown, keyCtrlF:
			m.detailTimelineScroll += tlVisible
			if m.detailTimelineScroll > tlMax {
				m.detailTimelineScroll = tlMax
			}
		case keyPgUp, keyCtrlB:
			m.detailTimelineScroll -= tlVisible
			if m.detailTimelineScroll < 0 {
				m.detailTimelineScroll = 0
			}
		case keyG, keyHome:
			m.detailTimelineScroll = 0
		case keyGG, keyEnd:
			m.detailTimelineScroll = tlMax
		}
		return m, nil
	}

	switch msg.String() {
	case keyJ, keyDown:
		if m.detailScroll < maxOffset {
			m.detailScroll++
		}
	case keyK, keyUp:
		if m.detailScroll > 0 {
			m.detailScroll--
		}
	case keyPgDown, keyCtrlF:
		m.detailScroll += visible
		if m.detailScroll > maxOffset {
			m.detailScroll = maxOffset
		}
	case keyPgUp, keyCtrlB:
		m.detailScroll -= visible
		if m.detailScroll < 0 {
			m.detailScroll = 0
		}
	case keyG, keyHome:
		m.detailScroll = 0
	case keyGG, keyEnd:
		m.detailScroll = maxOffset
	}
	return m, nil
}

// sessionDetailCmd queries the daemon for a window's hook event ring
// buffer. Errors from a missing or unreachable daemon are captured on the
// returned msg so the detail pane can surface them rather than blocking
// indefinitely.
func sessionDetailCmd(windowID int) tea.Cmd {
	return func() tea.Msg {
		req, err := commands.SessionDetailRequest(windowID)
		if err != nil {
			return commands.DetailEventsMsg{WindowID: windowID, Err: err}
		}
		resp, err := ipc.NewClient().Send(req)
		if err != nil {
			return commands.DetailEventsMsg{WindowID: windowID, Err: err}
		}
		return commands.DetailEventsMsg{WindowID: windowID, Events: resp.Events}
	}
}

func (m Model) handleHelpKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	total, visible := helpScrollBounds(m, helpVisibleHeight(m))
	switch msg.String() {
	case keyEsc, keyQuestion, keyQ:
		m.mode = m.helpReturnMode
		m.helpOffset = 0
	case keyCtrlC:
		return m, tea.Quit
	case keyJ, keyDown:
		if m.helpOffset+visible < total {
			m.helpOffset++
		}
	case keyK, keyUp:
		if m.helpOffset > 0 {
			m.helpOffset--
		}
	case keyPgDown, keyCtrlF:
		m.helpOffset = clamp(m.helpOffset+visible, 0, max(total-visible, 0))
	case keyPgUp, keyCtrlB:
		m.helpOffset = clamp(m.helpOffset-visible, 0, max(total-visible, 0))
	case keyCtrlD:
		m.helpOffset = clamp(m.helpOffset+halfPageStep(visible), 0, max(total-visible, 0))
	case keyCtrlU:
		m.helpOffset = clamp(m.helpOffset-halfPageStep(visible), 0, max(total-visible, 0))
	case keyG, keyHome:
		m.helpOffset = 0
	case keyGG, keyEnd:
		m.helpOffset = total - visible
		if m.helpOffset < 0 {
			m.helpOffset = 0
		}
	}
	return m, nil
}
