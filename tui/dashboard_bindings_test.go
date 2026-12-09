package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/launch"
)

// dashboardKeyPress builds the KeyPressMsg for a binding's canonical key.
// keyPress covers the printable keys the older tests press by hand; the two the
// binding table names that it does not spell are added here rather than there,
// so a table entry is always pressable from a test.
func dashboardKeyPress(key string) tea.KeyPressMsg {
	switch key {
	case keySpace:
		return keyPress(" ")
	case keyCtrlC:
		return tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl})
	}
	return keyPress(key)
}

// bindingOutcome is everything a dashboard binding can be observed to do to the
// model, flattened so two execution paths can be compared as values. It is
// deliberately wider than any single command touches: a field nothing reads is
// free, and a field nobody thought to compare is how a divergence hides.
type bindingOutcome struct {
	mode                   Mode
	targetTab              int
	confirmAction          string
	confirmConsequence     string
	confirmReturnMode      Mode
	configPickerPurpose    launch.ConfigPickerPurpose
	configPickerReturnMode Mode
	configPickerCurrent    string
	detailWindow           int
	inspectorDisplay       inspectorDisplay
	paneFocus              paneFocus
	previewWindowID        int
	projectSwitcherKey     string
	listView               dashboard.ViewMode
	deprecationDismissed   bool
	filterRaw              string
	toastTexts             string
	issuedCmd              bool
}

func observeBinding(m Model, cmd tea.Cmd) bindingOutcome {
	texts := make([]string, 0, len(m.toasts))
	for _, t := range m.toasts {
		texts = append(texts, t.Text)
	}
	return bindingOutcome{
		mode:                   m.mode,
		targetTab:              m.targetSession.TabID,
		confirmAction:          m.confirmAction,
		confirmConsequence:     m.confirmConsequence,
		confirmReturnMode:      m.confirmReturnMode,
		configPickerPurpose:    m.configPickerPurpose,
		configPickerReturnMode: m.configPickerReturnMode,
		configPickerCurrent:    m.configPickerCurrent,
		detailWindow:           m.detailWindowID,
		inspectorDisplay:       m.inspectorDisplay,
		paneFocus:              m.paneFocus,
		previewWindowID:        m.previewWindowID,
		projectSwitcherKey:     m.projectSwitcherKey,
		listView:               m.listView,
		deprecationDismissed:   m.deprecationDismissed,
		filterRaw:              m.activeFilter.Raw,
		toastTexts:             strings.Join(texts, "|"),
		issuedCmd:              cmd != nil,
	}
}

// runViaPalette executes id the way the command palette does: consult the
// command's own gates, and run it only if they pass. It is the reference the
// direct-key path is measured against.
func runViaPalette(m Model, id commands.ID) bindingOutcome {
	candidate, ok := dashboardCommand(id)
	if !ok {
		return observeBinding(m, nil)
	}
	ctx := captureCommandContext(m)
	if !candidate.IsVisible(m, ctx) || !candidate.AvailabilityFor(m, ctx).Available {
		return observeBinding(m, nil)
	}
	updated, cmd := candidate.Execute(m, ctx)
	return observeBinding(updated, cmd)
}

func runViaKey(m Model, key string) bindingOutcome {
	updated, cmd := m.Update(dashboardKeyPress(key))
	return observeBinding(updated.(Model), cmd)
}

// dashboardBindingStates are the model states a binding is exercised against.
// Between them they cover every gate any dashboard command consults: no
// selection at all, a session that is and is not active, a locked one, a
// configured project and an unconfigured one, a synthetic summary row, a
// visible banner, and an active filter.
func dashboardBindingStates(t *testing.T) []struct {
	name string
	m    Model
} {
	t.Helper()

	empty := testModelWithSessions()

	active := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 1, WindowID: 11, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})

	attention := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 2, WindowID: 12, Base: "backend", Account: "work", Directory: "/home/user/backend", State: "key",
	})

	locked := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 3, WindowID: 13, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt", Locked: true,
	})

	unconfigured := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 4, WindowID: 14, Base: "stray", Account: "nowhere", Directory: "/tmp/stray", State: "bolt",
	})

	banner := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 5, WindowID: 15, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})
	banner.deprecations = []config.Deprecation{{Key: "accounts", Replacement: "profiles"}}

	filtered := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 6, WindowID: 16, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})
	filtered.activeFilter = dashboard.Parse("api")

	return []struct {
		name string
		m    Model
	}{
		{"empty list", empty},
		{"active row", active},
		{"attention row", attention},
		{"locked row", locked},
		{"unconfigured project", unconfigured},
		{"deprecation banner visible", banner},
		{"filter active", filtered},
	}
}

