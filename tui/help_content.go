package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sglavoie/agentmux/internal/palette"
	"github.com/sglavoie/agentmux/tui/dashboard"
	"github.com/sglavoie/agentmux/tui/layout"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// helpActOnRowLines is the Act on row section, generated from the session
// action table (sessionactions.MenuDefinitions) so a mnemonic, label, or
// description edited there is what help says, in the order the menu shows it.
//
// The row commands have no dashboard letters of their own: they are reached
// through the actions menu and the palette, both of which draw each entry with
// its own availability. The keys inside the menu are its own mnemonics rather
// than dashboard bindings, which is why they read "a, then e" rather than "e".
// The menu is selectable as well as typeable, and both are listed because
// neither replaced the other: j/k and enter reach every entry without knowing
// a letter, and the letters run their entry from anywhere in the list. Enter is
// spelled twice — on the dashboard it opens the row, inside the menu it runs
// the selection — so each is scoped by the line it appears on.
func helpActOnRowLines() []string {
	var open sessionactions.Definition
	var mnemonics []string
	for _, def := range sessionactions.MenuDefinitions() {
		if def.Mnemonic.Key == keyEnter {
			open = def
			continue
		}
		mnemonics = append(mnemonics, fmt.Sprintf("  a, then %s %s — %s",
			def.Mnemonic.Display, strings.ToLower(def.MenuLabel), def.MenuDescription))
	}
	lines := []string{
		"  enter     " + helpOpenSessionText(open),
		"  F12       detach from an attached tmux session (it keeps running)",
		"  a         open the actions menu for the selected session",
		"  j/k ↑/↓   move the selection (in the menu)",
		"  enter     run the selected action (in the menu)",
	}
	lines = append(lines, mnemonics...)
	return append(lines,
		"  (restart, restart with another profile, and end session follow the confirmation preference)",
		"  (a locked row draws those three dimmed; a, then L unlocks it)",
		"  (a dimmed entry is still selectable; the menu says why it will not run)",
	)
}

// helpOpenSessionText is what Enter on a session row does, named as the menu
// names it: the key attaches the selected tmux session to this terminal.
func helpOpenSessionText(open sessionactions.Definition) string {
	label := "open session"
	if open.MenuLabel != "" {
		label = strings.ToLower(open.MenuLabel)
	}
	return label + " (attach tmux session)"
}

// helpFooterMoreLine is the dim footnote shown after the section list. It names
// the marker the capped footers append when their line budget omits a hint, and
// says where the omitted keys went. The marker is a live binding rather than a
// glyph: pressing `?` is what opens this overlay, so the footnote is describing
// the key that was already pressed to read it.
const helpFooterMoreLine = "  ? more    hidden footer keys are all listed above"

// helpPalette is one mode's footer palette tagged with the scope name the
// overlay uses to disambiguate keys the section's palettes label differently or
// declare in only one of the two modes.
type helpPalette struct {
	scope   string
	entries []footerEntry
}

// helpPaletteSections are the sections generated from the Past Sessions,
// Plans, and Worktrees footer palettes. The palettes are the single source of truth for those
// modes: narrow terminals drop their lowest-priority hints (nav keys first), so
// the overlay is the only place the complete keymap is always visible.
var helpPaletteSections = []struct {
	name     string
	palettes []helpPalette
}{
	{"Past Sessions", []helpPalette{
		{"list", sessionSearchFooterPalette},
		{"viewer", sessionViewFooterPalette},
	}},
	{"Plans", []helpPalette{
		{"list", planSearchFooterPalette},
		{"viewer", planViewFooterPalette},
	}},
	{"Worktrees", []helpPalette{
		{"browser", worktreesFooterPalette},
	}},
	{"Runs", []helpPalette{
		{"runs", aslRunsFooterPalette},
	}},
}

// helpDashboardSection generates the Dashboard keymap from the ModeList footer
// palette. The palette is the single source of truth for it, which is what makes
// this section the authority behind `? more`: the capped footer sheds its lower
// priority bands on a narrow terminal, and this is where the keys it shed are
// guaranteed to still be named.
//
// Only the palette's keybindings reach here. The position fragment and the state
// gloss compete for the same footer space but bind nothing, so listing them in a
// keymap would advertise two keys that do not exist.
func helpDashboardSection() []string {
	return helpPaletteLines([]helpPalette{{"dashboard", listFooterBindings()}})
}

