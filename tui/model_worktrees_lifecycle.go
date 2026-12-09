package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/worktree"
	"github.com/sglavoie/agentmux/tui/commands"
	tuiworktrees "github.com/sglavoie/agentmux/tui/worktrees"
)

// Worktree lifecycle: opening a checkout, reopening a session against it, and
// the confirmed remove/forget mutations plus their outcomes. Every mutation
// routes through a confirmation and reports what durable steps actually ran,
// because a partial cleanup needs operator recovery rather than a silent retry.
// The list and its filter live in model_worktrees.go.

func (m Model) openSelectedWorktree(action actions.ID) (tea.Model, tea.Cmd) {
	if m.worktreeCursor < 0 || m.worktreeCursor >= len(m.worktreeFiltered) {
		return m, nil
	}
	entry := m.worktreeFiltered[m.worktreeCursor]
	if !entry.Exists {
		return m, nil
	}
	m.actionErr = nil
	if commands.Portable.Desktop == nil {
		// A terminal without a desktop workspace runs the shell or editor here.
		done := func(err error) tea.Msg {
			return worktreeActionDoneMsg{action: action, result: actions.Result{Message: "Returned from worktree"}, err: err}
		}
		m.worktreeActionInFlight = true
		if action == actions.WorktreeEditor {
			return m, commands.EditHere(m.cfg, entry.Path, done)
		}
		return m, commands.ShellHere(entry.Path, done)
	}
	return m, m.runWorktreeActionCmd(action, actions.Request{Worktree: &entry.Entry})
}

func worktreeLifecycleActionCmd(m Model, action actions.ID, request actions.Request) tea.Cmd {
	readers := m.transcriptReaders
	if readers == nil {
		readers = buildTranscriptReaders()
	}
	return func() tea.Msg {
		deps := commands.TerminalDependencies(m.cfg)
		deps.Readers = readers
		result, err := commands.Registry.Execute(context.Background(), deps, action, request)
		return worktreeActionDoneMsg{action: action, result: result, err: err}
	}
}

func (m Model) reopenSelectedWorktree() (tea.Model, tea.Cmd) {
	entry, ok := m.selectedWorktree()
	if !ok {
		return m, nil
	}
	m.worktreeActionTarget = &entry
	return m.reopenWorktreeWithParameters(nil)
}

func (m Model) reopenWorktreeWithParameters(parameters map[string]string) (tea.Model, tea.Cmd) {
	if m.worktreeActionTarget == nil || m.worktreeActionInFlight {
		return m, nil
	}
	request := actions.Request{Worktree: &m.worktreeActionTarget.Entry, Parameters: parameters}
	availability := commands.Registry.Availability(actions.Dependencies{Config: m.cfg}, actions.WorktreeReopen, request)
	if !availability.Available {
		m.actionErr = &actions.Error{Code: "unavailable", Action: actions.WorktreeReopen, Message: availability.Reason}
		m.worktreeActionTarget = nil
		return m, nil
	}
	m.mode = ModeWorktrees
	m.actionErr = nil
	m.worktreeActionInFlight = true
	return m, m.runWorktreeActionCmd(actions.WorktreeReopen, request)
}

func (m Model) beginWorktreeRemove(deleteBranch bool) (tea.Model, tea.Cmd) {
	entry, ok := m.selectedWorktree()
	if !ok || m.worktreeActionInFlight {
		return m, nil
	}
	if reason := m.worktreeRemoveRefusal(entry, deleteBranch); reason != "" {
		return m.worktreeDisabledToast(reason)
	}
	m.worktreeActionTarget = &entry
	m.confirmReturnMode = ModeWorktrees
	if deleteBranch {
		m.confirmAction = "worktree delete branch"
		m.confirmConsequence = fmt.Sprintf("Deletes branch %q only after Git proves it is merged into recorded target %q.", entry.Branch, tuiworktrees.SourceLabel(entry))
	} else {
		m.confirmAction = "worktree remove"
		m.confirmConsequence = fmt.Sprintf("Removes the checkout and metadata; branch %q is retained.", entry.Branch)
	}
	m.mode = ModeConfirm
	m.actionErr = nil
	return m, nil
}

