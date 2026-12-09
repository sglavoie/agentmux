// Package sessionactions declares what a session action IS: the actions a
// dashboard row offers, each with its stable commands.ID identity, what it is
// called and what it explains about itself, which immediate key (mnemonic) the
// per-row menu answers it with, which band of the menu it sits in, and the
// availability rule that decides whether the row captured for it can run it
// right now.
//
// It is one declaration read by three surfaces: the per-row actions overlay,
// the command palette, and the F2 live session overview's own menu. The first
// two each used to state the same twelve actions in full, in their own file,
// with their own availability rule. Two spellings of one fact is what this
// package removes: an entry added to one surface and forgotten in the other was
// a silent divergence, and an availability rule corrected in one was a bug left
// standing in the other. The overview never had a table of its own — it was
// built against this one, which is why a third surface cost no third rule.
//
// What stays with each host is what a choice DOES. The menu keeps its runners
// and the palette keeps its executors, both keyed by the identity declared
// here, because an effect closes over the host model and this package names no
// host model at all: availability reads an Env value and a captured Target
// rather than a Bubble Tea model, which is what lets the dashboard, the palette,
// and the live session overview consume the same definitions without this
// package importing any of them.
//
// Two facts that look like they belong here deliberately do not. The dashboard's
// own key table is a separate declaration (the root's dashboardBindings), so
// Mnemonic is the key the per-row MENU answers and nothing else — an action with
// no mnemonic may still carry a dashboard shortcut. And the palette's title,
// description, and aliases are kept beside the menu's label and description
// rather than merged into one spelling: the two surfaces word themselves
// differently today, and one declaration per action is the duplication worth
// removing, not one wording per action. Keeping both wordings side by side in
// one declaration is the point: the surfaces are allowed to read differently,
// but they must not be allowed to disagree about which actions exist or when
// each one is permitted, which is what two tables of rules had let them do.
//
// The package also owns the captured Target and the Result contract. A Target
// is a row snapshot from which tab and window identity are read rather than
// stored beside it, so an action cannot be retargeted by a topology refresh
// between selection and dispatch. A Result carries the action identity, the
// request identity, and an Outcome that keeps a refusal distinct from a
// failure.
//
// Two presentation answers live here for the same reason the wordings do. The
// menu's initial selection is declared (InitialSelection) rather than left as
// index zero, so opening the menu and pressing enter does what pressing enter
// on the row did before there was a menu. And the destructive confirmation's
// rendering (prompt.go) is here rather than in the root, because the prompt is
// the wording an action already decided: the host passes the ConfirmPrompt the
// controller produced and a subject, and gets back a box. Its consequence
// sentence is WRAPPED, never truncated — half a sentence about what saying yes
// destroys is a different warning rather than a shorter one, and the operator
// answers y or n to whichever one they read.
//
// It imports neither the root tui package nor any surface above it, so the
// dependency direction stays tui → tui/sessionactions → tui/commands →
// tui/dashboard. A definition the root has no implementation for is dropped
// rather than rendered, and the root's TestOverlayOffersEveryMenuDefinition
// and TestPaletteOffersEverySessionDefinition are what report it.
package sessionactions

import (
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/tui/commands"
	"github.com/sglavoie/agentmux/tui/dashboard"
)

// PaletteGroup is the command-palette group every session action is filed
// under. It is stated once rather than per definition because the grouping a
// session action varies by is MenuGroup; its palette group is the same for all
// of them, and a per-entry field would be a fact to keep in agreement instead
// of one to read.
const PaletteGroup = commands.GroupSession

// MenuGroup is the band a per-row menu entry sits in. The bands separate what
// opens something from what changes a session's status and from what ends or
// replaces the harness process, so a destructive entry is never adjacent to the
// one an operator reaches for by reflex.
type MenuGroup int

const (
	// MenuGroupNone is the band of an action the per-row menu does not offer at
	// all. It is the zero value, so a definition that forgets to declare a band
	// stays out of the menu rather than landing in the first one.
	MenuGroupNone MenuGroup = iota
	// MenuGroupOpen opens, inspects, or copies: nothing it does is felt by the
	// harness process.
	MenuGroupOpen
	// MenuGroupStatus changes what the session reports or suppresses — its
	// badge, its lock, its notifications — and nothing else.
	MenuGroupStatus
	// MenuGroupLifecycle ends or replaces the harness process.
	MenuGroupLifecycle
)

func (g MenuGroup) String() string {
	switch g {
	case MenuGroupOpen:
		return "Open"
	case MenuGroupStatus:
		return "Status"
	case MenuGroupLifecycle:
		return "Lifecycle"
	default:
		return ""
	}
}

