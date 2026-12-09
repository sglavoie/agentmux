package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// undoTestNow is the instant every deadline in this file is expressed against.
// Nothing here sleeps: the model's clock is frozen at it and moved explicitly
// when a test is about expiry.
var undoTestNow = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

// frozenClock pins the model's render clock, which is the same clock the toast
// TTLs and the recovery deadlines now read.
func frozenClock(m Model, at *time.Time) Model {
	m.now = func() time.Time { return *at }
	return m
}

// undoTestModel is a dashboard with sessions loaded and a frozen clock.
func undoTestModel(at *time.Time) Model {
	return loadSessions(frozenClock(testModelWithSessions(), at), makeSessions())
}

// reportClose answers the close the model has in flight, the way the effect's
// ActionDoneMsg does when the backend reports back. The request identity is read from
// the controller rather than guessed, which is what makes the completion land on
// the dispatch the test made.
func reportClose(t *testing.T, m Model, completion commands.ActionDoneMsg) Model {
	t.Helper()
	inflight := m.sessionActions.InFlight()
	if len(inflight) != 1 {
		t.Fatalf("in-flight dispatches = %d, want exactly the close", len(inflight))
	}
	completion.Request = uint64(inflight[0].Request)
	updated, _ := m.Update(completion)
	return updated.(Model)
}

// closeAndConfirm is the whole successful path: choose close from the actions
// overlay, then report that the tab was observed to go.
func closeAndConfirm(t *testing.T, m Model) Model {
	t.Helper()
	return reportClose(t, pressRowAction(t, m, keyClose), commands.ActionDoneMsg{})
}

// selectedLabel is what the row under the cursor is called in a sentence. The
// tests below assert against it rather than against a hard-coded title, because
// which of the fixture rows sorts first is a property of the list view and not
// of the close they are about.
func selectedLabel(t *testing.T, m Model) string {
	t.Helper()
	s, ok := m.selectedSession()
	if !ok {
		t.Fatal("no row is selected")
	}
	return dashboard.SessionDisplayTitle(s)
}

// toastByID returns the text carried on an addressable channel.
func toastByID(m Model, id int) string {
	for _, toast := range m.toasts {
		if toast.id == id {
			return toast.Text
		}
	}
	return ""
}

// recoveryWith builds a stack of confirmed closes without dispatching any, for
// the tests whose subject is what `u` does rather than how an entry got there.
func recoveryWith(at time.Time, labels ...string) sessionactions.Recovery {
	r := sessionactions.Recovery{}
	for i, label := range labels {
		request := sessionactions.RequestID(i + 1)
		r = r.Reserve(request, sessionactions.Snapshot{
			Session: config.Session{Title: label, Directory: "/home/user/" + label, Account: "work"},
			Account: config.Account{Name: "work"},
			Label:   label,
		})
		r, _ = r.Confirm(request, at.Add(undoWindow))
	}
	return r
}

// TestSessionFromRunningSnapshotMatchesRunning verifies the snapshot we
// stash for undo captures the launchable identity (title, directory,
// profile, env, groups) of the running session.
func TestSessionFromRunningSnapshotMatchesRunning(t *testing.T) {
	t.Parallel()

	rs := session.RunningSession{
		Base:      "api",
		Project:   "api",
		Profile:   "work",
		Account:   "work",
		Directory: "/home/user/api",
		Groups:    []string{"backend"},
	}
	snap := session.SessionFromRunning(rs)
	if snap.Title != "api" {
		t.Errorf("Title: got %q, want %q", snap.Title, "api")
	}
	if snap.Directory != "/home/user/api" {
		t.Errorf("Directory: got %q, want %q", snap.Directory, "/home/user/api")
	}
	if snap.EffectiveProfile() != "work" {
		t.Errorf("EffectiveProfile: got %q, want %q", snap.EffectiveProfile(), "work")
	}
	if len(snap.Groups) != 1 || snap.Groups[0] != "backend" {
		t.Errorf("Groups: got %v, want [backend]", snap.Groups)
	}
}

// Close is an actions-overlay entry rather than a dashboard key now, so these
// tests reach `X` through the overlay. The mnemonic is unchanged and so is
// everything the entry does; only the two keystrokes in front of it are new.
// That `X` no longer dispatches from the list is asserted where it belongs, in
// TestRetiredDirectActionKeysDoNotDispatch.

