// This file is how the root model reads keys in the Past Sessions browser:
// the query prompt, list navigation, and the conversation actions launched
// from a selected result.

package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/internal/transcript"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/launch"
)

// handleSessionSearchKey dispatches by sub-mode: free-text input (after
// `/`) versus navigation. Mirrors handlePickerKey's split.
func (m Model) handleSessionSearchKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// The operator has taken the list over; results arriving later must not
	// move the cursor back to the conversation the view was opened on.
	m.sessionWantedKey = ""
	if m.sessionSearchMode {
		return m.handleSessionSearchTextKey(msg)
	}
	return m.handleSessionSearchNavKey(msg)
}

func (m Model) handleSessionSearchTextKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case keyCtrlC:
		return m, tea.Quit
	case keyEnter:
		m.sessionSearchMode = false
		return m, nil
	case keyEsc:
		// Cancel restores the query `/` opened on, as the dashboard's filter
		// prompt does; enter is what keeps the edit.
		m.sessionSearchMode = false
		if m.sessionQuery != m.sessionQuerySaved {
			m.sessionQuery = m.sessionQuerySaved
			return m, m.dispatchSessionSearch()
		}
		return m, nil
	case keyBackspace:
		if r := []rune(m.sessionQuery); len(r) > 0 {
			m.sessionQuery = string(r[:len(r)-1])
			return m, m.dispatchSessionSearch()
		}
		return m, nil
	default:
		if t := msg.Key().Text; t != "" {
			m.sessionQuery += t
			return m, m.dispatchSessionSearch()
		}
		return m, nil
	}
}

func (m Model) handleSessionSearchNavKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case keyCtrlC:
		return m, tea.Quit
	case keyQ, keyEsc:
		// Two-stage esc: first clears the text query if one is set, then
		// exits the mode, so a stray esc never surprises the user with an
		// unintended mode switch. q leaves in one step, as it does in the
		// launcher.
		if msg.String() == keyEsc && m.sessionQuery != "" {
			m.sessionQuery = ""
			return m, m.dispatchSessionSearch()
		}
		if m.historyOnly {
			return m, tea.Quit
		}
		m.exitSessionSearch()
		return m, nil
	case keySlash:
		m.beginSessionQueryEdit()
		return m, nil
	case keyQuestion:
		m.openHelp(ModeSessionSearch)
		return m, nil
	case keyJ, keyDown:
		m.sessionCursor = clamp(m.sessionCursor+1, 0, len(m.sessionResults)-1)
		scrollSessionSearchToCursor(&m)
		return m, nil
	case keyK, keyUp:
		m.sessionCursor = clamp(m.sessionCursor-1, 0, len(m.sessionResults)-1)
		scrollSessionSearchToCursor(&m)
		return m, nil
	case keyG, keyHome:
		m.sessionCursor = 0
		scrollSessionSearchToCursor(&m)
		return m, nil
	case keyGG, keyEnd:
		m.sessionCursor = len(m.sessionResults) - 1
		if m.sessionCursor < 0 {
			m.sessionCursor = 0
		}
		scrollSessionSearchToCursor(&m)
		return m, nil
	case keyCopyPath:
		path := selectedSessionSearchPath(m)
		if path == "" {
			return m, nil
		}
		return m, commands.CopyText(path)
	case keyCopySessionID:
		if m.sessionCursor < 0 || m.sessionCursor >= len(m.sessionResults) {
			return m, nil
		}
		id := m.sessionResults[m.sessionCursor].Meta.ID
		if id == "" {
			return m, nil
		}
		return m, commands.CopyText(id)
	case keyCtrlD:
		step := halfPageStep(sessionSearchVisibleHeight(m))
		m.sessionCursor = clamp(m.sessionCursor+step, 0, len(m.sessionResults)-1)
		scrollSessionSearchToCursor(&m)
		return m, nil
	case keyCtrlU:
		step := halfPageStep(sessionSearchVisibleHeight(m))
		m.sessionCursor = clamp(m.sessionCursor-step, 0, len(m.sessionResults)-1)
		scrollSessionSearchToCursor(&m)
		return m, nil
	case keyPgDown, keyCtrlF:
		step := fullPageStep(sessionSearchVisibleHeight(m))
		m.sessionCursor = clamp(m.sessionCursor+step, 0, len(m.sessionResults)-1)
		scrollSessionSearchToCursor(&m)
		return m, nil
	case keyPgUp, keyCtrlB:
		step := fullPageStep(sessionSearchVisibleHeight(m))
		m.sessionCursor = clamp(m.sessionCursor-step, 0, len(m.sessionResults)-1)
		scrollSessionSearchToCursor(&m)
		return m, nil
	case "h":
		return m.enterChipPicker(chipPickerHarness)
	case "p":
		return m.enterChipPicker(chipPickerProfile)
	case "r":
		return m.enterChipPicker(chipPickerProject)
	case "m":
		return m.enterChipPicker(chipPickerMessageSource)
	case keyEnter:
		if m.sessionCursor < 0 || m.sessionCursor >= len(m.sessionResults) {
			return m, nil
		}
		return m.enterSessionView(m.contextualSessionMeta(m.sessionResults[m.sessionCursor].Meta))
	case keyC:
		if m.sessionCursor < 0 || m.sessionCursor >= len(m.sessionResults) {
			return m, nil
		}
		meta := m.contextualSessionMeta(m.sessionResults[m.sessionCursor].Meta)
		return m, m.conversationActionCmd(m.transcriptReaders, meta, actions.Continue)
	case keyF:
		if m.sessionCursor < 0 || m.sessionCursor >= len(m.sessionResults) {
			return m, nil
		}
		meta := m.contextualSessionMeta(m.sessionResults[m.sessionCursor].Meta)
		return m, m.conversationActionCmd(m.transcriptReaders, meta, actions.Fork)
	case keyWorktreeFork:
		if m.sessionCursor < 0 || m.sessionCursor >= len(m.sessionResults) {
			return m, nil
		}
		m.startWorktreeForkConfirm(m.contextualSessionMeta(m.sessionResults[m.sessionCursor].Meta), ModeSessionSearch)
		return m, nil
	case "H", "E":
		if m.sessionCursor < 0 || m.sessionCursor >= len(m.sessionResults) {
			return m, nil
		}
		m.startHandoffPicker(m.contextualSessionMeta(m.sessionResults[m.sessionCursor].Meta), ModeSessionSearch, msg.String() == "E")
		return m, nil
	case keyD:
		if m.sessionCursor < 0 || m.sessionCursor >= len(m.sessionResults) {
			return m, nil
		}
		return m.enterDeleteChoice(m.contextualSessionMeta(m.sessionResults[m.sessionCursor].Meta))
	}
	return m, nil
}