// worktreeRemoveRefusal is why d (or D, with deleteBranch) would refuse entry,
// or "" when it would ask for confirmation. The key handler and the footer
// both read it, so the footer never offers a removal the handler refuses.
func (m Model) worktreeRemoveRefusal(entry actions.WorktreeView, deleteBranch bool) string {
	parameters := map[string]string{}
	if deleteBranch {
		parameters["delete_branch"] = "true"
		if entry.Exists {
			switch {
			case entry.ReachableFromSource == nil:
				return "merge status against the recorded source branch is unavailable"
			case !*entry.ReachableFromSource:
				return "branch is not merged into the recorded source branch"
			}
		}
	}
	request := actions.Request{Worktree: &entry.Entry, Parameters: parameters}
	if availability := commands.Registry.Availability(actions.Dependencies{Config: m.cfg}, actions.WorktreeRemove, request); !availability.Available {
		return availability.Reason
	}
	return ""
}

// worktreeForgetRefusal is the same answer for F.
func (m Model) worktreeForgetRefusal(entry actions.WorktreeView) string {
	request := actions.Request{Worktree: &entry.Entry}
	if availability := commands.Registry.Availability(actions.Dependencies{Config: m.cfg}, actions.WorktreeForget, request); !availability.Available {
		return availability.Reason
	}
	return ""
}

func (m Model) beginWorktreeForget() (tea.Model, tea.Cmd) {
	entry, ok := m.selectedWorktree()
	if !ok || m.worktreeActionInFlight {
		return m, nil
	}
	if reason := m.worktreeForgetRefusal(entry); reason != "" {
		return m.worktreeDisabledToast(reason)
	}
	m.worktreeActionTarget = &entry
	m.confirmReturnMode = ModeWorktrees
	m.confirmAction = "worktree forget"
	m.confirmConsequence = "Deletes only Agent Mux sidecar metadata; the checkout and Git branches are unchanged."
	m.mode = ModeConfirm
	m.actionErr = nil
	return m, nil
}

// A snapshot cannot promise that the source branch has not moved on, so L
// may still be refused by the landing itself.
func (m Model) worktreeLandRefusal(entry actions.WorktreeView) string {
	if entry.Behind != nil && *entry.Behind > 0 && (entry.Ahead == nil || *entry.Ahead > 0) {
		return fmt.Sprintf("%s has moved on; rebase the worktree branch onto it first", tuiworktrees.SourceLabel(entry))
	}
	request := actions.Request{Worktree: &entry.Entry}
	if availability := commands.Registry.Availability(actions.Dependencies{Config: m.cfg}, actions.WorktreeLand, request); !availability.Available {
		return availability.Reason
	}
	return ""
}

// reviewSelectedWorktree reads the review in the background and pages it when
// it arrives. It reads and never writes, so it asks for no confirmation and
// is offered for a worktree an agent is working in.
func (m Model) reviewSelectedWorktree() (tea.Model, tea.Cmd) {
	entry, ok := m.selectedWorktree()
	if !ok || m.worktreeActionInFlight {
		return m, nil
	}
	m.actionErr = nil
	m.worktreeActionInFlight = true
	request := actions.Request{Worktree: &entry.Entry, Parameters: map[string]string{"patch": "true", "color": "true"}}
	return m, m.runWorktreeActionCmd(actions.WorktreeDiff, request)
}

func (m Model) handleWorktreeReviewDone(msg worktreeActionDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.actionErr = msg.err
		return m, nil
	}
	m.actionErr = nil
	review, ok := msg.result.Data["review"].(worktree.Review)
	if !ok {
		return m, nil
	}
	return m, m.runPageTextCmd(review.Text(), func(err error) tea.Msg {
		return worktreeActionDoneMsg{action: worktreeReviewClosed, err: err}
	})
}

