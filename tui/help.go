package tui

import (
	"fmt"

	"github.com/charmbracelet/x/ansi"
)

// helpMinVisible is the floor on the visible content window. Even on
// extremely short terminals we always render at least this many content
// lines so the overlay stays useful.
const helpMinVisible = 3

// openHelp raises the shortcut overlay from returnMode. Every mode that binds
// `?` goes through here so handleHelpKey has a return target and the footer's
// `? more` truncation marker always points at a live key.
//
// It opens at the section for the view it was raised from: the Plans keys are
// the eleventh section, and an overlay that always starts at the dashboard
// made `?` from Plans a scroll before it was an answer. The dashboard itself
// has no entry here because its section already leads.
func (m *Model) openHelp(returnMode Mode) {
	m.helpReturnMode = returnMode
	m.mode = ModeHelp
	m.helpOffset = helpSectionOffset(*m, helpSectionFor[returnMode])
}

// helpSectionFor names the help section each view's `?` lands on.
var helpSectionFor = map[Mode]string{
	ModePicker:        "Launch / open",
	ModeSessionSearch: "Past Sessions",
	ModeSessionView:   "Past Sessions",
	ModePlanSearch:    "Plans",
	ModePlanView:      "Plans",
	ModeWorktrees:     "Worktrees",
	ModeASLRuns:       "Runs",
	ModeDetail:        "Session detail",
}

// helpSectionOffset is the scroll offset, in the same wrapped display rows the
// overlay windows over, that puts the named section's header at the top —
// clamped so the window stays full, which is what keeps j/k responsive from
// the first press. An unnamed or unknown section opens at the top.
func helpSectionOffset(m Model, section string) int {
	if section == "" || m.height == 0 {
		return 0
	}
	for row, line := range helpWrappedContentLines(m) {
		if ansi.Strip(line) == section {
			total, visible := helpScrollBounds(m, helpVisibleHeight(m))
			if limit := total - visible; row > limit {
				row = limit
			}
			if row < 0 {
				row = 0
			}
			return row
		}
	}
	return 0
}

// helpBaseView renders the view the overlay was raised from so the dimmed
// backdrop matches the mode esc returns to. Help records its return mode
// directly rather than going through activeRootMode, which is why it names the
// mode itself; the dispatch behind it is the shared one.
func helpBaseView(m Model) string {
	return rootBaseViewFor(m, m.helpReturnMode)
}