// Mnemonic is the immediate key the per-row menu answers an action with. Key is
// the literal key-message spelling a handler compares against; Display is what
// the menu prints for it, which differs wherever the spelling is not a glyph an
// operator would recognize on a key cap.
//
// Exactly one mnemonic is also the key that runs whatever is SELECTED:
// commands.MenuExecuteKey, which focus-session declares. The two readings agree
// where it matters, because focus-session is the entry the menu opens on — enter
// on an untouched menu focuses the session, as it did before the menu had a
// cursor — and the selection layer takes the key first, so moving the cursor and
// pressing enter runs the entry under it rather than focusing. The menu does not
// PRINT that mnemonic beside its entry (see Action.ImmediateKey): a key whose
// meaning depends on where the cursor is, drawn against one row, would be a
// claim that stops being true as soon as the operator moves.
type Mnemonic struct {
	Display string
	Key     string
}

// Bound reports whether the menu answers any key for this action.
func (m Mnemonic) Bound() bool { return m.Key != "" }

// Env is the live dashboard state an availability rule reads. It is a value
// rather than a host model, which is what keeps this package free of both
// hosts: each one projects its own state onto an Env at the moment it asks.
//
// The zero Env is meaningful: no configuration, no recorded activity, and no
// idle threshold, which is the reading a host that has not loaded anything yet
// should get.
type Env struct {
	Config        *config.Config
	LastActivity  map[int]time.Time
	IdleThreshold time.Duration
}

// Definition is everything both surfaces need to know about one session action
// except what it does.
type Definition struct {
	// ID is the stable identity every surface, binding, and test names the
	// action by. It is deliberately independent of every label below so a copy
	// edit cannot move a selection or break a dispatch.
	ID commands.ID

	// MenuGroup is the band the per-row menu files this action under, or
	// MenuGroupNone for an action the menu does not offer.
	MenuGroup MenuGroup
	// Mnemonic is the menu's immediate key. It is bound exactly when the action
	// is in the menu.
	Mnemonic Mnemonic
	// MenuLabel and MenuDescription are the menu's own wording: a short label
	// beside the key, and one line explaining what running it would do.
	MenuLabel       string
	MenuDescription string

	// PaletteTitle is a function rather than a string because two actions read
	// their own target to name themselves — a locked row offers Unlock, a muted
	// row offers Unmute — and a title that could not see the target would have
	// to name both directions at once.
	PaletteTitle func(Target) string
	// PaletteDescription and PaletteAliases are the palette's wording and its
	// extra search terms.
	PaletteDescription string
	PaletteAliases     []string

	// Availability answers whether the captured target can run this action now,
	// and when it cannot, why. Both surfaces read the same verdict; what they do
	// with the reason is theirs — the palette prints it beside a dimmed row.
	Availability func(Env, Target) commands.Availability
}

// InMenu reports whether the per-row actions menu offers this action.
func (d Definition) InMenu() bool { return d.MenuGroup != MenuGroupNone }

// AvailabilityFor is the safe way to ask: a definition with no rule is
// available, so a new action is offered rather than silently dimmed.
func (d Definition) AvailabilityFor(env Env, target Target) commands.Availability {
	if d.Availability == nil {
		return commands.Available()
	}
	return d.Availability(env, target)
}

// Title is the safe way to read the palette title of a definition that declares
// none.
func (d Definition) Title(target Target) string {
	if d.PaletteTitle == nil {
		return ""
	}
	return d.PaletteTitle(target)
}

// static is the constant-label form of Definition.PaletteTitle.
func static(title string) func(Target) string {
	return func(Target) string { return title }
}

// requiresSession is the gate every session action shares: without a captured
// row there is nothing to act on.
func requiresSession(_ Env, target Target) commands.Availability {
	return commands.SessionAvailability(target.Context())
}

// requiresUnlocked additionally refuses a locked row, which is the guard close,
// restart, and profile override share.
func requiresUnlocked(_ Env, target Target) commands.Availability {
	return commands.UnlockedSessionAvailability(target.Context())
}

// requiresActive refuses to page the scrollback of a row that is not running a
// harness turn.
func requiresActive(_ Env, target Target) commands.Availability {
	return commands.PeekAvailability(target.Context())
}

// requiresConfiguredProject refuses the directory- and editor-opening actions
// for a live session with no configured project behind it.
func requiresConfiguredProject(env Env, target Target) commands.Availability {
	return commands.ConfiguredProjectAvailability(env.Config, target.Context())
}

// requiresSendable refuses a row that is not a live tmux session, and one
// whose agent-session-loop question is open.
func requiresSendable(_ Env, target Target) commands.Availability {
	return commands.SendAvailability(target.Context())
}

// requiresClearableStatus refuses a row whose badge is not the kind an operator
// can acknowledge away.
func requiresClearableStatus(env Env, target Target) commands.Availability {
	if availability := commands.SessionAvailability(target.Context()); !availability.Available {
		return availability
	}
	if dashboard.StateGroup(target.Session, env.LastActivity, env.IdleThreshold) != 0 {
		return commands.Unavailable(commands.ReasonStatusNotClear)
	}
	return commands.Available()
}
