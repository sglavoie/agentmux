// This file holds the transcript delete choice and the live-session picker.

package tui

import (
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/internal/transcript"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/history"
	"github.com/sglavoie/agentmux/tui/launch"
	"github.com/sglavoie/agentmux/tui/layout"
)

// transcriptDeleteDoneMsg returns the result of a delete-prompt mutation to
// the Bubble Tea update loop. The potentially blocking advisory-lock wait
// happens inside the tea.Cmd that produces this message, never in Update.
type transcriptDeleteDoneMsg struct {
	target   transcript.SessionMeta
	alsoFile bool
	err      error
}

// enterDeleteChoice stashes the target row and switches to the three-way
// prompt. The caller is responsible for bounds-checking sessionCursor.
func (m Model) enterDeleteChoice(meta transcript.SessionMeta) (tea.Model, tea.Cmd) {
	target := meta
	m.deleteTarget = &target
	m.mode = ModeDeleteChoice
	return m, nil
}

// exitDeleteChoice returns to ModeSessionSearch without touching the index.
// Chip filters and the text query are preserved (same invariant as S7's
// enter/exit pair).
func (m *Model) exitDeleteChoice() {
	m.deleteTarget = nil
	m.mode = ModeSessionSearch
}

// handleDeleteChoiceKey is the keypress dispatcher for ModeDeleteChoice.
// Three branches: `i` hides the entry from the index (file untouched),
// `f` removes the entry and the on-disk transcript, `esc` cancels.
// `q` cancels like `esc`, and only `ctrl+c` quits (mirrors handleConfirmKey).
func (m Model) handleDeleteChoiceKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case keyCtrlC:
		return m, tea.Quit
	case keyEsc, keyQ:
		m.exitDeleteChoice()
		return m, nil
	case "i":
		return m.applyDeleteChoice(false)
	case keyF:
		return m.applyDeleteChoice(true)
	}
	return m, nil
}

// applyDeleteChoice dispatches the deletion as a tea.Cmd so waiting for the
// cache advisory lock cannot block input or rendering. alsoFile
// gates whether the on-disk transcript is removed alongside the entry:
//   - alsoFile=false uses SetHidden (entry preserved with HiddenFromIndex=true)
//     so Refresh does not resurrect the row from disk on the next rescan.
//   - alsoFile=true uses Delete which removes the entry and `os.Remove`s the
//     underlying JSONL file.
func (m Model) applyDeleteChoice(alsoFile bool) (tea.Model, tea.Cmd) {
	if m.deleteTarget == nil || m.transcriptIndex == nil {
		m.exitDeleteChoice()
		return m, nil
	}
	target := *m.deleteTarget
	key := transcript.IndexKey(target.Harness, target.ID)
	idx := m.transcriptIndex

	m.exitDeleteChoice()
	m.viewerSession = nil
	m.viewerMessages = nil
	m.viewerMatchLines = nil

	// Invalidate searches and warm-refresh results dispatched before the
	// mutation. Completion bumps the sequence again so searches performed
	// while the mutation was waiting on the lock cannot restore stale rows.
	m.sessionSearchSeq++
	m.sessionLoading = true
	m.sessionSearchErr = nil

	return m, func() tea.Msg {
		var err error
		if alsoFile {
			err = idx.Delete(key, true)
		} else {
			err = idx.SetHidden(key, true)
		}
		return transcriptDeleteDoneMsg{target: target, alsoFile: alsoFile, err: err}
	}
}

