package tui

import (
	"testing"

	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// The confirmation wording is no longer declared in this package: both dashboard
// entry points reach it through the shared controller, so it is stated once in
// tui/sessionactions beside the verbs it pairs with. These read it back rather
// than restating it, which is what keeps a copy edit there from needing an edit
// here to stay honest.
var (
	wantCloseConsequence   = mustConsequence(commands.CloseSession)
	wantRestartConsequence = mustConsequence(commands.RestartSession)
)

func mustConsequence(id commands.ID) string {
	prompt, ok := sessionactions.ConfirmPromptFor(id, "")
	if !ok {
		panic("no confirmation prompt declared for " + string(id))
	}
	return prompt.Consequence
}

// sessionActionModel is a dashboard holding one row, with confirm_destructive
// as the case asks for it.
func sessionActionModel(confirms bool, rows ...session.RunningSession) Model {
	m := testModelWithSessions()
	m.client = nil
	m.width = 160
	m.height = 50
	m.cfg.Defaults.ConfirmDestructive = confirms
	return loadSessions(m, rows)
}

func sessionActionRow() session.RunningSession {
	return session.RunningSession{
		TabID: 22, WindowID: 202, Base: "api", Project: "api", Profile: "work",
		LaunchID: "launch-1", HarnessSessionID: "sess-1",
	}
}

// TestBothSurfacesShareConfirmationPolicy is the regression the shared
// controller exists for: the palette used to confirm every restart while the
// per-row menu honored confirm_destructive, so the same act had two answers
// depending on how it was reached.
func TestBothSurfacesShareConfirmationPolicy(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	for _, tc := range []struct {
		name     string
		confirms bool
		wantMode Mode
	}{
		{name: "confirm_destructive on", confirms: true, wantMode: ModeConfirm},
		{name: "confirm_destructive off", confirms: false, wantMode: ModeList},
	} {
		t.Run(tc.name, func(t *testing.T) {
			viaPalette := sessionActionModel(tc.confirms, row)
			ctx := captureCommandContext(viaPalette)
			palette, _ := commandByID(t, commands.RestartSession).Run(viaPalette, ctx)

			viaMenu := sessionActionModel(tc.confirms, row)
			viaMenu.targetSession = row
			menu, _ := rowActionRunners()[commands.RestartSession](viaMenu)

			if palette.mode != tc.wantMode || menu.mode != tc.wantMode {
				t.Fatalf("palette mode = %v, menu mode = %v, want %v for both", palette.mode, menu.mode, tc.wantMode)
			}
			if palette.confirmAction != menu.confirmAction {
				t.Fatalf("confirm action: palette %q, menu %q", palette.confirmAction, menu.confirmAction)
			}
			if palette.confirmConsequence != menu.confirmConsequence {
				t.Fatalf("consequence: palette %q, menu %q", palette.confirmConsequence, menu.confirmConsequence)
			}
		})
	}
}

// TestConfirmedCloseRunsTheSameEffectAsAnUnconfirmedOne is the other drift the
// controller removed. Answering the prompt used to dispatch a raw close from the
// confirm handler, so a confirmed close recorded no undo entry and raised no
// toast while an unconfirmed one did both.
func TestConfirmedCloseRunsTheSameEffectAsAnUnconfirmedOne(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()

	direct := sessionActionModel(false, row)
	direct.targetSession = row
	direct, directCmd := rowActionRunners()[commands.CloseSession](direct)

	confirmed := sessionActionModel(true, row)
	confirmed.targetSession = row
	confirmed, cmd := rowActionRunners()[commands.CloseSession](confirmed)
	if confirmed.mode != ModeConfirm || cmd != nil {
		t.Fatalf("setup: mode = %v, cmd = %v, want a prompt and no dispatch", confirmed.mode, cmd != nil)
	}
	updated, confirmedCmd := confirmed.Update(keyPress(keyY))
	confirmed = updated.(Model)

	if directCmd == nil || confirmedCmd == nil {
		t.Fatalf("commands: direct = %v, confirmed = %v, want both", directCmd != nil, confirmedCmd != nil)
	}
	if len(confirmed.sessionActions.InFlight()) != len(direct.sessionActions.InFlight()) {
		t.Fatalf("in-flight dispatches: direct %d, confirmed %d", len(direct.sessionActions.InFlight()), len(confirmed.sessionActions.InFlight()))
	}
	if len(confirmed.toasts) != len(direct.toasts) {
		t.Fatalf("toasts: direct %v, confirmed %v", direct.toasts, confirmed.toasts)
	}
	if confirmed.mode != ModeList {
		t.Fatalf("mode after confirming = %v, want %v", confirmed.mode, ModeList)
	}
	if confirmed.sessionActions.Busy() {
		t.Fatal("controller still busy after the confirmation was answered")
	}
}

// TestCancellingReturnsToTheActionsOverlay is the return-navigation contract at
// the menu entry point: esc out of the nested confirmation puts the operator
// back in the menu, on the row and at the scroll position they chose from.
func TestCancellingReturnsToTheActionsOverlay(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	m := sessionActionModel(true, row)
	m.targetSession = row
	m.actionsOffset = 0

	m, cmd := rowActionRunners()[commands.CloseSession](m)
	if m.mode != ModeConfirm || cmd != nil {
		t.Fatalf("setup: mode = %v, cmd = %v", m.mode, cmd != nil)
	}
	updated, _ := m.Update(keyPress(keyEsc))
	m = updated.(Model)

	if m.mode != ModeActions {
		t.Fatalf("mode = %v, want %v", m.mode, ModeActions)
	}
	if m.targetSession.WindowID != row.WindowID {
		t.Fatalf("target window = %d, want the row the action was chosen on (%d)", m.targetSession.WindowID, row.WindowID)
	}
	if m.confirmAction != "" || m.confirmConsequence != "" {
		t.Fatalf("prompt state survived the cancellation: action=%q consequence=%q", m.confirmAction, m.confirmConsequence)
	}
	if m.sessionActions.Busy() {
		t.Fatal("controller still busy after a cancellation")
	}
}

// TestCancellingReturnsToThePaletteQuery is the same contract at the palette
// entry point. The palette tears its query down before the command executes, so
// the query, cursor, and scroll position are restored from the captured origin
// rather than from anything left in the model.
func TestCancellingReturnsToThePaletteQuery(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	m := sessionActionModel(true, row)
	m.mode = ModeCommandPalette
	m.commandContext = captureCommandContext(m)
	m.commandQuery = "rest"
	m.commandResults = commands.PaletteResults(commandCatalog(), m, m.commandContext, m.commandQuery)
	if len(m.commandResults) == 0 {
		t.Fatal("setup: no palette results for query \"rest\"")
	}
	m.commandCursor = paletteIndexOf(t, m, commands.RestartSession)

	updated, _ := m.Update(keyPress(keyEnter))
	m = updated.(Model)
	if m.mode != ModeConfirm {
		t.Fatalf("setup: mode = %v, want %v", m.mode, ModeConfirm)
	}
	if m.commandQuery != "" {
		t.Fatalf("setup: palette query %q survived execution; the restore would be reading live state", m.commandQuery)
	}

	updated, _ = m.Update(keyPress(keyEsc))
	m = updated.(Model)

	if m.mode != ModeCommandPalette {
		t.Fatalf("mode = %v, want %v", m.mode, ModeCommandPalette)
	}
	if m.commandQuery != "rest" {
		t.Fatalf("query = %q, want the restored \"rest\"", m.commandQuery)
	}
	if got := paletteIndexOf(t, m, commands.RestartSession); m.commandCursor != got {
		t.Fatalf("cursor = %d, want the restart row at %d", m.commandCursor, got)
	}
}

// TestCancellingRestoresThePaletteSelectionByIdentity is why the captured
// origin carries a command ID and not only a row number.
//
// The palette's results are recomputed on restore, against a model that has
// moved on while the nested interaction was up. A command that became visible
// above the selection shifts every row below it, so the index the operator was
// on now names a different command — and putting them back on a command they
// never chose is a worse answer than the drift it was meant to fix.
func TestCancellingRestoresThePaletteSelectionByIdentity(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	m := sessionActionModel(true, row)
	m.mode = ModeCommandPalette
	m.commandContext = captureCommandContext(m)
	m.commandResults = commands.PaletteResults(commandCatalog(), m, m.commandContext, "")
	m.commandCursor = paletteIndexOf(t, m, commands.RestartSession)
	before := m.commandCursor
	scrollCommandPaletteToCursor(&m)

	updated, _ := m.Update(keyPress(keyEnter))
	m = updated.(Model)
	if m.mode != ModeConfirm {
		t.Fatalf("setup: mode = %v, want %v", m.mode, ModeConfirm)
	}

	// Clear Filters is hidden until a filter is applied, and it sits in the
	// Navigate block above every session command. Applying one while the
	// confirmation is up moves the restart row one place down, which is exactly
	// the drift an index-only restore cannot see.
	m.activeFilter = dashboard.Parse("api")

	updated, _ = m.Update(keyPress(keyEsc))
	m = updated.(Model)

	if m.mode != ModeCommandPalette {
		t.Fatalf("mode = %v, want %v", m.mode, ModeCommandPalette)
	}
	want := paletteIndexOf(t, m, commands.RestartSession)
	if want == before {
		t.Fatalf("the result set did not shift under the cancellation; this test proves nothing at index %d", before)
	}
	if m.commandCursor != want {
		t.Fatalf("cursor = %d, want the restart row at its new index %d", m.commandCursor, want)
	}
	if !m.commandContext.HasTarget || m.commandContext.Target.WindowID != row.WindowID {
		t.Fatalf("captured target = %+v, want window %d", m.commandContext, row.WindowID)
	}
	assertCommandPaletteSelectionVisible(t, m)
}

// TestCancellingTheProfilePickerReturnsToItsOrigin covers the deeper nesting:
// the picker is one step further in than the confirmation, and cancelling it
// still returns to the surface the action was chosen from.
func TestCancellingTheProfilePickerReturnsToItsOrigin(t *testing.T) {
	t.Parallel()

	row := sessionActionRow()
	m := sessionActionModel(true, row)
	m.targetSession = row

	m, _ = rowActionRunners()[commands.OverrideProfile](m)
	if m.mode != ModeConfigPicker {
		t.Fatalf("setup: mode = %v, want %v", m.mode, ModeConfigPicker)
	}
	updated, _ := m.Update(keyPress(keyEsc))
	m = updated.(Model)

	if m.mode != ModeActions {
		t.Fatalf("mode = %v, want %v", m.mode, ModeActions)
	}
	if m.sessionActions.Busy() {
		t.Fatal("controller still busy after cancelling the picker")
	}
}
