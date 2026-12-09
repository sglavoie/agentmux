package tui

import (
	"context"
	"fmt"
	"math"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/conversation"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// undoCloseToastID is the addressable id shared by every close-recovery toast.
// Successive recoverable closes collapse into a single "closed N sessions"
// message via replaceToastByID.
const undoCloseToastID = -1

// The fixed channels below belong to one long-running operation each, so its
// in-flight notice is replaced by its own outcome rather than lingering beside
// it. They sit at the bottom of the int range, clear of the recovery channel,
// the negative per-dispatch channels actionFeedbackToastID hands out (which
// count down from -2), and the positive launch-batch ids.
const (
	previewNoticeToastID = math.MinInt + iota
	planScanToastID
)

// undoWindow is how long a close remains undoable. It is the shared vocabulary's
// window rather than a second declaration of it: the deadline the recovery stack
// enforces and the lifetime of the toast advertising it have to be the same
// number or the affordance outlives what it offers.
const undoWindow = sessionactions.RecoveryWindow

// actionFeedbackToastID gives one dispatch its own addressable toast channel, so
// the in-flight message can be replaced by the outcome instead of stacking
// beneath it, and so two actions in flight at once do not overwrite each other.
//
// The ids are negative and offset by one past the recovery channel, which keeps
// them clear of both undoCloseToastID and the positive launch-batch ids. A
// dispatch with no request identity is not addressable and gets id zero, which
// pushToast treats as an ordinary transient.
func actionFeedbackToastID(request sessionactions.RequestID) int {
	if !request.Valid() {
		return 0
	}
	return -int(request) - 1
}

// The wording itself lives in tui/sessionactions, beside the definitions the
// palette and the overlay already read. The overview reports the same four
// operations on its single feedback row, and a table held here would have been
// copied there and then edited in one place.

// beginActionFeedback reports that a dispatched action is in flight. The toast
// lives on the dispatch's own channel, so a late outcome replaces even an
// overdue notice without clearing unrelated failures.
func (m *Model) beginActionFeedback(request sessionactions.RequestID, action commands.ID, label, profile string) tea.Cmd {
	wording, ok := sessionactions.FeedbackFor(action, label, profile)
	if !ok {
		return nil
	}
	ttl := defaultToastTTL
	if request.Valid() {
		ttl = progressToastTTL
	}
	return m.replaceToastByID(actionFeedbackToastID(request), Toast{
		Severity: toastInfo,
		Text:     wording.Pending,
		Pending:  request.Valid(),
		Expires:  modelNow(*m).Add(ttl),
	})
}

// withActionFeedback is what the three lifecycle runners that need no
// bookkeeping of their own return: the effect, plus the in-flight report on the
// dispatch's own channel. Close is the exception and is spelled out in
// closeWithToast, because it also reserves the recovery.
func (m *Model) withActionFeedback(d sessionactions.Dispatch, cmd tea.Cmd) tea.Cmd {
	feedback := m.beginActionFeedback(d.Request, d.Action, sessionLabel(d.Target), d.Profile)
	m.setFeedbackTarget(d.Request, d.Target)
	if feedback == nil {
		return cmd
	}
	return tea.Batch(cmd, feedback)
}

// reportActionOutcome replaces a dispatch's in-flight toast with what became of
// it. A result for an action with no wording clears the channel and says
// nothing, which is what an action that never announced itself should do.
func (m *Model) reportActionOutcome(result sessionactions.Result) tea.Cmd {
	id := actionFeedbackToastID(result.Request)
	wording, ok := sessionactions.FeedbackFor(result.Action, sessionLabel(result.Target), result.Profile)
	if !ok {
		m.clearToastByID(id)
		return nil
	}
	// What the toast SAYS comes from the shared wording — the overview reports the
	// same outcomes on its feedback row, and a second switch here is how the two
	// used to be able to describe one close differently. What it LOOKS like is
	// this surface's own business, which is why the severity is decided beside it
	// rather than carried in the vocabulary.
	text, ok := wording.Outcome(result.Outcome, result.Detail)
	if !ok {
		// Refused and cancelled never reach here: they are decided before an
		// effect runs and reported by the step the controller returns.
		m.clearToastByID(id)
		return nil
	}
	severity := outcomeSeverity(result.Outcome)
	outcome := Toast{
		Target:      result.Target,
		Severity:    severity,
		Unconfirmed: result.Outcome == sessionactions.OutcomeUnconfirmed,
		Text:        text,
	}
	// A failed or unconfirmed outcome keeps no deadline, so prepareToast retains
	// it; only a success fades on its own.
	if severity != toastError && severity != toastWarning {
		outcome.Expires = modelNow(*m).Add(defaultToastTTL)
	}
	return m.replaceToastByID(id, outcome)
}

// outcomeSeverity is how loudly each reportable outcome is drawn. It covers
// exactly the three Feedback.Outcome has a sentence for; anything else never
// reaches a toast, and info is the harmless answer if one ever did.
func outcomeSeverity(outcome sessionactions.Outcome) toastSeverity {
	switch outcome {
	case sessionactions.OutcomeSucceeded:
		return toastSuccess
	case sessionactions.OutcomeUnconfirmed:
		return toastWarning
	case sessionactions.OutcomeFailed:
		return toastError
	default:
		return toastInfo
	}
}

// sessionLabel is what to call a target in a sentence.
func sessionLabel(target sessionactions.Target) string {
	return dashboard.SessionDisplayTitle(target.Session)
}

// closeWithToast dispatches the close, reserves the recovery, and reports that
// the close is in flight.
//
// The reservation is not yet an offer: it captures the snapshot while the row
// still exists, and applyCloseOutcome promotes it only if the close is confirmed.
// Capturing later is not an option — the row is by then deliberately gone — and
// offering earlier is what used to advertise an undo for closes that failed.
func (m *Model) closeWithToast(rs session.RunningSession, request sessionactions.RequestID) tea.Cmd {
	cmds := []tea.Cmd{commands.CloseSessionRow(m.cfg, rs)}
	if snapshot, ok := m.recoverySnapshot(rs); ok {
		m.recovery = m.recovery.Reserve(request, snapshot)
	}
	if c := m.beginActionFeedback(request, commands.CloseSession, dashboard.SessionDisplayTitle(rs), ""); c != nil {
		cmds = append(cmds, c)
	}
	m.setFeedbackTarget(request, sessionactions.Capture(rs))
	return tea.Batch(cmds...)
}

func (m *Model) setFeedbackTarget(request sessionactions.RequestID, target sessionactions.Target) {
	toasts := append([]Toast(nil), m.toasts...)
	for i := range toasts {
		if toasts[i].id == actionFeedbackToastID(request) {
			toasts[i].Target = target
		}
	}
	m.toasts = toasts
}

// recoverySnapshot reconstructs what a relaunch of rs would need, before the
// close that makes it unreconstructible.
//
// It answers false in two cases, and both mean "there will be no recovery to
// offer". A profile that is not in the loaded configuration has no launch path.
// And the tab this dashboard is itself running in takes the dashboard with it:
// the surface that would show the undo, and the 30 seconds it would last, both
// end with the close.
func (m Model) recoverySnapshot(rs session.RunningSession) (sessionactions.Snapshot, bool) {
	if m.actionHost.Hosts(sessionactions.Capture(rs)) {
		return sessionactions.Snapshot{}, false
	}
	var accounts []config.Account
	if m.cfg != nil {
		accounts = m.cfg.Accounts
	}
	account, ok := commands.FindAccountByName(accounts, rs.EffectiveProfile())
	if !ok {
		return sessionactions.Snapshot{}, false
	}
	identity, _ := conversation.New(rs.Harness, rs.HarnessSessionID)
	return sessionactions.Snapshot{
		Conversation: identity,
		Backend:      rs.Backend,
		Session:      session.SessionFromRunning(rs),
		Account:      account,
		Label:        dashboard.SessionDisplayTitle(rs),
	}, true
}

// applyCloseOutcome is what a reported close does to the recovery stack and to
// the operator's feedback. It is the one action with bookkeeping of its own, so
// it is spelled out rather than routed through reportActionOutcome.
//
// Only a confirmed close publishes a recovery. An unconfirmed one — the tab was
// still listed when the polls ran out, or the listing could not be read — and a
// failed one both discard the reservation, because relaunching a session that is
// still running produces a second copy of it rather than an undo.
func (m *Model) applyCloseOutcome(result sessionactions.Result) tea.Cmd {
	if result.Outcome != sessionactions.OutcomeSucceeded {
		m.recovery = m.recovery.Discard(result.Request)
		return m.reportActionOutcome(result)
	}

	now := modelNow(*m)
	recovery, offered := m.recovery.Confirm(result.Request, now.Add(undoWindow))
	m.recovery = recovery
	if !offered {
		return m.reportActionOutcome(result)
	}
	// The recovery toast says "closed X" itself, with the undo beside it, so the
	// per-dispatch channel has nothing left to report.
	m.clearToastByID(actionFeedbackToastID(result.Request))
	return m.refreshRecoveryToast(now)
}

// The "session is locked — press L to unlock" denial toast is gone with the
// keys that raised it. It existed because a direct shortcut had no way to say
// "not on this row" before it was pressed; the three destructive commands are
// reached through the actions overlay and the palette now, and both draw an
// unavailable entry dimmed with its reason beside it. The toast's own text was
// the tell: it named `L`, which is no longer the unlock key, and a refusal that
// has to name a key is a refusal arriving too late.

// refreshRecoveryToast rewrites the one toast that names the recoverable closes,
// or clears it when there are none left. It expires with the last entry it
// names, so the affordance never outlives what it offers.
func (m *Model) refreshRecoveryToast(now time.Time) tea.Cmd {
	text := m.undoToastText()
	deadline, ok := m.recovery.Deadline(now)
	if text == "" || !ok {
		m.clearToastByID(undoCloseToastID)
		return nil
	}
	return m.replaceToastByID(undoCloseToastID, Toast{
		Severity: toastInfo,
		Text:     text,
		Expires:  deadline,
	})
}

// undoToastText returns the user-facing message for the recovery toast. A single
// entry shows its label; several collapse into a count with "undo last" so the
// affordance stays accurate.
//
// It names `u`, which is bound at the dashboard again, and the palette command
// remains for anyone who reaches for it by name. The window is worth printing
// either way: both routes expire with the entries, so a toast that outlived them
// would be offering something already gone.
func (m *Model) undoToastText() string {
	active := m.recovery.Available(modelNow(*m))
	remaining := fmt.Sprintf("%ds", m.recovery.SecondsRemaining(modelNow(*m)))
	switch len(active) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("ended session %s · %s %s (%s)", active[0].Label, keyUndoClose, active[0].Verb(), remaining)
	default:
		return fmt.Sprintf("ended %d sessions · %s %s last (%s)", len(active), keyUndoClose, active[len(active)-1].Verb(), remaining)
	}
}