// TestEveryDashboardBindingNamesACatalogCommand is the totality check that
// makes the table safe to derive labels from: a binding whose command does not
// exist would advertise a key in the footer and the palette that nothing runs.
func TestEveryDashboardBindingNamesACatalogCommand(t *testing.T) {
	t.Parallel()

	for _, binding := range dashboardBindings() {
		if len(binding.Keys) == 0 {
			t.Errorf("binding for %q declares no key", binding.Command)
			continue
		}
		if binding.Display == "" {
			t.Errorf("binding for %q declares no display spelling", binding.Command)
		}
		if _, ok := dashboardCommand(binding.Command); !ok {
			t.Errorf("binding %q names command %q, which is not in the catalog", binding.Key(), binding.Command)
		}
	}
}

// TestPaletteShortcutsComeFromTheBindingTable pins the derivation: no catalog
// entry carries a shortcut of its own, so a rebinding cannot leave the palette
// advertising the old key.
func TestPaletteShortcutsComeFromTheBindingTable(t *testing.T) {
	t.Parallel()

	bindings := dashboardBindings()
	for _, candidate := range commandCatalog() {
		want := bindings.Display(candidate.ID)
		if candidate.Shortcut != want {
			t.Errorf("%s: shortcut %q, binding table says %q", candidate.ID, candidate.Shortcut, want)
		}
	}
}

// TestDirectKeyAndPaletteAgree is the review item stated as a test: for every
// checked binding, in every state, pressing the key does exactly what running
// the command from the palette does. The two unchecked bindings are excluded
// here and covered by name below — their difference is the declaration, not an
// accident.
func TestDirectKeyAndPaletteAgree(t *testing.T) {
	t.Parallel()

	for _, state := range dashboardBindingStates(t) {
		for _, binding := range dashboardBindings() {
			if binding.Gate != commands.GateChecked {
				continue
			}
			// enter branches on list structure before it reaches the table, so it
			// is asserted on its own terms below.
			if binding.Binds(keyEnter) {
				continue
			}
			key := binding.Key()
			t.Run(state.name+"/"+key, func(t *testing.T) {
				viaKey := runViaKey(state.m, key)
				viaPalette := runViaPalette(state.m, binding.Command)
				if viaKey != viaPalette {
					t.Errorf("%s diverges:\n  key:     %+v\n  palette: %+v", binding.Command, viaKey, viaPalette)
				}
			})
		}
	}
}

// TestUncheckedBindingsRunTheirCommandRegardless states what the declared
// exceptions buy: each has no state in which it refuses at all, so a gate could
// only ever be a chance to get that wrong.
//
// UndoClose used to be the third. It kept its unchecked declaration for as long
// as it had a key, because a refused undo had to say "nothing to undo" rather
// than look dead; it has no dashboard key now, and the palette says the same
// thing by dimming the row.
func TestUncheckedBindingsRunTheirCommandRegardless(t *testing.T) {
	t.Parallel()

	unchecked := map[commands.ID]bool{}
	for _, binding := range dashboardBindings() {
		if binding.Gate == commands.GateUnchecked {
			unchecked[binding.Command] = true
		}
	}
	want := map[commands.ID]bool{commands.ToggleInspector: true, commands.SwitchProject: true}
	if len(unchecked) != len(want) {
		t.Fatalf("unchecked bindings: got %v, want %v", unchecked, want)
	}
	for id := range want {
		if !unchecked[id] {
			t.Errorf("%s is no longer declared unchecked; the key now drops its own refusal", id)
		}
	}
}

