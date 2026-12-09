// This file is what the root model does about managed worktrees: loading and
// filtering the list, moving the cursor through it, and driving the lifecycle
// actions a row can trigger, including the confirmations they require.

package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/layout"
	tuiworktrees "github.com/sglavoie/agentmux/tui/worktrees"
)

// Worktrees view: loading the managed-worktree list, sorting and filtering it,
// and moving the cursor through it. The lifecycle actions a row can trigger
// live in model_worktrees_lifecycle.go, and the ambiguity picker a reopen can
// raise lives in model_live_session_picker.go.

type worktreesLoadedMsg struct {
	seq      int
	entries  []actions.WorktreeView
	warnings []string
	err      error
}

// worktreeReviewClosed marks the return from the pager a review was read in.
// It is no registry action: nothing ran but the pager.
const worktreeReviewClosed actions.ID = "worktree.review_closed"

type worktreeActionDoneMsg struct {
	action actions.ID
	result actions.Result
	err    error
}

func worktreeListCmd(m Model, seq int) tea.Cmd {
	return func() tea.Msg {
		result, err := commands.Registry.Execute(context.Background(), commands.TerminalDependencies(m.cfg), actions.WorktreeList, actions.Request{})
		if err != nil {
			return worktreesLoadedMsg{seq: seq, err: err}
		}
		entries, ok := result.Data["worktrees"].([]actions.WorktreeView)
		if !ok {
			return worktreesLoadedMsg{seq: seq, err: fmt.Errorf("worktree list returned an invalid worktrees payload")}
		}
		warnings, _ := result.Data["warnings"].([]string)
		return worktreesLoadedMsg{
			seq:      seq,
			entries:  append([]actions.WorktreeView(nil), entries...),
			warnings: append([]string(nil), warnings...),
		}
	}
}

func (m Model) enterWorktrees() (tea.Model, tea.Cmd) {
	m.mode = ModeWorktrees
	m.worktreeFilterMode = false
	m.worktreeErr = nil
	if len(m.worktreeFiltered) == 0 {
		m.worktreeCursor = 0
		m.worktreeOffset = 0
	}
	return m.startWorktreeRefresh()
}

func (m Model) startWorktreeRefresh() (tea.Model, tea.Cmd) {
	m.captureWorktreeSelection()
	m.worktreeLoading = true
	m.worktreeErr = nil
	m.worktreeRefreshSeq++
	return m, m.runWorktreeListCmd(m.worktreeRefreshSeq)
}

func (m *Model) captureWorktreeSelection() {
	if m.worktreeCursor >= 0 && m.worktreeCursor < len(m.worktreeFiltered) {
		m.worktreeSelectedID = m.worktreeFiltered[m.worktreeCursor].ID
	}
}

func (m Model) handleWorktreesLoaded(msg worktreesLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.worktreeRefreshSeq || m.activeRootMode() != ModeWorktrees {
		return m, nil
	}
	m.worktreeLoading = false
	if msg.err != nil {
		m.worktreeErr = msg.err
		return m, nil
	}
	m.worktreeErr = nil
	m.worktreeWarnings = append([]string(nil), msg.warnings...)
	m.worktreeEntries = tuiworktrees.SortViews(msg.entries)
	m.reapplyWorktreeFilter()
	return m, nil
}

func (m *Model) reapplyWorktreeFilter() {
	filtered := make([]actions.WorktreeView, 0, len(m.worktreeEntries))
	for _, entry := range m.worktreeEntries {
		if tuiworktrees.MatchesFilter(entry, m.worktreeFilter) {
			filtered = append(filtered, entry)
		}
	}
	m.worktreeFiltered = filtered
	m.restoreWorktreeSelection()
}

func (m *Model) restoreWorktreeSelection() {
	previous := m.worktreeCursor
	m.worktreeCursor = clamp(previous, 0, len(m.worktreeFiltered)-1)
	if len(m.worktreeFiltered) == 0 {
		m.worktreeCursor = 0
	}
	if m.worktreeSelectedID != "" {
		for i := range m.worktreeFiltered {
			if m.worktreeFiltered[i].ID == m.worktreeSelectedID {
				m.worktreeCursor = i
				break
			}
		}
	}
	if len(m.worktreeFiltered) == 0 {
		m.worktreeOffset = 0
	}
	scrollWorktreesToCursor(m)
}

