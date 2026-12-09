package tui

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/launch"
)

// restartWithProfileCmd closes and relaunches a session under a different
// profile.
//
// It takes the row explicitly rather than reading m.targetSession, because the
// profile picker is a surface the operator can sit in: the selection behind it
// may have moved by the time a profile is chosen, and the session being
// restarted is the one that was captured when the action was chosen. Everything
// else is unchanged — the project template, the profile parameter, and the
// registry's own launch-before-close ordering.
func (m Model) restartWithProfileCmd(rs session.RunningSession, profile string) tea.Cmd {
	sess := commands.DashboardSessionTemplate(m.cfg, rs)
	return func() (msg tea.Msg) {
		defer func() {
			if r := recover(); r != nil {
				msg = commands.ActionDoneMsg{Err: fmt.Errorf("panic in restartWithProfile: %v", r)}
			}
		}()
		_, err := commands.Registry.Execute(context.Background(), commands.TerminalDependencies(m.cfg), actions.Restart, actions.Request{
			Session: &rs, Project: &sess, Parameters: map[string]string{"profile": profile}, Confirmed: true,
		})
		return commands.ActionDoneMsg{Err: err}
	}
}

func (m *Model) launchBatchCmd(todo []launch.Queued, quitOnSuccess bool) tea.Cmd {
	if len(todo) == 0 {
		return nil
	}

	m.launchBatchID++
	batchID := m.launchBatchID
	total := len(todo)
	m.launchBatchDone = 0
	m.launchBatchErrors = 0
	m.launchBatchQuitOnSuccess = quitOnSuccess

	// The toast-tick cmd (returned by replaceToastByID when the transient
	// status list was empty) is a tea.Tick that blocks for toastTickInterval
	// before it emits. Keeping it OUTSIDE tea.Sequence below is critical:
	// inside the sequence it would gate the first launch on the tick's 250ms timer.
	var toastCmd tea.Cmd
	startText := launch.StartText(total)
	if c := m.replaceToastByID(batchID, Toast{
		Severity: toastInfo,
		Text:     startText,
		Pending:  true,
		Expires:  modelNow(*m).Add(progressToastTTL),
	}); c != nil {
		toastCmd = c
	}

	launchCmds := make([]tea.Cmd, 0, total)
	for _, q := range todo {
		sess := q.Session
		title := q.Title
		launchCmds = append(launchCmds, func() tea.Msg {
			_, err := commands.Registry.Execute(context.Background(), commands.TerminalDependencies(m.cfg), actions.Launch, actions.Request{Project: &sess})
			return launchProgressMsg{batchID: batchID, total: total, title: title, err: err}
		})
	}
	seq := tea.Sequence(launchCmds...)
	if toastCmd != nil {
		return tea.Batch(toastCmd, seq)
	}
	return seq
}

// dashboardLaunchWithProfileCmd launches another session from a dashboard row
// under a chosen profile. Like restartWithProfileCmd it takes the row rather
// than reading the current selection, for the same reason.
func (m *Model) dashboardLaunchWithProfileCmd(rs session.RunningSession, profile string) tea.Cmd {
	sess := commands.DashboardSessionTemplate(m.cfg, rs)
	sess = commands.SessionWithProfile(sess, profile)
	return m.launchBatchCmd([]launch.Queued{{
		Session: sess,
		Title:   configSessionDisplayTitle(sess),
	}}, false)
}

// dispatchPickerLaunch starts a multi-session launch and returns a batch of
// per-session commands. Each command emits a launchProgressMsg the model
// uses to drive the progress toast (1/N, 2/N, …). Returns nil when there is
// nothing to launch so the caller doesn't dispatch a dud cmd. Running picker
// rows are explicit requests for another same-key tab. Checked projects the
// filter hides are skipped, and a warning says how many.
func (m *Model) dispatchPickerLaunch() tea.Cmd {
	todo, hidden := m.pickerInput().LaunchQueue()
	cmd := m.launchBatchCmd(todo, true)
	if cmd == nil || hidden == 0 {
		return cmd
	}
	return tea.Batch(cmd, m.pushToast(Toast{Severity: toastWarning, Text: launch.HiddenSkippedText(hidden)}))
}