// TestEveryRefusedBindingIsSilentAndInert is what replaced the lock toast. No
// dashboard key announces a refusal any more: the three destructive commands
// that used to need one are reached through the actions overlay and the palette,
// which draw an unavailable entry dimmed with its reason beside it — before the
// keystroke rather than after it. So a key whose command refuses must leave the
// model untouched and say nothing at all.
func TestEveryRefusedBindingIsSilentAndInert(t *testing.T) {
	t.Parallel()

	for _, state := range dashboardBindingStates(t) {
		for _, binding := range dashboardBindings() {
			if binding.Gate != commands.GateChecked || binding.Binds(keyEnter) {
				continue
			}
			candidate, ok := dashboardCommand(binding.Command)
			if !ok {
				continue
			}
			ctx := dashboardBindingContext(state.m)
			if candidate.IsVisible(state.m, ctx) && candidate.AvailabilityFor(state.m, ctx).Available {
				continue
			}
			t.Run(state.name+"/"+binding.Key(), func(t *testing.T) {
				updated, cmd := state.m.Update(dashboardKeyPress(binding.Key()))
				out := updated.(Model)
				if len(out.toasts) != 0 {
					t.Errorf("refused key %q raised toasts %+v", binding.Key(), out.toasts)
				}
				if cmd != nil {
					t.Errorf("refused key %q issued a command", binding.Key())
				}
				if out.mode != ModeList {
					t.Errorf("refused key %q moved to mode %v", binding.Key(), out.mode)
				}
			})
		}
	}
}

// TestLockedRowRefusesThroughTheActionsOverlay is the lock claim restated on the
// surface that now owns it. The destructive three have no dashboard key, so the
// question is no longer "does the key say so" but "does the row the operator is
// choosing from say so" — and it must say so with the lock named.
func TestLockedRowRefusesThroughTheActionsOverlay(t *testing.T) {
	t.Parallel()

	locked := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 3, WindowID: 13, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt", Locked: true,
	})
	ctx := dashboardBindingContext(locked)
	for _, id := range []commands.ID{commands.RestartSession, commands.CloseSession, commands.OverrideProfile} {
		t.Run(string(id), func(t *testing.T) {
			candidate, ok := dashboardCommand(id)
			if !ok {
				t.Fatalf("%s left the catalog; a retired key must not retire its command", id)
			}
			if dashboardBindings().Display(id) != "" {
				t.Errorf("%s still advertises a dashboard key", id)
			}
			availability := candidate.AvailabilityFor(locked, ctx)
			if availability.Available {
				t.Fatalf("%s is available on a locked row", id)
			}
			if availability.Reason != commands.ReasonLocked {
				t.Errorf("%s refused with %q, want the lock named", id, availability.Reason)
			}
		})
	}
}

// TestRestartStillConfirmsFromThePalette pins the confirmation half of the
// review item across the move. Restart lost its key, not its confirmation: a
// command reached by name must still stop at the prompt.
//
// What the prompt is now conditional on is the operator's own preference rather
// than the surface the command was reached from, so the preference is set here
// instead of assumed.
func TestRestartStillConfirmsFromThePalette(t *testing.T) {
	t.Parallel()

	m := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 7, WindowID: 17, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})
	m.cfg.Defaults.ConfirmDestructive = true
	// A stale return mode from an overlay raised somewhere else must not
	// survive into this confirmation: answering it has to come back to the
	// dashboard the command was run from.
	m.confirmReturnMode = ModeWorktrees

	out, _ := runDashboardCommand(t, m, commands.RestartSession)
	if out.mode != ModeConfirm {
		t.Fatalf("expected ModeConfirm, got %v", out.mode)
	}
	if out.confirmAction != "restart" {
		t.Errorf("confirmAction = %q, want restart", out.confirmAction)
	}
	if out.confirmConsequence != wantRestartConsequence {
		t.Errorf("confirmConsequence = %q, want the restart wording", out.confirmConsequence)
	}
	if out.confirmReturnMode != ModeList {
		t.Errorf("confirmReturnMode = %v, want ModeList", out.confirmReturnMode)
	}
	if out.targetSession.TabID != 7 {
		t.Errorf("targetSession = %d, want the row under the cursor", out.targetSession.TabID)
	}
}

