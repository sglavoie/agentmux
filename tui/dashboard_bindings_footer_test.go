// Dashboard binding tests for footer fidelity, retired keys, and catalog coverage.

package tui

import (
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
)

// be a behavior — the deprecation banner claimed `d` while it was visible and
// yielded it to the detail pane once dismissed — and it is not one any more,
// because no key is claimed twice. That is worth a test rather than a comment:
// the dispatcher still loops over every claimant, so the property is enforced
// here rather than by the loop being impossible to enter twice.
func TestNoDashboardKeyIsSharedIsTheDeclarationOrderInvariant(t *testing.T) {
	t.Parallel()

	claimants := map[string][]commands.ID{}
	for _, binding := range dashboardBindings() {
		for _, key := range binding.Keys {
			claimants[key] = append(claimants[key], binding.Command)
		}
	}
	for key, ids := range claimants {
		if len(ids) > 1 {
			t.Errorf("key %q is claimed by %v; dispatch order is a behavior again", key, ids)
		}
	}
}

// TestDeprecationBannerIsDismissedByNameNotByAKey is the capability half of that
// retirement. The banner is not on the dashboard at all any more, and its
// dismissal is a palette command; what must not have happened is the command
// going with the key.
func TestDeprecationBannerIsDismissedByNameNotByAKey(t *testing.T) {
	t.Parallel()

	m := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 9, WindowID: 19, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})
	m.deprecations = []config.Deprecation{{Key: "accounts", Replacement: "profiles"}}

	if key := dashboardBindings().Display(commands.DismissDeprecation); key != "" {
		t.Errorf("the dismissal still advertises key %q", key)
	}
	out := pressDashboardCommand(t, m, commands.DismissDeprecation)
	if !out.deprecationDismissed {
		t.Error("running the dismissal by name did not dismiss the warning")
	}
	if out.mode != ModeList {
		t.Errorf("the dismissal left mode %v", out.mode)
	}
}

// TestBindingsShareOneCapturedTarget is the captured-target review item: a
// keypress is gated and executed against one snapshot, so it cannot be checked
// against one row and run against another.
func TestProjectSwitcherIsNotADashboardBindingState(t *testing.T) {
	t.Parallel()

	m := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 1, WindowID: 11, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})
	if ctx := dashboardBindingContext(m); !ctx.HasTarget || ctx.Target.TabID != 1 {
		t.Fatalf("binding context = %+v", ctx)
	}
	updated, _ := m.openProjectSwitcher()
	open := updated.(Model)
	if open.mode != ModeProjectSwitcher {
		t.Fatalf("open left mode %v", open.mode)
	}
	// The dashboard keymap is not consulted in this mode: the key handler
	// dispatches on the mode before it reaches the binding table. The keys named
	// here are surviving dashboard bindings that the switcher declares nothing
	// for, so an answer could only have come from the binding table. The other
	// five — `enter`, `/`, `esc`, `p`, `q` — are the switcher's own keys, and
	// pressing them here would prove nothing about the guard.
	for _, key := range []string{keyL, keyInspector, keyQuestion} {
		after := pressKey(open, key)
		if after.mode != ModeProjectSwitcher || after.targetSession.TabID != 0 {
			t.Errorf("%q reached a dashboard binding: mode=%v target=%d", key, after.mode, after.targetSession.TabID)
		}
	}
}

// TestFooterDimsWhatTheCursorCannotDo is the footer half of "preservation of
// locks", restated for a footer that no longer draws a destructive key. The row
// band is one entry now — `a actions` — and the claim it carries is the same
// one: the footer says what the cursor can reach before the operator commits to
// the keystroke, and the overlay behind it is where a locked row's refusal is
// drawn.
func TestFooterDimsWhatTheCursorCannotDo(t *testing.T) {
	t.Parallel()

	locked := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 3, WindowID: 13, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt", Locked: true,
	})
	empty := testModelWithSessions()

	byKey := map[string]footerEntry{}
	for _, e := range listFooterBindings() {
		byKey[e.key] = e
	}
	actions, ok := byKey["a"]
	if !ok {
		t.Fatal("the footer no longer declares the actions overlay")
	}
	// A locked row is still a row: the overlay opens and refuses inside itself,
	// which is what TestLockedRowRefusesThroughTheActionsOverlay asserts.
	if !actions.availFn(locked) {
		t.Error("footer dims `a` on a locked row; the overlay is where the lock is answered")
	}
	if actions.availFn(empty) {
		t.Error("footer draws `a` live with no row under the cursor")
	}
	for _, e := range listFooterBindings() {
		for _, retired := range []string{keyR, keyC, keyClose, keyE, keyClearStatus, keyLock, keyM} {
			if e.key == retired {
				t.Errorf("footer still declares the retired key %q (%s)", e.key, e.label)
			}
		}
	}
}