// TestCloseIsAnnouncedBeforeItIsRecoverable is the premature-success guard at
// the dashboard: the dispatch says what it is doing, and only the confirmed
// completion says it is done and offers the undo.
func TestCloseIsAnnouncedBeforeItIsRecoverable(t *testing.T) {
	t.Parallel()

	at := undoTestNow
	m := undoTestModel(&at)
	label := selectedLabel(t, m)

	dispatched, cmd := runRowAction(t, m, keyClose)
	if dispatched.mode != ModeList {
		t.Fatalf("expected ModeList after close, got %d", dispatched.mode)
	}
	if cmd == nil {
		t.Fatal("expected a close+toast cmd, got nil")
	}
	if got := dispatched.activeUndoEntries(); len(got) != 0 {
		t.Fatalf("a close was recoverable before it was confirmed: %v", got)
	}
	if len(dispatched.toasts) != 1 || !strings.Contains(dispatched.toasts[0].Text, "ending session "+label) {
		t.Fatalf("in-flight toast = %v, want a pending close", dispatched.toasts)
	}
	if strings.Contains(dispatched.toasts[0].Text, "undo") {
		t.Errorf("an undo was advertised for an unconfirmed close: %q", dispatched.toasts[0].Text)
	}

	confirmed := reportClose(t, dispatched, commands.ActionDoneMsg{})
	if got := confirmed.activeUndoEntries(); len(got) != 1 || got[0].Label != label {
		t.Fatalf("recoverable closes after confirmation = %v, want %s", got, label)
	}
	text := toastByID(confirmed, undoCloseToastID)
	if !strings.Contains(text, "ended session "+label) || !strings.Contains(text, keyUndoClose+" relaunch") {
		t.Fatalf("recovery toast = %q, want the close and the undo key", text)
	}
	assertStatusBarContains(t, confirmed, keyUndoClose+" relaunch")
	// The per-dispatch channel has nothing left to say once the recovery toast
	// carries the result.
	if got := toastByID(confirmed, actionFeedbackToastID(1)); got != "" {
		t.Errorf("the dispatch channel still holds %q beside the recovery toast", got)
	}
}

// TestUnconfirmedCloseOffersNoRecovery is the false-recovery guard. A close
// whose tab was never observed to go may still be running, and relaunching it
// would produce a second copy rather than an undo.
func TestUnconfirmedCloseOffersNoRecovery(t *testing.T) {
	t.Parallel()

	at := undoTestNow
	m := reportClose(t, pressRowAction(t, undoTestModel(&at), keyClose), commands.ActionDoneMsg{Unconfirmed: true})

	if got := m.activeUndoEntries(); len(got) != 0 {
		t.Fatalf("an unconfirmed close left a recovery behind: %v", got)
	}
	if got := toastByID(m, undoCloseToastID); got != "" {
		t.Errorf("an unconfirmed close raised the recovery toast: %q", got)
	}
	text := toastByID(m, actionFeedbackToastID(1))
	if !strings.Contains(text, "not confirmed") {
		t.Fatalf("outcome toast = %q, want it to say the close was not confirmed", text)
	}
	if strings.Contains(text, "ended session api") {
		t.Errorf("an unconfirmed close was reported in the past tense: %q", text)
	}
}

// TestFailedCloseOffersNoRecovery is the other half: an attempt that reached
// tmux and failed names the failure and leaves nothing to undo.
func TestFailedCloseOffersNoRecovery(t *testing.T) {
	t.Parallel()

	at := undoTestNow
	m := reportClose(t, pressRowAction(t, undoTestModel(&at), keyClose), commands.ActionDoneMsg{Err: errors.New("no such tab")})

	if got := m.activeUndoEntries(); len(got) != 0 {
		t.Fatalf("a failed close left a recovery behind: %v", got)
	}
	text := toastByID(m, actionFeedbackToastID(1))
	if !strings.Contains(text, "could not end session") || !strings.Contains(text, "no such tab") {
		t.Fatalf("failure toast = %q, want the verb and the reason", text)
	}
}

// TestCloseIsRecoverableWithConfirmationEnabled covers the second eligible
// route: the operator opted into the modal, answered it, and the close that
// followed is as recoverable as one dispatched straight away.
func TestCloseIsRecoverableWithConfirmationEnabled(t *testing.T) {
	t.Parallel()

	at := undoTestNow
	m := loadSessions(frozenClock(modalConfirmModel(), &at), makeSessions())

	prompted := pressRowAction(t, m, keyClose)
	if prompted.mode != ModeConfirm {
		t.Fatalf("expected ModeConfirm under opt-out, got %d", prompted.mode)
	}
	if got := prompted.activeUndoEntries(); len(got) != 0 {
		t.Errorf("a recovery was published before the confirmation was answered: %v", got)
	}

	answered := pressKey(prompted, "y")
	confirmed := reportClose(t, answered, commands.ActionDoneMsg{})
	if got := confirmed.activeUndoEntries(); len(got) != 1 {
		t.Fatalf("recoverable closes after a confirmed close = %v, want one", got)
	}
}