// handleLaunchProgress updates the progress toast for a finished
// per-session launch and triggers a session list refresh so the newly
// running session appears.
func (m Model) handleLaunchProgress(msg launchProgressMsg) (tea.Model, tea.Cmd) {
	if msg.batchID != m.launchBatchID {
		// A launch from a batch a newer one has replaced. Its progress is not
		// counted, so the fresh batch's toast is not clobbered, but a failure
		// is still reported: nothing else would ever say it happened.
		refresh := m.requestTopologyRefresh()
		if msg.err == nil {
			return m, refresh
		}
		failure := m.pushToast(Toast{Severity: toastError, Text: launch.FailureText(msg.title, msg.err)})
		return m, tea.Batch(failure, refresh)
	}
	m.launchBatchDone++
	var cmds []tea.Cmd
	if msg.err != nil {
		m.launchBatchErrors++
		if c := m.pushToast(Toast{
			Severity: toastError,
			Text:     launch.FailureText(msg.title, msg.err),
		}); c != nil {
			cmds = append(cmds, c)
		}
	}
	batchDone := m.launchBatchDone >= msg.total
	severity := toastInfo
	if batchDone {
		severity = toastSuccess
	}
	text := launch.ProgressText(m.launchBatchDone, msg.total, msg.title)
	expires := modelNow(m).Add(progressToastTTL)
	if batchDone {
		expires = modelNow(m).Add(defaultToastTTL)
	}
	if c := m.replaceToastByID(msg.batchID, Toast{
		Severity: severity,
		Text:     text,
		Pending:  !batchDone,
		Expires:  expires,
	}); c != nil {
		cmds = append(cmds, c)
	}
	// The dashboard stays open and lists newly launched sessions.
	if c := m.requestTopologyRefresh(); c != nil {
		cmds = append(cmds, c)
	}
	return m, tea.Batch(cmds...)
}

// pickerOpensEveryTarget reports whether `o` can open each target in a view
// of its own in the desktop workspace. In a plain terminal one shell runs here.
func pickerOpensEveryTarget(m Model) bool {
	return commands.Portable.Desktop != nil
}

// pickerOpenCmd opens every target directory in a workspace shell. All targets are attempted even when
// one fails; project-labelled errors are joined into the single completion
// message consumed by the existing open handler.
func pickerOpenCmd(m Model, targets []config.Session) tea.Cmd {
	if len(targets) == 0 {
		return nil
	}
	if !pickerOpensEveryTarget(m) {
		return pickerOpenHereCmd(m, targets)
	}
	return func() tea.Msg {
		errs := make([]error, 0)
		for i := range targets {
			sess := targets[i]
			result, err := commands.Registry.Execute(context.Background(), commands.TerminalDependencies(m.cfg), actions.OpenDirectory, actions.Request{Project: &sess})
			if err == nil {
				if _, here := actions.UtilityHere(result); here {
					// The workspace refused the view, and the shells of several
					// projects cannot all take this one terminal.
					err = errors.New("the workspace did not open it")
				}
			}
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", configSessionDisplayTitle(sess), err))
			}
		}
		return commands.PickerOpenDoneMsg{Err: errors.Join(errs...)}
	}
}

// pickerOpenHereCmd runs in a plain terminal: the first target's directory is opened in a shell in this
// terminal, and the key handler names the rest in a warning.
func pickerOpenHereCmd(m Model, targets []config.Session) tea.Cmd {
	if len(targets) == 0 {
		return nil
	}
	return commands.OpenDirectory(m.cfg, targets[0])
}

func pickerOpenEditorCmd(m Model, sess config.Session) tea.Cmd {
	return commands.OpenInEditor(m.cfg, sess)
}

// savePickerOverridesCmd persists an updated one-time profile choice while
// retaining all project pins.
func (m *Model) savePickerOverridesCmd() tea.Cmd {
	profile := m.pickerProfileOverride[m.configPickerProjectIdx]
	return m.savePickerStateCmd(launch.StateChange{Index: m.configPickerProjectIdx, Profile: &profile}, nil)
}