// helpSections is the static list of dashboard-scoped sections rendered in the
// keyboard shortcut overlay. Sections are ordered by frequency-of-use (Pareto);
// the overlay is scrollable (see ▲/▼ indicators) so taller sections are
// acceptable when grouping is more useful than capping length. Keys that
// overload across modes (e.g. `tab`/`esc`) are listed under the section
// where they're most often reached for; the footer/actions overlay
// disclose mode-specific meanings inline. Past Sessions, Plans, and Worktrees keys are
// not listed here — helpPaletteSections generates them from the footer
// palettes so each of those bindings is declared exactly once.
var helpSections = []struct {
	name  string
	lines []string
}{
	{"Navigate", []string{
		"  j / ↓     move down",
		"  k / ↑     move up",
		"  pgdn      page down (ctrl+f too)",
		"  pgup      page up (ctrl+b too)",
		"  home      go to top",
		"  end       go to bottom",
		"  g/G       aliases for home/end",
		"  ctrl+d/u  half-page down/up in the focused pane",
		"  n         next Needs you session (reveals it; opens nothing)",
		"  N         previous Needs you session",
		"  tab       switch between the queue and the inspector",
		"  shift+tab same switch (two panes are a cycle of length two)",
		"  esc       leave full screen / pane focus, then clear filters",
		"  (n/N move the cursor only — Enter is what opens a terminal)",
	}},
	{"Projects view", []string{
		"  enter     fold / unfold the selected project",
		"  :         then \"Show Projects View\" to group by project",
		"  (projects start expanded; folds last until amx exits)",
		"  (a folded project's members are still reachable with n/N)",
	}},
	{"Project switcher", []string{
		"  p         open the project switcher (header control does the same)",
		"  j/k ↑/↓   move between scopes; g/G jump to the ends",
		"  /         search the scopes by label",
		"  enter     apply the highlighted scope as the project filter",
		"  esc/q/p   close without changing the filter",
		"  mouse     click a scope row to apply it",
		"  (All is always offered; every other active filter is preserved)",
	}},
	{"Health details", []string{
		"  :         then \"Show Health Details\" (no dashboard key of its own)",
		"  j/k ↑/↓   scroll; g/G jump to the ends; ctrl+f/b page",
		"  d         dismiss the configuration notice for this session",
		"  esc/q     close",
		"  (reads the cached checks; it never triggers a health refresh)",
		"  (dismissing the notice never silences a daemon or hooks failure)",
	}},
	// Act on row is generated from the session-action table: see
	// helpActOnRowLines.
	{"Act on row", helpActOnRowLines()},
	// The launcher keeps its own direct keymap: it is a modal surface with no
	// dashboard rows behind it, so its letters collide with nothing. Only the
	// dashboard's keymap shrank, which is why every line after the first is
	// scoped to the launcher. Launching another session from a row is
	// a row action (a, then C), listed under Act on row.
	{"Launch / open", []string{
		"  l         open session launcher (live filter + preview)",
		"  /         filter launcher projects (DSL: @profile, word)",
		"  space     select / deselect the highlighted project (in the launcher)",
		"  enter     launch the selected projects, else the highlighted one",
		"  f         cycle the launch profile (in the launcher)",
		"  C         choose a profile for this launch (in the launcher)",
		"  ctrl+e    edit launch settings in config.toml (in the launcher)",
		"  d         choose a working directory for this launch (in the launcher)",
		"  P         pin / unpin highlighted launcher project (in the launcher)",
		"  p         toggle the launcher's preview pane (in the launcher)",
		"  s         search past sessions for the highlighted project (launcher)",
		"  o         open selected launcher directories (highlighted fallback)",
		"  O         open those directories in the configured editor (launcher)",
	}},
	// Session detail has no dashboard key of its own any more — `d` opened it
	// and is retired — but the view it opens still has a full keymap, and that
	// keymap is not reachable from any footer palette (ModeDetail renders its own
	// hint line). Listing it here is what keeps `?` an accurate description of
	// the mode the reader is about to be in. `[`/`]` are the timeline's phase
	// steps, not the dashboard's retired group jumps; they never collide because
	// the dashboard no longer binds them at all.
	{"Session detail", []string{
		"  :         then \"Show Session Details\" to open it",
		"  m         full session metadata ↔ event list",
		"  t         flat event list ↔ phase timeline",
		"  j/k ↑/↓   scroll; g/G jump to the ends; ctrl+f/b page",
		"  enter     fold / unfold the phase under the cursor (timeline)",
		"  [ / ]     previous / next phase header (timeline)",
		"  z / Z     collapse all / expand all phases (timeline)",
		"  s         show / hide suppressed events (timeline)",
		"  T         show / hide the timestamp column (timeline)",
		"  ?         this help",
		"  esc/q/d   close",
	}},
	{"Filter", []string{
		"  /         filter (DSL: #project, @profile, %harness, !state, word)",
		"  !state    !attention / !active / !idle select one whole group",
		"  p         project switcher — writes the #project component only",
		"  esc       clear every filter component",
		"  mouse     click a chip to remove it",
		"  (/ opens prefilled: backspace edits one component off the end)",
	}},
	{"App", []string{
		"  :         open command palette — every command, searchable",
		fmt.Sprintf("  u         %s: resume or relaunch (%d seconds)", recoverEndedHint, int(undoWindow.Seconds())),
		"  ?         show / hide this help",
		"  i         show / hide the session inspector",
		"  q         quit",
		"  ctrl+c    quit",
		"  s         Past Sessions for the selected row's project",
		"  S         Past Sessions across every project",
		"  t         send text or keys to the selected tmux session",
		"  (Plans, Worktrees, Runs, session detail, the phase timeline,",
		"   health details and the list arrangement are palette",
		"   entries — search the palette by name)",
	}},
}