// helpStateIconSection generates the icon→meaning reference from the same
// LegendStates and StateGloss the rows themselves paint from.
//
// This is where the dashboard's legend strip went. The strip was a reference
// rather than a status — it taught the icon column once and then stopped being
// read — but it spent a row above the list on every spacious frame forever, and
// it was suppressed on exactly the narrow and short terminals where an
// unfamiliar glyph is hardest to guess at. Generated here it costs no rows, is
// available at every size, and still cannot drift from what the list draws.
func helpStateIconSection() []string {
	var lines []string
	for _, state := range dashboard.LegendStates {
		gloss := dashboard.StateGloss(state)
		icon := palette.StateIcon(state)
		if gloss == "" || icon == "" {
			continue
		}
		lines = append(lines, "  "+layout.PadRight(layout.PadIconCell(icon), 10)+gloss)
	}
	return lines
}

// helpKeyMeaning pairs a palette scope with the label that palette declares for
// a key.
type helpKeyMeaning struct {
	scope string
	label string
}

// helpPaletteLines renders palette entries into helpSections' padded two-column
// layout, one line per key, ordered by the priority band of its first
// declaration so actions precede the guessable navigation keys.
func helpPaletteLines(palettes []helpPalette) []string {
	var keys []string
	first := make(map[string]footerEntry)
	meanings := make(map[string][]helpKeyMeaning)
	for _, palette := range palettes {
		for _, e := range palette.entries {
			if _, ok := first[e.key]; !ok {
				first[e.key] = e
				keys = append(keys, e.key)
			}
			meanings[e.key] = append(meanings[e.key], helpKeyMeaning{palette.scope, e.label})
		}
	}
	sort.SliceStable(keys, func(i, j int) bool {
		return first[keys[i]].priority < first[keys[j]].priority
	})
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, fmt.Sprintf("  %-10s%s", key, helpMeaningLabel(meanings[key], len(palettes))))
	}
	return lines
}

// helpMeaningLabel collapses one key's declarations into a single label. Only a
// key that every palette of the section declares with the same label reads as a
// bare label. Anything else keeps each meaning tagged with the scope that
// declares it: palettes that disagree so a viewer-only meaning is never hidden
// behind the search label, and keys bound in just one of the two modes so the
// overlay never advertises a command that does nothing in its sibling.
func helpMeaningLabel(meanings []helpKeyMeaning, palettes int) string {
	same := len(meanings) == palettes
	for _, m := range meanings[1:] {
		if m.label != meanings[0].label {
			same = false
			break
		}
	}
	if same {
		return meanings[0].label
	}
	// A one-palette section has one scope, so repeating its name after every
	// meaning says nothing. Tab is why this case exists: it is declared twice in
	// the dashboard palette — `switch pane` beside an inspector, `focus next`
	// without one — and the tagged form spelled that "switch pane (dashboard) ·
	// focus next (dashboard)", which names the scope twice and the condition
	// that selects between them not at all.
	if palettes == 1 {
		parts := make([]string, 0, len(meanings))
		for _, m := range meanings {
			parts = append(parts, m.label)
		}
		return strings.Join(parts, " · ")
	}
	parts := make([]string, 0, len(meanings))
	for _, m := range meanings {
		parts = append(parts, fmt.Sprintf("%s (%s)", m.label, m.scope))
	}
	return strings.Join(parts, " · ")
}

// helpContentLines builds the flat list of styled content lines (excluding
// the title, blank, and indicator slots) that participate in scrolling.
// Each section header is followed by its entries and a trailing blank
// separator; the overflow footnote is appended at the end.
func helpContentLines() []string {
	raw := helpRawContentLines()
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		lines = append(lines, line.style(line.text))
	}
	return lines
}

// helpLine is one logical help line before styling: the wrapper needs the
// plain text to break it between words, and the styler to paint each piece.
type helpLine struct {
	text  string
	style helpBodyStyler
}

func helpRawContentLines() []helpLine {
	// Dashboard leads: it is the one section guaranteed complete, so a reader
	// sent here by `? more` finds the missing key without scrolling past seven
	// sections first. The static sections below repeat some of these keys where a
	// fuller explanation earns the space.
	lines := appendHelpSection(nil, "Dashboard", helpDashboardSection(), helpKeyBodyLine)
	// The icon reference is the one section whose left column is a glyph the
	// daemon paints rather than one the operator presses.
	lines = appendHelpSection(lines, "State icons", helpStateIconSection(), helpDimBodyLine)
	for _, sec := range helpSections {
		lines = appendHelpSection(lines, sec.name, sec.lines, helpKeyBodyLine)
	}
	for _, sec := range helpPaletteSections {
		lines = appendHelpSection(lines, sec.name, helpPaletteLines(sec.palettes), helpKeyBodyLine)
	}
	lines = append(lines, helpLine{helpFooterMoreLine, helpKeyBodyLine})
	return lines
}
