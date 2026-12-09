package sessionactions

import (
	"sort"

	"github.com/sglavoie/agentmux/tui/commands"
)

// Definitions returns every session action in PALETTE order: the first twelve
// are the ones the per-row menu also offers, the rest are palette-only.
//
// This is not menu order. The menu bands its entries, and MenuDefinitions
// derives that order from MenuGroup rather than reading a second list, so the
// band an action declares and the position it appears at cannot disagree.
//
// A fresh slice is returned per call, and every closure in it reads only its
// arguments, so this package holds no state two surfaces could race over.
func Definitions() []Definition {
	return []Definition{
		{
			ID:                 commands.FocusSession,
			MenuGroup:          MenuGroupOpen,
			Mnemonic:           Mnemonic{Display: "⏎", Key: "enter"},
			MenuLabel:          "Open session",
			MenuDescription:    "show the selected tmux session here",
			PaletteTitle:       static("Focus Selected Session"),
			PaletteDescription: "Show the selected tmux session here.",
			PaletteAliases:     []string{"jump", "tab"},
			Availability:       requiresSession,
		},
		{
			ID:                 commands.PeekScrollback,
			MenuGroup:          MenuGroupOpen,
			Mnemonic:           Mnemonic{Display: "e", Key: "e"},
			MenuLabel:          "Peek scrollback",
			MenuDescription:    "open the session's scrollback in an overlay pager",
			PaletteTitle:       static("Peek Scrollback"),
			PaletteDescription: "Open the active session's scrollback in an overlay pager.",
			PaletteAliases:     []string{"pager", "scrollback"},
			Availability:       requiresActive,
		},
		{
			ID:                 commands.RestartSession,
			MenuGroup:          MenuGroupLifecycle,
			Mnemonic:           Mnemonic{Display: "r", Key: "r"},
			MenuLabel:          "Restart",
			MenuDescription:    "end and relaunch the session",
			PaletteTitle:       static("Restart Session"),
			PaletteDescription: "End and relaunch the selected session; follows the confirmation preference.",
			PaletteAliases:     []string{"relaunch"},
			Availability:       requiresUnlocked,
		},
		{
			ID:                 commands.OverrideProfile,
			MenuGroup:          MenuGroupLifecycle,
			Mnemonic:           Mnemonic{Display: "c", Key: "c"},
			MenuLabel:          "Restart with another profile",
			MenuDescription:    "restart under a different harness profile",
			PaletteTitle:       static("Override Profile"),
			PaletteDescription: "Restart the selected session under a different harness profile.",
			PaletteAliases:     []string{"account", "profile"},
			Availability:       requiresUnlocked,
		},
		{
			ID:                 commands.LaunchAnother,
			MenuGroup:          MenuGroupOpen,
			Mnemonic:           Mnemonic{Display: "C", Key: "C"},
			MenuLabel:          "Launch another session",
			MenuDescription:    "pick a profile and launch another session from this row",
			PaletteTitle:       static("Launch Another Session"),
			PaletteDescription: "Pick a profile and launch another session from the selected project.",
			PaletteAliases:     []string{"duplicate", "new"},
			Availability:       requiresSession,
		},
		{
			ID:                 commands.ClearStatusIcon,
			MenuGroup:          MenuGroupStatus,
			Mnemonic:           Mnemonic{Display: "x", Key: "x"},
			MenuLabel:          "Clear status",
			MenuDescription:    "drop the attention/key/stop badge on the tab title",
			PaletteTitle:       static("Clear Status Icon"),
			PaletteDescription: "Drop the attention, key, or stop badge from the selected tab.",
			PaletteAliases:     []string{"attention", "badge", "icon"},
			Availability:       requiresClearableStatus,
		},
		{
			ID:                 commands.MarkActiveIcon,
			MenuGroup:          MenuGroupStatus,
			Mnemonic:           Mnemonic{Display: "b", Key: "b"},
			MenuLabel:          "Mark active",
			MenuDescription:    "show ⚡ on the tab until its next real event",
			PaletteTitle:       static("Mark Session Active"),
			PaletteDescription: "Show the selected tab as working (⚡) until its next real hook event.",
			PaletteAliases:     []string{"bolt", "busy", "working"},
			Availability:       requiresSession,
		},
		{
			ID:                 commands.CloseSession,
			MenuGroup:          MenuGroupLifecycle,
			Mnemonic:           Mnemonic{Display: "X", Key: "X"},
			MenuLabel:          "End session",
			MenuDescription:    "exit the harness process; transcript persists",
			PaletteTitle:       static("End Session"),
			PaletteDescription: "Exit the harness process while preserving its transcript.",
			PaletteAliases:     []string{"close", "exit", "kill"},
			Availability:       requiresUnlocked,
		},
		{
			ID:                 commands.OpenDirectoryID,
			MenuGroup:          MenuGroupOpen,
			Mnemonic:           Mnemonic{Display: "o", Key: "o"},
			MenuLabel:          "Open shell",
			MenuDescription:    "spawn a plain shell tab at the session's directory",
			PaletteTitle:       static("Open Directory in Shell"),
			PaletteDescription: "Open a plain shell tab in the selected project's directory.",
			PaletteAliases:     []string{"directory", "shell", "terminal"},
			Availability:       requiresConfiguredProject,
		},
		{
			ID:                 commands.OpenEditorID,
			MenuGroup:          MenuGroupOpen,
			Mnemonic:           Mnemonic{Display: "O", Key: "O"},
			MenuLabel:          "Open editor",
			MenuDescription:    "open the project directory in $VISUAL/$EDITOR (or defaults.editor)",
			PaletteTitle:       static("Open in Editor"),
			PaletteDescription: "Open the selected project in the configured editor.",
			PaletteAliases:     []string{"directory", "edit"},
			Availability:       requiresConfiguredProject,
		},
		{
			ID:                 commands.CopyTitleID,
			MenuGroup:          MenuGroupOpen,
			Mnemonic:           Mnemonic{Display: "y", Key: "y"},
			MenuLabel:          "Copy title",
			MenuDescription:    "copy the session title to the system clipboard",
			PaletteTitle:       static("Copy Session Title"),
			PaletteDescription: "Copy the selected session's display title to the clipboard.",
			PaletteAliases:     []string{"clipboard", "yank"},
			Availability:       requiresSession,
		},
		{
			ID:              commands.ToggleLockID,
			MenuGroup:       MenuGroupStatus,
			Mnemonic:        Mnemonic{Display: "L", Key: "L"},
			MenuLabel:       "Lock/Unlock",
			MenuDescription: "toggle session lock (prevents end/restart/override)",
			PaletteTitle: func(target Target) string {
				if target.HasSession && target.Session.Locked {
					return "Unlock Session"
				}
				return "Lock Session"
			},
			PaletteDescription: "Toggle protection from ending, restart, and profile override.",
			PaletteAliases:     []string{"protect", "unlock", "close"},
			Availability:       requiresSession,
		},
		{
			ID:              commands.ToggleMuteID,
			MenuGroup:       MenuGroupStatus,
			Mnemonic:        Mnemonic{Display: "m", Key: "m"},
			MenuLabel:       "Mute/Unmute",
			MenuDescription: "toggle session mute (suppresses macOS notifications)",
			PaletteTitle: func(target Target) string {
				if target.HasSession && target.Session.Muted {
					return "Unmute Session"
				}
				return "Mute Session"
			},
			PaletteDescription: "Toggle macOS notifications for the selected session.",
			PaletteAliases:     []string{"notifications", "unmute"},
			Availability:       requiresSession,
		},

		// Palette-only from here down. Pin acts on the row, but the menu
		// already fills an 80x24 terminal; the rest each open a surface of
		// their own rather than acting on the row, which is why the per-row
		// menu — a list an operator runs one entry from and closes — does not
		// carry them.
		{
			ID: commands.TogglePinID,
			PaletteTitle: func(target Target) string {
				if target.HasSession && target.Session.Starred {
					return "Unpin Session"
				}
				return "Pin Session"
			},
			PaletteDescription: "Pin the selected session above every other, here and in the workspace.",
			PaletteAliases:     []string{"star", "top", "unpin"},
			Availability:       requiresSession,
		},
		{
			ID:                 commands.SendToSession,
			PaletteTitle:       static("Send to Session"),
			PaletteDescription: "Answer the prompt a tmux session is showing, or type its next prompt, without attaching.",
			PaletteAliases:     []string{"answer", "keys", "prompt", "reply", "type"},
			Availability:       requiresSendable,
		},
		{
			ID:                 commands.SearchProject,
			PaletteTitle:       static("Search This Project's Past Sessions"),
			PaletteDescription: "Search transcript history filtered to the selected project.",
			PaletteAliases:     []string{"history", "project", "transcripts"},
			Availability:       requiresSession,
		},
		{
			ID:                 commands.ShowDetails,
			PaletteTitle:       static("Show Session Details"),
			PaletteDescription: "Open the selected session's hook event log.",
			PaletteAliases:     []string{"events", "hooks"},
			Availability:       requiresSession,
		},
		{
			ID:                 commands.ShowTimeline,
			PaletteTitle:       static("Show Session Timeline"),
			PaletteDescription: "Open the selected session's events grouped into timeline phases.",
			PaletteAliases:     []string{"events", "phases"},
			Availability:       requiresSession,
		},
	}
}