func (m Model) beginWorktreeLand() (tea.Model, tea.Cmd) {
	entry, ok := m.selectedWorktree()
	if !ok || m.worktreeActionInFlight {
		return m, nil
	}
	if reason := m.worktreeLandRefusal(entry); reason != "" {
		return m.worktreeDisabledToast(reason)
	}
	m.worktreeActionTarget = &entry
	m.confirmReturnMode = ModeWorktrees
	m.confirmAction = "worktree land"
	m.confirmConsequence = fmt.Sprintf("Fast-forwards %q to branch %q, or refuses if it has moved on. The worktree and its branch are kept.", tuiworktrees.SourceLabel(entry), entry.Branch)
	m.mode = ModeConfirm
	m.actionErr = nil
	return m, nil
}

func (m Model) confirmedWorktreeLand() (tea.Model, tea.Cmd) {
	if m.worktreeActionTarget == nil {
		return m, nil
	}
	request := actions.Request{Worktree: &m.worktreeActionTarget.Entry, Confirmed: true}
	m.actionErr = nil
	m.worktreeActionInFlight = true
	return m, m.runWorktreeActionCmd(actions.WorktreeLand, request)
}

func (m Model) worktreeDisabledToast(reason string) (tea.Model, tea.Cmd) {
	m.actionErr = nil
	cmd := m.pushToast(Toast{Severity: toastWarning, Text: "Unavailable: " + reason})
	return m, cmd
}

func (m Model) confirmedWorktreeMutation(deleteBranch bool) (tea.Model, tea.Cmd) {
	if m.worktreeActionTarget == nil {
		return m, nil
	}
	parameters := map[string]string{}
	if deleteBranch {
		parameters["delete_branch"] = "true"
	}
	request := actions.Request{Worktree: &m.worktreeActionTarget.Entry, Parameters: parameters, Confirmed: true}
	m.actionErr = nil
	m.worktreeActionInFlight = true
	return m, m.runWorktreeActionCmd(actions.WorktreeRemove, request)
}

func (m Model) confirmedWorktreeForget() (tea.Model, tea.Cmd) {
	if m.worktreeActionTarget == nil {
		return m, nil
	}
	request := actions.Request{Worktree: &m.worktreeActionTarget.Entry, Confirmed: true}
	m.actionErr = nil
	m.worktreeActionInFlight = true
	return m, m.runWorktreeActionCmd(actions.WorktreeForget, request)
}

func (m Model) handleWorktreeActionDone(msg worktreeActionDoneMsg) (tea.Model, tea.Cmd) {
	m.worktreeActionInFlight = false
	if msg.action == actions.WorktreeReopen {
		return m.handleWorktreeReopenDone(msg)
	}
	if msg.action == actions.WorktreeRemove || msg.action == actions.WorktreeForget || msg.action == actions.WorktreeLand {
		return m.handleWorktreeMutationDone(msg)
	}
	if msg.action == actions.WorktreeDiff {
		return m.handleWorktreeReviewDone(msg)
	}
	if msg.action == worktreeReviewClosed {
		// Back from the pager: nothing changed, so there is nothing to say
		// unless the pager itself could not run.
		m.actionErr = msg.err
		return m, nil
	}
	if msg.err != nil {
		m.actionErr = msg.err
		return m, nil
	}
	m.actionErr = nil
	text := msg.result.Message
	if text == "" {
		text = "Worktree action completed"
	}
	return m, m.pushToast(Toast{Severity: toastSuccess, Text: text, Expires: time.Now().Add(progressToastTTL)})
}