// handleTranscriptDeleteDone publishes the mutation outcome and launches a
// fresh search against the current query. A SourceDeletedError is a partial
// success: the irreversible file deletion happened even though the cache
// metadata could not be updated.
func (m Model) handleTranscriptDeleteDone(msg transcriptDeleteDoneMsg) (tea.Model, tea.Cmd) {
	var toast Toast
	// removed says whether the row leaves the list: a failed delete keeps it,
	// and the cursor stays on it.
	removed := true
	if msg.err == nil {
		if msg.alsoFile {
			toast = Toast{Severity: toastSuccess, Text: fmt.Sprintf("Deleted transcript file for %s", history.DeleteTargetLabel(msg.target))}
		} else {
			toast = Toast{Severity: toastSuccess, Text: fmt.Sprintf("Hid %s from index", history.DeleteTargetLabel(msg.target))}
		}
	} else {
		var partial *transcript.SourceDeletedError
		if errors.As(msg.err, &partial) {
			toast = Toast{
				Severity: toastWarning,
				Text:     fmt.Sprintf("Deleted transcript file for %s, but index update failed: %v", history.DeleteTargetLabel(msg.target), partial.Err),
			}
		} else {
			removed = false
			toast = Toast{Severity: toastError, Text: "Delete failed: " + msg.err.Error()}
		}
	}

	// Clamp the cursor before the async sessionSearchDoneMsg handler runs: it
	// also clamps, but a stale offset between now and that message can scroll
	// past the new tail. Mirror the pattern in case sessionSearchDoneMsg.
	if removed && m.sessionCursor >= len(m.sessionResults)-1 && m.sessionCursor > 0 {
		m.sessionCursor--
	}
	scrollSessionSearchToCursor(&m)

	var cmds []tea.Cmd
	if c := m.pushToast(toast); c != nil {
		cmds = append(cmds, c)
	}

	// Re-dispatch the search so the list refreshes without the deleted row.
	// Bump seq again so work started while the mutation was blocked cannot win.
	m.sessionSearchSeq++
	m.sessionLoading = true
	m.sessionSearchErr = nil
	if m.transcriptIndex != nil {
		cmds = append(cmds, m.runSessionSearchCmd(m.sessionSearchSeq, m.transcriptIndex, m.transcriptReaders, m.currentSessionQuery()))
	} else {
		m.sessionLoading = false
	}
	return m, tea.Batch(cmds...)
}

// openLiveSessionPicker raises the shared ambiguity picker. The caller supplies
// the mode Esc lands on, so a detour can never strand the operator in a view
// they did not open.
func (m *Model) openLiveSessionPicker(purpose LivePickerPurpose, returnMode Mode, title string, candidates []actions.WorktreeLiveSession) {
	m.livePickerCandidates = candidates
	m.livePickerPurpose = purpose
	m.livePickerReturnMode = returnMode
	m.livePickerTitle = title
	m.livePickerCursor = 0
	m.livePickerOffset = 0
	m.actionErr = nil
	m.mode = ModeLiveSessionPicker
}

func (m *Model) openWorktreeSessionPicker(candidates []actions.Candidate) {
	var resolved []actions.WorktreeLiveSession
	if m.worktreeActionTarget != nil {
		byID := make(map[string]actions.WorktreeLiveSession, len(m.worktreeActionTarget.LiveSessions))
		for _, candidate := range m.worktreeActionTarget.LiveSessions {
			byID[candidate.ID] = candidate
		}
		for _, candidate := range candidates {
			if live, ok := byID[candidate.ID]; ok {
				resolved = append(resolved, live)
			} else {
				resolved = append(resolved, actions.WorktreeLiveSession{ID: candidate.ID, Project: candidate.DisplayName, Directory: candidate.CanonicalPath})
			}
		}
	}
	m.openLiveSessionPicker(LivePickerWorktreeReopen, ModeWorktrees, worktreeConfirmationTitle(m.worktreeActionTarget), resolved)
}

func (m *Model) openWorktreeProfilePicker() {
	m.configPickerAccounts = append(m.configPickerAccounts[:0], m.cfg.Accounts...)
	m.configPickerPurpose = launch.ConfigPickerWorktreeReopen
	m.configPickerReturnMode = ModeWorktrees
	m.configPickerProjectIdx = -1
	m.configPickerCurrent = ""
	m.configPickerCursor = 0
	m.targetSession = sessionForWorktreePicker(m.worktreeActionTarget)
	if m.worktreeActionTarget != nil {
		m.configPickerCurrent = m.worktreeActionTarget.Profile
		m.configPickerCursor = launch.AccountIndex(m.cfg.Accounts, m.configPickerCurrent)
	}
	m.actionErr = nil
	m.mode = ModeConfigPicker
}

func sessionForWorktreePicker(target *actions.WorktreeView) session.RunningSession {
	if target == nil {
		return session.RunningSession{}
	}
	return session.RunningSession{Base: target.ProjectLabel, Project: target.ProjectLabel, Profile: target.Profile, Harness: target.Harness, Directory: target.Path}
}

