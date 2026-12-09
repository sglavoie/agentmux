package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/cmdtest"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// TestProfileReplacementConfirmsAfterTheChoice is the ordering context.md asks
// for: a replacement profile is selected before the confirmation, so the prompt
// names the profile it is about to restart under.
func TestProfileReplacementConfirmsAfterTheChoice(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	m := sessionActionModel(true, row)
	m.targetSession = row

	m, _ = rowActionRunners()[commands.OverrideProfile](m)
	if m.mode != ModeConfigPicker {
		t.Fatalf("setup: mode = %v, want %v", m.mode, ModeConfigPicker)
	}
	m.configPickerCursor = accountIndexOf(t, m, "personal")

	updated, cmd := m.Update(keyPress(keyEnter))
	m = updated.(Model)
	if m.mode != ModeConfirm || cmd != nil {
		t.Fatalf("mode = %v, cmd = %v, want a confirmation and no dispatch", m.mode, cmd != nil)
	}
	if m.confirmAction != sessionactions.ConfirmReplaceProfile {
		t.Fatalf("confirm action = %q, want %q", m.confirmAction, sessionactions.ConfirmReplaceProfile)
	}
	if !strings.Contains(m.confirmConsequence, `"personal"`) {
		t.Fatalf("consequence %q does not name the chosen profile", m.confirmConsequence)
	}

	updated, cmd = m.Update(keyPress(keyY))
	m = updated.(Model)
	if cmd == nil {
		t.Fatal("confirmed profile replacement dispatched nothing")
	}
	if m.mode != ModeList {
		t.Fatalf("mode = %v, want %v", m.mode, ModeList)
	}
}

// TestChoosingTheCurrentProfileStaysANoOp keeps the picker's long-standing
// behavior through the controller: replacing a profile with the one already in
// use restarts nothing and confirms nothing.
func TestChoosingTheCurrentProfileStaysANoOp(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	m := sessionActionModel(true, row)
	m.targetSession = row

	m, _ = rowActionRunners()[commands.OverrideProfile](m)
	m.configPickerCursor = accountIndexOf(t, m, "work")

	updated, cmd := m.Update(keyPress(keyEnter))
	m = updated.(Model)

	if cmd != nil {
		t.Fatal("selecting the current profile dispatched a restart")
	}
	if m.mode != ModeList {
		t.Fatalf("mode = %v, want %v", m.mode, ModeList)
	}
	if m.sessionActions.Busy() {
		t.Fatal("controller still busy after the no-op")
	}
}

// TestStaleTargetIsRefusedRatherThanRetargeted is the captured-target contract
// seen from the host: a row that has gone while the operator sat in the
// confirmation is refused with an explanation, and nothing is dispatched against
// whatever now occupies its address.
func TestStaleTargetIsRefusedRatherThanRetargeted(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	other := session.RunningSession{
		TabID: 22, WindowID: 303, Base: "backend", Project: "backend", Profile: "work",
		LaunchID: "launch-2", HarnessSessionID: "sess-2",
	}
	m := sessionActionModel(true, row)
	m.targetSession = row

	m, _ = rowActionRunners()[commands.CloseSession](m)
	if m.mode != ModeConfirm {
		t.Fatalf("setup: mode = %v, want %v", m.mode, ModeConfirm)
	}
	m = loadSessions(m, []session.RunningSession{other})

	updated, cmd := m.Update(keyPress(keyY))
	m = updated.(Model)

	if cmd != nil && !cmdtest.IsTimer(cmd) {
		t.Fatal("a stale confirmation scheduled terminal work")
	}
	if got := m.activeUndoEntries(); len(got) != 0 {
		t.Fatalf("undo entries = %v, want none for a refused action", got)
	}
	if len(m.toasts) != 1 || m.toasts[0].Severity != toastWarning {
		t.Fatalf("toasts = %+v, want one warning explaining the refusal", m.toasts)
	}
	if m.mode != ModeList {
		t.Fatalf("mode = %v, want %v", m.mode, ModeList)
	}
	if m.sessionActions.Busy() {
		t.Fatal("controller still busy after a refusal")
	}
}

// TestHostTabConfirmationSaysTheDashboardClosesWithIt is the hosting-tab
// warning. The action is still offered — restarting the session beside the
// dashboard is ordinary — but the sentence comes before the keystroke.
func TestHostTabConfirmationSaysTheDashboardClosesWithIt(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	m := sessionActionModel(true, row)
	m.targetSession = row
	m.actionHost = sessionactions.Host{TabID: row.TabID, WindowID: 999}

	hosted, _ := rowActionRunners()[commands.CloseSession](m)
	if hosted.mode != ModeConfirm {
		t.Fatalf("mode = %v, want %v", hosted.mode, ModeConfirm)
	}
	if !strings.Contains(hosted.confirmConsequence, hostTabConsequence) {
		t.Fatalf("consequence %q does not warn about the hosting tab", hosted.confirmConsequence)
	}
	if !strings.Contains(hosted.confirmConsequence, wantCloseConsequence) {
		t.Fatalf("consequence %q dropped the shared close wording", hosted.confirmConsequence)
	}

	m.actionHost = sessionactions.Host{TabID: row.TabID + 1, WindowID: 999}
	elsewhere, _ := rowActionRunners()[commands.CloseSession](m)
	if strings.Contains(elsewhere.confirmConsequence, hostTabConsequence) {
		t.Fatalf("consequence %q warns about a tab the dashboard does not live in", elsewhere.confirmConsequence)
	}
}