// activeUndoEntries reports the closes that may still be undone. It is what the
// Undo Last Close command's availability reads, so an expired entry is never
// silently revived by a palette that had not looked recently.
func (m Model) activeUndoEntries() []sessionactions.Snapshot {
	return m.recovery.Available(modelNow(m))
}

// sweepRecovery drops entries past their deadline and keeps the recovery toast's
// wording in step with what is left. Called from the toast tick, so the stack
// cannot accumulate after repeated closes nobody undid.
func (m *Model) sweepRecovery() {
	now := modelNow(*m)
	m.recovery = m.recovery.Sweep(now)
	if !m.hasToastID(undoCloseToastID) {
		return
	}
	// The toast list is non-empty here, so refreshRecoveryToast replaces in
	// place and returns no command; a second tick command would double the
	// sweeper.
	m.refreshRecoveryToast(now)
}

func (m Model) hasToastID(id int) bool {
	for _, t := range m.toasts {
		if t.id == id {
			return true
		}
	}
	return false
}

// recoveryDoneMsg reports one relaunch attempted from the recovery stack.
//
// It is the root's own message rather than a commands.ActionDoneMsg because its
// request identity is minted by the recovery stack, and a request numbered 1
// there names a different operation from a request numbered 1 in the session
// action controller. Sharing the message would have the controller correlate the
// two by accident.
type recoveryDoneMsg struct {
	request sessionactions.RequestID
	label   string
	err     error
}