func (m Model) handleLiveSessionPickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case keyCtrlC:
		return m, tea.Quit
	case keyEsc, keyQ:
		chosen := m.livePickerPurpose
		m.mode = m.livePickerReturnMode
		m.livePickerCandidates = nil
		m.livePickerTitle = ""
		if chosen == LivePickerWorktreeReopen {
			m.worktreeActionTarget = nil
		}
		return m, nil
	case keyJ, keyDown:
		m.livePickerCursor = clamp(m.livePickerCursor+1, 0, len(m.livePickerCandidates)-1)
	case keyK, keyUp:
		m.livePickerCursor = clamp(m.livePickerCursor-1, 0, len(m.livePickerCandidates)-1)
	case keyEnter:
		if m.livePickerCursor < 0 || m.livePickerCursor >= len(m.livePickerCandidates) {
			return m, nil
		}
		chosen := m.livePickerCandidates[m.livePickerCursor]
		purpose := m.livePickerPurpose
		m.mode = m.livePickerReturnMode
		m.livePickerCandidates = nil
		m.livePickerTitle = ""
		if purpose == LivePickerASLFocus {
			return m, commands.Focus(chosen.TabID)
		}
		return m.reopenWorktreeWithParameters(map[string]string{"session": chosen.ID})
	}
	scrollLivePickerToCursor(&m)
	return m, nil
}

func scrollLivePickerToCursor(m *Model) {
	total := len(m.livePickerCandidates)
	visible := livePickerVisibleRows(*m)
	if total == 0 || visible <= 0 {
		m.livePickerOffset = 0
		return
	}
	m.livePickerCursor = clamp(m.livePickerCursor, 0, total-1)
	if m.livePickerCursor < m.livePickerOffset {
		m.livePickerOffset = m.livePickerCursor
	}
	if m.livePickerCursor >= m.livePickerOffset+visible {
		m.livePickerOffset = m.livePickerCursor - visible + 1
	}
}

func renderLiveSessionPicker(m Model) string {
	var sb strings.Builder
	sb.WriteString(styleHeader.Render("Choose live session: " + m.livePickerTitle))
	sb.WriteString("\n\n")
	if len(m.livePickerCandidates) == 0 {
		sb.WriteString(styleDim.Render("No live-session candidates remain."))
		sb.WriteByte('\n')
		return sb.String()
	}
	contentWidth := m.width - 10
	if contentWidth < 1 {
		contentWidth = 1
	}
	window := layout.ListWindowFor(len(m.livePickerCandidates), m.livePickerOffset, livePickerVisibleRows(m))
	if window.ShowTop {
		sb.WriteString(styleDim.Render("  ▲ more sessions"))
		sb.WriteByte('\n')
	}
	for index := window.Start; index < window.End; index++ {
		candidate := m.livePickerCandidates[index]
		line := formatLiveSessionCandidate(candidate, contentWidth)
		if index == m.livePickerCursor {
			line = renderSelectedRow(line)
		}
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	if window.ShowBottom {
		sb.WriteString(styleDim.Render("  ▼ more sessions"))
		sb.WriteByte('\n')
	}
	return sb.String()
}

func livePickerVisibleRows(m Model) int {
	rows := rootBodyHeight(m) - 4
	if rows < 1 {
		return 1
	}
	return rows
}

func formatLiveSessionCandidate(candidate actions.WorktreeLiveSession, width int) string {
	project := strings.TrimSpace(candidate.Project)
	if project == "" {
		project = "(unknown project)"
	}
	identity := strings.Trim(strings.Join([]string{candidate.Profile, candidate.Harness}, "/"), "/")
	if identity == "" {
		identity = "unknown profile"
	}
	location := candidate.Backend
	if location == "" {
		// Resolved from the error alone, with no listing to place it.
		location = "-"
	}
	column := func(value string, width int) string {
		return layout.PadRight(layout.Truncate(value, width, "…"), width)
	}
	line := column(project, 18) + "  " + column(identity, 20) + "  " + column(location, 22) + "  candidate " + candidate.ID
	if candidate.HarnessSessionID != "" {
		line += "  native " + candidate.HarnessSessionID
	}
	return layout.StyledTruncate(line, width, "…")
}

func renderLiveSessionPickerBox(m Model) string {
	content := strings.TrimRight(renderLiveSessionPicker(m), "\n")
	boxWidth := layout.PopupWidth(content) + styleOverlayBox.GetHorizontalFrameSize()
	if boxWidth < 64 {
		boxWidth = 64
	}
	if available := m.width - 4; available < boxWidth {
		boxWidth = available
	}
	if boxWidth < 1 {
		boxWidth = 1
	}
	return styleOverlayBox.Width(boxWidth).Render(content)
}