// TestFooterKeysAreTheKeysThatDispatch closes the loop the derivation exists
// for: a footer entry backed by a command names the key that actually runs it.
func TestFooterKeysAreTheKeysThatDispatch(t *testing.T) {
	t.Parallel()

	bindings := dashboardBindings()
	declared := map[string]bool{}
	for _, binding := range bindings {
		declared[binding.Key()] = true
	}
	// The footer also draws four things that are not commands: cursor movement,
	// needs-you navigation, the actions overlay, the command palette, and the
	// pane switch. Those name keys the table does not, and they are listed here
	// so a command key that quietly stops being bound cannot hide among them.
	nonCommand := map[string]bool{
		"j/k": true, "n/N": true, "a": true, ":": true, "tab": true,
	}
	for _, e := range listFooterBindings() {
		if nonCommand[e.key] {
			continue
		}
		if !declared[e.key] {
			t.Errorf("footer draws %q (%s), which the binding table does not dispatch", e.key, e.label)
		}
	}
}

// retiredDashboardKeys is every spelling the old dashboard answered and the new
// one does not, taken from `docs/dashboard-keymap-inventory.md`. It is written
// out rather than derived, because deriving it from the binding table would
// make it say only "keys that are not bound", which is true of every key on the
// keyboard and proves nothing about the ones that used to be.
//
// The list is the union of both inventory tables: the command-backed keys whose
// capability moved to the actions overlay or the palette, and the
// cursor/structure keys whose capability moved to another key. Navigation
// aliases g/G and Ctrl+D/U have since returned across the focused panes.
var retiredDashboardKeys = []string{
	// Session actions, now entries in the `a` overlay.
	"e", "r", "c", "C", "x", "X", "o", "O", "y", "L", "m",
	// Surfaces, now palette entries. `u` is not among them: undo came back to
	// the dashboard because the affordance it reaches lasts thirty seconds, which
	// is not long enough to open a palette and type a command name. It keeps its
	// palette entry too — the key is the fast route, not the only one.
	"P", "W", "A", "T", "d", "v", "R", "f", "b",
	// Cursor and structure keys with a successor spelling.
	"left", "right",
	// The bracket chords and their focus-on-arrival variants.
	"]", "[", "}", "{",
	// Chip focus and removal, now editing inside `/`.
	"backspace", "1", "2", "3", "4", "5", "6", "7", "8", "9",
	// The second spelling of focus and of fold.
	keySpace,
}

// TestEveryRetiredDashboardKeyIsInertAtTheList is the migration's closing
// assertion, and the one the per-family retirement tests cannot make between
// them: pressing any retired spelling at the list does nothing observable at
// all — no mode change, no overlay, no command, no filter edit, no view flip,
// no toast.
//
// Inertness is measured against the untouched model rather than against a list
// of things that must not happen, so a key that starts doing something new
// fails here even if nobody thought to check for that particular effect.
// bindingOutcome is deliberately wider than any one command touches, which is
// what makes the comparison worth more than its individual fields.
//
// Every state in dashboardBindingStates is swept, because several of these keys
// were guarded rather than unconditional in the old keymap: a key that only
// fired on a locked row, an unconfigured project, or a visible banner would
// look inert in the one state a narrower test happened to pick.
func TestEveryRetiredDashboardKeyIsInertAtTheList(t *testing.T) {
	t.Parallel()

	bound := map[string]bool{}
	for _, binding := range dashboardBindings() {
		for _, key := range binding.Keys {
			bound[key] = true
		}
	}

	for _, key := range retiredDashboardKeys {
		if bound[key] {
			t.Errorf("%q is listed as retired but the binding table still declares it", key)
		}
	}

	for _, tc := range dashboardBindingStates(t) {
		for _, key := range retiredDashboardKeys {
			t.Run(tc.name+"/"+key, func(t *testing.T) {
				before := observeBinding(tc.m, nil)
				after := runViaKey(tc.m, key)
				if after != before {
					t.Errorf("retired %q is still live:\n  before: %+v\n  after:  %+v", key, before, after)
				}
			})
		}
	}
}