// TestProfileOverlaysReturnToTheDashboard is the overlay-return-context review
// item for the two config-picker commands, which is where a wrong answer strands
// the operator in a mode they never opened. Both are palette-only now, and the
// palette is raised from the dashboard, so the answer must still be ModeList.
func TestProfileOverlaysReturnToTheDashboard(t *testing.T) {
	t.Parallel()

	for _, id := range []commands.ID{commands.OverrideProfile, commands.LaunchAnother} {
		t.Run(string(id), func(t *testing.T) {
			m := withListRows(testModelWithSessions(), session.RunningSession{
				TabID: 8, WindowID: 18, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
			})
			m.configPickerReturnMode = ModeWorktrees

			out, _ := runDashboardCommand(t, m, id)
			if out.mode != ModeConfigPicker {
				t.Fatalf("expected ModeConfigPicker, got %v", out.mode)
			}
			if out.configPickerReturnMode != ModeList {
				t.Errorf("configPickerReturnMode = %v, want ModeList", out.configPickerReturnMode)
			}
			if out.configPickerProjectIdx != -1 {
				t.Errorf("configPickerProjectIdx = %d, want -1 for a dashboard-raised picker", out.configPickerProjectIdx)
			}
			if out.targetSession.TabID != 8 {
				t.Errorf("targetSession = %d, want the row under the cursor", out.targetSession.TabID)
			}
		})
	}
}

// TestFamilySummaryRefusesEverySessionBinding is the family-summary review
// item. A summary row stands for several sessions, so no session command may
// take it as a target — and the refusal comes from the captured context being
// empty rather than from a check each binding remembers to perform.
func TestFamilySummaryRefusesEverySessionBinding(t *testing.T) {
	t.Parallel()

	m := testModelWithSessions()
	m.listView = dashboard.ViewProjects
	m = withListRows(m,
		session.RunningSession{TabID: 1, WindowID: 11, Base: "api", Account: "work", Directory: "/repo/api", State: "bolt", FamilyKey: "git:/repo", FamilyLabel: "monorepo"},
		session.RunningSession{TabID: 2, WindowID: 12, Base: "web", Account: "work", Directory: "/repo/web", State: "bolt", FamilyKey: "git:/repo", FamilyLabel: "monorepo"},
	)
	m.cursor = 0
	if !m.summarySelected() {
		t.Fatalf("fixture does not put the cursor on a family summary")
	}
	if ctx := captureCommandContext(m); ctx.HasTarget {
		t.Fatalf("a family summary produced a command target")
	}

	// Every session command, not only the bound ones. Enter is the last session
	// binding left, and it never reaches the table on a summary, so iterating the
	// table alone would make this vacuous. The palette is where the rest are
	// reached from now, and the same captured context gates both.
	for _, candidate := range commandCatalog() {
		if candidate.Group != commands.GroupSession {
			continue
		}
		t.Run(string(candidate.ID), func(t *testing.T) {
			if candidate.AvailabilityFor(m, captureCommandContext(m)).Available {
				t.Errorf("%s is available with the cursor on a family summary", candidate.ID)
			}
			if key := dashboardBindings().Display(candidate.ID); key != "" && key != keyEnter {
				updated, cmd := m.Update(dashboardKeyPress(key))
				out := updated.(Model)
				if out.targetSession.TabID != 0 {
					t.Errorf("%s captured %d as a target from a summary row", candidate.ID, out.targetSession.TabID)
				}
				if out.mode != ModeList {
					t.Errorf("%s left the dashboard for %v from a summary row", candidate.ID, out.mode)
				}
				if cmd != nil {
					t.Errorf("%s issued a command from a summary row", candidate.ID)
				}
			}
		})
	}
}

// TestEnterFoldsASummaryBeforeReachingTheTable pins the pre-branch that keeps
// the previous test honest: enter is bound to FocusSession, but on a summary it
// never gets there.
func TestEnterFoldsASummaryBeforeReachingTheTable(t *testing.T) {
	t.Parallel()

	m := testModelWithSessions()
	m.listView = dashboard.ViewProjects
	m = withListRows(m,
		session.RunningSession{TabID: 1, WindowID: 11, Base: "api", Account: "work", Directory: "/repo/api", State: "bolt", FamilyKey: "git:/repo", FamilyLabel: "monorepo"},
		session.RunningSession{TabID: 2, WindowID: 12, Base: "web", Account: "work", Directory: "/repo/web", State: "bolt", FamilyKey: "git:/repo", FamilyLabel: "monorepo"},
	)
	m.cursor = 0
	if !m.summarySelected() {
		t.Fatalf("fixture does not put the cursor on a family summary")
	}
	before := m.listItemCount()
	updated, _ := m.Update(dashboardKeyPress(keyEnter))
	if got := updated.(Model).listItemCount(); got == before {
		t.Errorf("enter did not fold the family: item count stayed at %d", got)
	}
}

// TestNoDashboardKeyIsSharedIsTheDeclarationOrderInvariant replaced
// TestSharedKeyDismissesTheBannerFirst. Declaration order in the table used to