func (m Model) handleWorktreeReopenDone(msg worktreeActionDoneMsg) (tea.Model, tea.Cmd) {
	if msg.err == nil {
		m.actionErr = nil
		m.worktreeActionTarget = nil
		// A reopen changes what the list shows (the live-session count, the
		// state badge), so it refreshes like remove, forget, and land do.
		// A live session on a backend with no view of its own was found, not
		// focused: show it by attaching this terminal.
		if msg.result.Data["continuation"] == actions.DataContinuationAttach {
			if live, ok := msg.result.Data["session"].(actions.WorktreeLiveSession); ok {
				updated, refresh := m.startWorktreeRefresh()
				return updated, tea.Batch(refresh, commands.Focus(live.TabID))
			}
		}
		text := msg.result.Message
		if text == "" {
			text = "Worktree reopened"
		}
		return m.refreshWorktreesWithToast(Toast{Severity: toastSuccess, Text: text})
	}
	if m.activeRootMode() != ModeWorktrees {
		// The operator left the view while the reopen ran. A choice it still
		// needs is theirs to make from the view, not a picker raised over
		// whatever they went on to.
		m.worktreeActionTarget = nil
		return m, m.pushToast(Toast{Severity: toastError, Text: "Worktree reopen: " + msg.err.Error()})
	}
	var actionErr *actions.Error
	if errors.As(msg.err, &actionErr) {
		switch actionErr.Code {
		case "ambiguous_live_sessions":
			m.openWorktreeSessionPicker(actionErr.Candidates)
			return m, nil
		case "profile_required":
			m.openWorktreeProfilePicker()
			return m, nil
		}
	}
	m.mode = ModeWorktrees
	m.actionErr = msg.err
	m.worktreeActionTarget = nil
	return m, nil
}

func (m Model) handleWorktreeMutationDone(msg worktreeActionDoneMsg) (tea.Model, tea.Cmd) {
	m.worktreeActionTarget = nil
	if m.activeRootMode() != ModeWorktrees {
		// The operator left the view while the mutation ran: it is reported
		// where they are, and the view refreshes when they come back to it.
		return m, m.pushToast(worktreeMutationToast(msg))
	}
	m.mode = ModeWorktrees
	if msg.err != nil {
		var partial *actions.PartialResultError
		if errors.As(msg.err, &partial) {
			m.actionErr = nil
			text := "Partial cleanup: " + tuiworktrees.MutationSummary(msg.result) + "; recovery required: " + msg.err.Error()
			return m.refreshWorktreesWithToast(Toast{Severity: toastWarning, Text: text})
		}
		m.actionErr = msg.err
		updated, refresh := m.startWorktreeRefresh()
		return updated, refresh
	}
	m.actionErr = nil
	text := msg.result.Message
	if text == "" {
		text = "Worktree lifecycle action completed"
	}
	return m.refreshWorktreesWithToast(Toast{Severity: toastSuccess, Text: text})
}

// worktreeMutationToast is what a remove, forget, or land came to, for an
// operator no longer in the Worktrees view to read it there.
func worktreeMutationToast(msg worktreeActionDoneMsg) Toast {
	if msg.err == nil {
		text := msg.result.Message
		if text == "" {
			text = "Worktree lifecycle action completed"
		}
		return Toast{Severity: toastSuccess, Text: text}
	}
	var partial *actions.PartialResultError
	if errors.As(msg.err, &partial) {
		return Toast{Severity: toastWarning, Text: "Partial cleanup: " + tuiworktrees.MutationSummary(msg.result) + "; recovery required: " + msg.err.Error()}
	}
	return Toast{Severity: toastError, Text: "Worktree action failed: " + msg.err.Error()}
}

func (m Model) refreshWorktreesWithToast(toast Toast) (tea.Model, tea.Cmd) {
	updated, refresh := m.startWorktreeRefresh()
	m = updated.(Model)
	toastCmd := m.pushToast(toast)
	return m, tea.Batch(refresh, toastCmd)
}