// startWorktreeForkConfirm stages an isolated Git worktree fork of meta and
// raises the confirmation prompt. returnMode is where both accept and cancel
// land, so the search list and the transcript viewer share one implementation.
func (m *Model) startWorktreeForkConfirm(meta transcript.SessionMeta, returnMode Mode) {
	m.isolatedForkConversation = &meta
	m.targetSession = session.RunningSession{Base: meta.Project, Project: meta.Project, Directory: meta.CWD, Profile: meta.DisplayProfile(), Account: meta.DisplayProfile(), Harness: meta.Harness}
	m.confirmAction = "fork worktree"
	m.confirmConsequence = worktreeForkConsequence
	m.confirmReturnMode = returnMode
	m.mode = ModeConfirm
}

// startHandoffPicker stages a cross-harness handoff of meta and opens the
// profile picker. edit carries the `E` variant's request to review the pack
// before launching; returnMode is where accept and cancel both land.
func (m *Model) startHandoffPicker(meta transcript.SessionMeta, returnMode Mode, edit bool) {
	m.handoffConversation = &meta
	m.targetSession = session.RunningSession{
		Base: meta.Project, Project: meta.Project, Directory: meta.CWD,
		Profile: meta.DisplayProfile(), Account: meta.DisplayProfile(), Harness: meta.Harness,
	}
	m.configPickerAccounts = m.cfg.Accounts
	if len(m.configPickerAccounts) == 0 {
		m.configPickerAccounts = m.cfg.Profiles
	}
	m.configPickerCurrent = meta.DisplayProfile()
	m.configPickerCursor = launch.AccountIndex(m.configPickerAccounts, m.configPickerCurrent)
	m.configPickerPurpose = launch.ConfigPickerHandoff
	m.configPickerReturnMode = returnMode
	m.configPickerProjectIdx = -1
	m.handoffEdit = edit
	m.mode = ModeConfigPicker
}

// contextualSessionMeta returns a copy whose primary project reflects the
// active single project chip when that alias belongs to the transcript. The
// cached search result remains the stable primary metadata; only rendering
// and actions launched from the filtered view receive the contextual title.
func (m Model) contextualSessionMeta(meta transcript.SessionMeta) transcript.SessionMeta {
	if len(m.filterProject) != 1 || m.filterProject[0] == "" || !meta.MatchesAnyProject(m.filterProject) {
		return meta
	}
	meta.Project = m.filterProject[0]
	return meta
}