func (m Model) handleWorktreesKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.worktreeFilterMode {
		return m.handleWorktreeFilterKey(msg)
	}
	switch msg.String() {
	case keyCtrlC:
		return m, tea.Quit
	case keyEsc, keyQ:
		// esc clears the filter before it leaves; q leaves in one step, as
		// in the launcher.
		if msg.String() == keyEsc && m.worktreeFilter != "" {
			m.worktreeFilter = ""
			m.captureWorktreeSelection()
			m.reapplyWorktreeFilter()
			return m, nil
		}
		m.mode = ModeList
		m.worktreeFilterMode = false
		return m, nil
	case keySlash:
		m.worktreeFilterMode = true
		m.worktreeFilterSaved = m.worktreeFilter
		return m, nil
	case keyQuestion:
		m.openHelp(ModeWorktrees)
		return m, nil
	case keyR:
		return m.startWorktreeRefresh()
	case keyEnter:
		return m.reopenSelectedWorktree()
	case keyJ, keyDown:
		m.worktreeCursor = clamp(m.worktreeCursor+1, 0, len(m.worktreeFiltered)-1)
	case keyK, keyUp:
		m.worktreeCursor = clamp(m.worktreeCursor-1, 0, len(m.worktreeFiltered)-1)
	case keyG, keyHome:
		m.worktreeCursor = 0
	case keyGG, keyEnd:
		m.worktreeCursor = len(m.worktreeFiltered) - 1
		if m.worktreeCursor < 0 {
			m.worktreeCursor = 0
		}
	case keyCtrlD:
		m.worktreeCursor = clamp(m.worktreeCursor+halfPageStep(worktreeVisibleHeight(m)), 0, len(m.worktreeFiltered)-1)
	case keyCtrlU:
		m.worktreeCursor = clamp(m.worktreeCursor-halfPageStep(worktreeVisibleHeight(m)), 0, len(m.worktreeFiltered)-1)
	case keyPgDown, keyCtrlF:
		m.worktreeCursor = clamp(m.worktreeCursor+fullPageStep(worktreeVisibleHeight(m)), 0, len(m.worktreeFiltered)-1)
	case keyPgUp, keyCtrlB:
		m.worktreeCursor = clamp(m.worktreeCursor-fullPageStep(worktreeVisibleHeight(m)), 0, len(m.worktreeFiltered)-1)
	case keyO:
		return m.openSelectedWorktree(actions.WorktreeShell)
	case keyOpenEditor:
		return m.openSelectedWorktree(actions.WorktreeEditor)
	case keyCopyPath:
		if path := selectedWorktreePath(m); path != "" {
			return m, commands.CopyText(path)
		}
		return m, nil
	case keyD:
		return m.beginWorktreeRemove(false)
	case keyDeleteWorktreeBranch:
		return m.beginWorktreeRemove(true)
	case keyForgetWorktree:
		return m.beginWorktreeForget()
	case keyReviewWorktree:
		return m.reviewSelectedWorktree()
	case keyLandWorktree:
		return m.beginWorktreeLand()
	default:
		return m, nil
	}
	m.captureWorktreeSelection()
	scrollWorktreesToCursor(&m)
	return m, nil
}

func (m Model) handleWorktreeFilterKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case keyCtrlC:
		return m, tea.Quit
	case keyEsc:
		// Cancel restores the filter `/` opened on; enter keeps the edit.
		m.worktreeFilterMode = false
		if m.worktreeFilter != m.worktreeFilterSaved {
			m.worktreeFilter = m.worktreeFilterSaved
			m.captureWorktreeSelection()
			m.reapplyWorktreeFilter()
		}
		return m, nil
	case keyEnter:
		m.worktreeFilterMode = false
		return m, nil
	case keyBackspace:
		if runes := []rune(m.worktreeFilter); len(runes) > 0 {
			m.worktreeFilter = string(runes[:len(runes)-1])
			m.captureWorktreeSelection()
			m.reapplyWorktreeFilter()
		}
		return m, nil
	default:
		if text := msg.Key().Text; text != "" {
			m.worktreeFilter += text
			m.captureWorktreeSelection()
			m.reapplyWorktreeFilter()
		}
		return m, nil
	}
}

func (m Model) selectedWorktree() (actions.WorktreeView, bool) {
	if m.worktreeCursor < 0 || m.worktreeCursor >= len(m.worktreeFiltered) {
		return actions.WorktreeView{}, false
	}
	return m.worktreeFiltered[m.worktreeCursor], true
}

func scrollWorktreesToCursor(m *Model) {
	total := len(m.worktreeFiltered)
	height := worktreeVisibleHeight(*m)
	if height <= 0 || total == 0 {
		m.worktreeOffset = 0
		return
	}
	m.worktreeCursor = clamp(m.worktreeCursor, 0, total-1)
	if m.worktreeCursor < m.worktreeOffset {
		m.worktreeOffset = m.worktreeCursor
	}
	for m.worktreeOffset < m.worktreeCursor {
		budget := height
		if m.worktreeOffset > 0 {
			budget--
		}
		if m.worktreeCursor < total-1 {
			budget--
		}
		if budget < 1 {
			budget = 1
		}
		if m.worktreeCursor-m.worktreeOffset+1 <= budget {
			break
		}
		m.worktreeOffset++
	}
	// A list that shrank under the offset (a filter, a refresh) is drawn from
	// its furthest useful offset rather than hiding rows above the window.
	if maxOffset := layout.MaxListOffset(total, height); m.worktreeOffset > maxOffset {
		m.worktreeOffset = maxOffset
	}
	if m.worktreeOffset < 0 {
		m.worktreeOffset = 0
	}
}