// undoLastCmd claims the most recent recoverable close and relaunches it.
//
// The entry is claimed rather than consumed: it is off the offer while the
// relaunch is in flight, so a second `u` takes the close below it instead of
// launching the same session twice, and a failed relaunch puts it back with the
// time it had left.
func (m *Model) undoLastCmd() tea.Cmd {
	now := modelNow(*m)
	recovery, claimed, ok := m.recovery.Claim(now)
	m.recovery = recovery
	if !ok {
		return m.refreshRecoveryToast(now)
	}

	label := claimed.Snapshot.Label
	request := claimed.Request
	cfg := m.cfg
	launch := func() tea.Msg {
		err := commands.RecoverClosed(context.Background(), commands.TerminalDependencies(cfg), claimed.Snapshot.Session, claimed.Snapshot.Conversation, claimed.Snapshot.Backend)
		return recoveryDoneMsg{request: request, label: label, err: err}
	}

	cmds := []tea.Cmd{launch}
	if c := m.replaceToastByID(undoCloseToastID, Toast{
		Severity: toastInfo,
		Text:     fmt.Sprintf("restoring %s…", label),
		Expires:  now.Add(progressToastTTL),
	}); c != nil {
		cmds = append(cmds, c)
	}
	return tea.Batch(cmds...)
}

// handleRecoveryDone applies one relaunch's outcome. A success consumes the
// entry; a failure releases it, keeping the deadline it already had, so the
// operator may retry for as long as the close was going to stay undoable and no
// longer.
func (m Model) handleRecoveryDone(msg recoveryDoneMsg) (tea.Model, tea.Cmd) {
	now := modelNow(m)
	var cmds []tea.Cmd
	if msg.err != nil {
		m.recovery = m.recovery.Release(msg.request)
		if c := m.pushToast(Toast{
			Severity: toastError,
			Text:     fmt.Sprintf("restore failed for %s: %v", msg.label, msg.err),
		}); c != nil {
			cmds = append(cmds, c)
		}
		if c := m.refreshRecoveryToast(now); c != nil {
			cmds = append(cmds, c)
		}
	} else {
		m.recovery = m.recovery.Restored(msg.request)
		restored := Toast{Severity: toastSuccess, Text: fmt.Sprintf("restored %s", msg.label)}
		if m.undoToastText() == "" {
			// Nothing is left to undo, so the recovery channel carries the
			// result rather than being cleared and immediately replaced.
			if c := m.replaceToastByID(undoCloseToastID, restored); c != nil {
				cmds = append(cmds, c)
			}
		} else {
			if c := m.refreshRecoveryToast(now); c != nil {
				cmds = append(cmds, c)
			}
			if c := m.pushToast(restored); c != nil {
				cmds = append(cmds, c)
			}
		}
	}
	m.actionErr = msg.err
	cmds = append(cmds, m.requestTopologyRefresh())
	return m, tea.Batch(cmds...)
}