// TestHostTabIsTrackedIndependentlyOfSelection pins the identity the warning
// rests on. The hosting tab comes from the refresh that resolved it and is not
// moved by a cross-window selection handoff, which names the tab the dashboard
// should SELECT rather than the one it lives in.
func TestHostTabIsTrackedIndependentlyOfSelection(t *testing.T) {
	t.Parallel()

	m := testModelWithSessions()
	m = applySessions(m, commands.SessionsMsg{
		Sessions:     []session.RunningSession{sessionActionRow()},
		HostWindowID: 909,
		HostTabID:    99,
	})
	if m.actionHost != (sessionactions.Host{WindowID: 909, TabID: 99}) {
		t.Fatalf("host = %+v, want window 909 in tab 99", m.actionHost)
	}

	// A refresh that could not resolve the host reports zero, which is "unknown"
	// and must not erase an answer an earlier refresh did have.
	m = applySessions(m, commands.SessionsMsg{
		Sessions:       []session.RunningSession{sessionActionRow()},
		SelectionTabID: 22,
	})
	if m.actionHost != (sessionactions.Host{WindowID: 909, TabID: 99}) {
		t.Fatalf("host = %+v after an unresolved refresh, want it preserved", m.actionHost)
	}
}

// TestActionDoneCorrelatesWithItsDispatch is the completion contract: the reply
// clears the record of the dispatch it answers, and a reply naming nothing in
// flight still reaches the model's own error handling.
func TestActionDoneCorrelatesWithItsDispatch(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	m := sessionActionModel(false, row)
	m.targetSession = row

	m, _ = rowActionRunners()[commands.CloseSession](m)
	inflight := m.sessionActions.InFlight()
	if len(inflight) != 1 {
		t.Fatalf("in flight = %+v, want one dispatch", inflight)
	}
	request := inflight[0].Request

	updated, _ := m.Update(commands.ActionDoneMsg{Request: uint64(request)})
	m = updated.(Model)
	if got := m.sessionActions.InFlight(); len(got) != 0 {
		t.Fatalf("in flight = %+v, want the dispatch cleared", got)
	}

	// An uncorrelated completion — an undo, a direct key, a reply already
	// reported — is still the model's to record.
	failure := errors.New("terminal action refused")
	updated, _ = m.Update(commands.ActionDoneMsg{Err: failure})
	m = updated.(Model)
	if !errors.Is(m.actionErr, failure) {
		t.Fatalf("actionErr = %v, want %v", m.actionErr, failure)
	}
}

// TestUnrelatedConfirmationsStillReachTheirOwnHandlers is the multiplexing
// guard. The confirm overlay and the profile picker are shared with the
// worktree, handoff, launcher, and ASL flows, and the controller's "is this
// mine" question must answer no for all of them.
func TestUnrelatedConfirmationsStillReachTheirOwnHandlers(t *testing.T) {
	t.Parallel()

	m := sessionActionModel(true, sessionActionRow())
	if m.sessionActionAwaitingConfirm() || m.sessionActionAwaitingProfile() {
		t.Fatal("a fresh model claims a pending session action")
	}

	m.confirmAction = "worktree forget"
	m.confirmReturnMode = ModeWorktrees
	m.mode = ModeConfirm
	if m.sessionActionAwaitingConfirm() {
		t.Fatal("a worktree confirmation was claimed by the session-action controller")
	}
	updated, _ := m.Update(keyPress(keyEsc))
	got := updated.(Model)
	if got.mode != ModeWorktrees {
		t.Fatalf("mode = %v, want the worktree flow's own return mode %v", got.mode, ModeWorktrees)
	}
}

// paletteIndexOf is the row one command occupies in the current results.
func paletteIndexOf(t *testing.T, m Model, id commands.ID) int {
	t.Helper()
	for i, result := range m.commandResults {
		if result.ID == id {
			return i
		}
	}
	t.Fatalf("command %q is not in the palette results", id)
	return -1
}

// accountIndexOf is the row one profile occupies in the open picker.
func accountIndexOf(t *testing.T, m Model, name string) int {
	t.Helper()
	for i, account := range m.configPickerAccounts {
		if account.Name == name {
			return i
		}
	}
	t.Fatalf("profile %q is not in the picker", name)
	return -1
}