// TestTheWindowStartsWhenTheCloseIsConfirmed: a close that takes two seconds to
// report back still offers the operator thirty seconds of undo.
func TestTheWindowStartsWhenTheCloseIsConfirmed(t *testing.T) {
	t.Parallel()

	at := undoTestNow
	m := undoTestModel(&at)
	dispatched := pressRowAction(t, m, keyClose)

	at = at.Add(2 * time.Second)
	confirmed := reportClose(t, dispatched, commands.ActionDoneMsg{})

	at = at.Add(undoWindow - time.Millisecond)
	if got := confirmed.activeUndoEntries(); len(got) != 1 {
		t.Fatalf("the entry expired early: the window ran from the dispatch, not the confirmation")
	}
	at = at.Add(time.Millisecond)
	if got := confirmed.activeUndoEntries(); len(got) != 0 {
		t.Fatalf("the entry outlived its deadline: %v", got)
	}
}

// TestMultipleClosesAggregateToSingleToast verifies that successive confirmed
// closes stack behind the addressable recovery toast rather than pushing fresh
// ones.
func TestMultipleClosesAggregateToSingleToast(t *testing.T) {
	t.Parallel()

	at := undoTestNow
	m := undoTestModel(&at)
	for range 3 {
		// Each pass acts on the row under the cursor; the snapshots are
		// distinct, but the toast collapses into a single slot.
		m = closeAndConfirm(t, m)
	}
	if got := m.activeUndoEntries(); len(got) != 3 {
		t.Fatalf("recoverable closes = %d, want 3", len(got))
	}
	undoToasts := 0
	for _, toast := range m.toasts {
		if toast.id == undoCloseToastID {
			undoToasts++
		}
	}
	if undoToasts != 1 {
		t.Fatalf("expected exactly 1 aggregating undo toast, got %d (toasts=%v)", undoToasts, m.toasts)
	}
	if text := toastByID(m, undoCloseToastID); !strings.Contains(text, "3 sessions") {
		t.Errorf("expected aggregated toast to mention count, got %q", text)
	}
}

// TestUndoLastConsumesNewestEntry verifies Undo Last Close takes the most recent
// entry and produces a launch cmd, and that the entry is gone only once the
// relaunch reports success.
func TestUndoLastConsumesNewestEntry(t *testing.T) {
	t.Parallel()

	at := undoTestNow
	m := undoTestModel(&at)
	m.recovery = recoveryWith(at, "first", "second")

	claimed, cmd := runDashboardCommand(t, m, commands.UndoClose)
	if cmd == nil {
		t.Fatal("expected non-nil launch cmd from undo")
	}
	if got := claimed.activeUndoEntries(); len(got) != 1 || got[0].Label != "first" {
		t.Fatalf("remaining entries = %v, want first alone", got)
	}
	if text := toastByID(claimed, undoCloseToastID); !strings.Contains(text, "restoring second") {
		t.Fatalf("in-flight toast = %q, want the restore in progress", text)
	}

	updated, _ := claimed.Update(recoveryDoneMsg{request: 1, label: "second"})
	restored := updated.(Model)
	if got := restored.activeUndoEntries(); len(got) != 1 || got[0].Label != "first" {
		t.Fatalf("entries after a successful restore = %v, want first alone", got)
	}
	found := false
	for _, toast := range restored.toasts {
		if strings.Contains(toast.Text, "restored second") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no toast reported the restore: %v", restored.toasts)
	}
}

// TestRepeatedUndoWalksBackThroughRepeatedCloses is the repeated-undo guard: a
// second `u` while the first relaunch is still in flight takes the close below
// it rather than launching the same session twice.
func TestRepeatedUndoWalksBackThroughRepeatedCloses(t *testing.T) {
	t.Parallel()

	at := undoTestNow
	m := undoTestModel(&at)
	m.recovery = recoveryWith(at, "first", "second")

	first := pressKey(m, keyUndoClose)
	if got := first.activeUndoEntries(); len(got) != 1 || got[0].Label != "first" {
		t.Fatalf("after one undo = %v, want first alone", got)
	}
	second := pressKey(first, keyUndoClose)
	if got := second.activeUndoEntries(); len(got) != 0 {
		t.Fatalf("after two undos = %v, want none left to offer", got)
	}
	third := pressKey(second, keyUndoClose)
	if got := third.activeUndoEntries(); len(got) != 0 {
		t.Fatalf("a third undo found something to claim: %v", got)
	}
}