// TestEveryCatalogCommandIsAvailableSomewhere is the "no unavailable commands"
// review item stated as a test. Retiring a direct key moved every one of these
// capabilities behind the palette, which makes the palette the only way some of
// them can be reached: a command that is visible-but-never-available there is
// not a dimmed row the operator can reason about, it is a capability that left
// the build without anybody noticing.
//
// Availability is per state, so the claim is existential rather than universal:
// each command must pass its gates in at least one of the states swept here. A
// command that fails is either genuinely unreachable, or gated on a state this
// list does not build — and the fix for the second is to build that state here,
// which keeps the list an inventory of what the gates actually depend on.
func TestEveryCatalogCommandIsAvailableSomewhere(t *testing.T) {
	t.Parallel()

	states := dashboardBindingStates(t)

	// Two gates need a state the binding sweep has no reason to build: an undo
	// entry that has not expired, and the Projects projection.
	closed := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 7, WindowID: 17, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})
	closed.now = func() time.Time { return undoTestNow }
	closed.recovery = recoveryWith(undoTestNow, "api")
	closed.reviewUndo = "test-annotation"
	states = append(states, struct {
		name string
		m    Model
	}{"pending undo", closed})

	projects := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 8, WindowID: 18, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})
	projects.listView = dashboard.ViewProjects
	states = append(states, struct {
		name string
		m    Model
	}{"projects view", projects})

	// A third: sending needs a row that runs in tmux, where there is a pane to
	// write to with nothing attached.
	states = append(states, struct {
		name string
		m    Model
	}{"tmux session", withListRows(testModelWithSessions(), tmuxTestRow("bolt"))})

	for _, candidate := range commandCatalog() {
		t.Run(string(candidate.ID), func(t *testing.T) {
			for _, tc := range states {
				ctx := captureCommandContext(tc.m)
				if candidate.IsVisible(tc.m, ctx) && candidate.AvailabilityFor(tc.m, ctx).Available {
					return
				}
			}
			t.Errorf("%s is visible or available in none of the %d swept states, so nothing can run it", candidate.ID, len(states))
		})
	}
}

// TestEveryFinalDashboardBindingDispatches is the positive half of the same
// claim. Non-dispatch is only half a keymap: a table whose keys were all inert
// would pass the sweep above perfectly.
//
// It asserts reachability rather than effect — that the key is claimed by the
// dispatcher at all — because what each binding does is already pinned, per
// state and against the palette, by TestDirectKeyAndPaletteAgree and
// TestUncheckedBindingsRunTheirCommandRegardless.
func TestEveryFinalDashboardBindingDispatches(t *testing.T) {
	t.Parallel()

	// A row under the cursor, so the checked bindings' gates can pass.
	m := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 1, WindowID: 11, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})

	for _, binding := range dashboardBindings() {
		for _, key := range binding.Keys {
			t.Run(string(binding.Command)+"/"+key, func(t *testing.T) {
				if _, _, claimed := m.dispatchDashboardBinding(key); !claimed {
					t.Fatalf("%q (%s) was not claimed by the dispatcher", key, binding.Command)
				}
			})
		}
	}
}

// TestInspectorKeyMatchesThePaletteFromEitherPath is the latent divergence the
// shared body closed: the direct key and the palette entry used to reconcile
// different state after toggling the pane, so the same command left two
// different models depending on how it was reached.
func TestInspectorKeyMatchesThePaletteFromEitherPath(t *testing.T) {
	t.Parallel()

	base := withListRows(testModelWithSessions(), session.RunningSession{
		TabID: 1, WindowID: 11, Base: "api", Account: "work", Directory: "/home/user/api", State: "bolt",
	})
	base.width, base.height = 200, 60
	base.cfg.Defaults.Preview = config.PreviewConfig{MinCols: 80, MinRows: 20, Ratio: 0.4, RefreshMs: 500, Direction: "vertical"}
	base.listView = dashboard.ViewUrgency

	// Both directions, because the two halves of the toggle touch different
	// state: hiding releases the read target, showing re-acquires it and takes
	// the focus.
	for _, name := range []string{"hide", "show"} {
		viaKey := runViaKey(base, keyInspector)
		viaPalette := runViaPalette(base, commands.ToggleInspector)
		if viaKey != viaPalette {
			t.Errorf("inspector %s diverges:\n  key:     %+v\n  palette: %+v", name, viaKey, viaPalette)
		}
		base.inspectorDisplay = inspectorHidden
	}
}