// MenuDefinitions returns the actions the per-row menu offers, in menu order:
// the Open band, then Status, then Lifecycle, and inside each band the order
// Definitions declares.
//
// The band order is derived by a STABLE sort over MenuGroup rather than written
// out as a second list. A hand-kept menu order would be a third place an action
// is named — after the definition and the runner table — and the one most likely
// to be forgotten, since a definition added without touching it lands wherever
// the palette happens to put it. Sorting means a new entry's band decides where
// it appears and nothing else has to be edited.
//
// Reading the bands in that order is also the safety argument for the menu:
// nothing in Open is felt by the harness process, so the entries an operator
// reaches for by reflex are never adjacent to the ones that end a session.
func MenuDefinitions() []Definition {
	all := Definitions()
	menu := make([]Definition, 0, len(all))
	for _, definition := range all {
		if definition.InMenu() {
			menu = append(menu, definition)
		}
	}
	sort.SliceStable(menu, func(i, j int) bool {
		return menu[i].MenuGroup < menu[j].MenuGroup
	})
	return menu
}

// InitialSelection is the entry a freshly opened menu selects.
//
// Focusing the session is both the most-run action on the list and the one that
// does the least, so a menu that opens on it is one an operator can dismiss with
// enter by reflex without consequence. It is also what enter did before the menu
// had a cursor at all, which is what makes the selectable menu a superset of the
// old dispatch rather than a change to it.
func InitialSelection() commands.ID { return commands.FocusSession }

// MenuIndexOf is the position an identity occupies in menu order, or 0 when the
// menu does not offer it. Zero is the harmless answer: it selects the first
// entry, which is InitialSelection, rather than an index no entry has.
func MenuIndexOf(id commands.ID) int {
	for i, definition := range MenuDefinitions() {
		if definition.ID == id {
			return i
		}
	}
	return 0
}

// Lookup resolves one definition by its identity.
func Lookup(id commands.ID) (Definition, bool) {
	for _, definition := range Definitions() {
		if definition.ID == id {
			return definition, true
		}
	}
	return Definition{}, false
}
