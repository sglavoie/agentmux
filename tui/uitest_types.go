//go:build tuitest

// This file defines the pure, JSON-facing contract shared by the TUI test
// harness CLI, scenario files, and the in-process model driver. It carries no
// dependency on Cobra, the filesystem, or a live terminal so later
// sessions can import it without pulling in setup machinery. Field names are
// deliberately small and explicit so the harness output stays reviewable.

package tui

// UITestSize is a terminal viewport measured in character cells.
type UITestSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// UITestActionType enumerates the scenario step kinds the harness understands.
// Every one of them is an input an operator could have produced: keys, literal
// text, resizes, ticks, mouse events routed through the rendered View, and a
// command named by its stable catalog ID.
//
// The command action is deliberately NOT a way to call a model operation
// directly. It types the palette's own key, walks its cursor with the palette's
// own navigation keys, and presses enter on the row — so a scenario that names
// a command still fails when the palette will not open, when the row is hidden
// or disabled, or when enter stops running it. What it buys is independence
// from the *spelling* of a dashboard shortcut: a scenario whose subject is
// another screen says which capability took it there, not which letter did,
// and survives the key retiring underneath it.
type UITestActionType string

const (
	// UITestActionKey presses a single named or printable key (see uitest_key.go).
	UITestActionKey UITestActionType = "key"
	// UITestActionText types a run of printable characters one key at a time.
	UITestActionText UITestActionType = "text"
	// UITestActionResize changes the terminal viewport to Width x Height.
	UITestActionResize UITestActionType = "resize"
	// UITestActionTick advances the model's timer Count times.
	UITestActionTick UITestActionType = "tick"
	// UITestActionMouse routes a click or wheel event through the rendered View.
	UITestActionMouse UITestActionType = "mouse"
	// UITestActionCommand runs the catalog command named by CommandID through
	// the command palette, exactly as an operator reaching it by name would.
	UITestActionCommand UITestActionType = "command"
)

// Valid reports whether t is one of the recognized action kinds.
func (t UITestActionType) Valid() bool {
	switch t {
	case UITestActionKey, UITestActionText, UITestActionResize, UITestActionTick, UITestActionMouse, UITestActionCommand:
		return true
	default:
		return false
	}
}

// UITestAction is a single scenario step. Only the fields relevant to Type are
// populated; the rest stay zero so the JSON stays compact and reviewable.
type UITestAction struct {
	Type      UITestActionType `json:"type"`
	Key       string           `json:"key,omitempty"`
	Text      string           `json:"text,omitempty"`
	Width     int              `json:"width,omitempty"`
	Height    int              `json:"height,omitempty"`
	Count     int              `json:"count,omitempty"`
	X         int              `json:"x,omitempty"`
	Y         int              `json:"y,omitempty"`
	Event     string           `json:"event,omitempty"`
	CommandID string           `json:"command_id,omitempty"`
}

const (
	UITestMouseLeft      = "left"
	UITestMouseWheelUp   = "wheel_up"
	UITestMouseWheelDown = "wheel_down"
)

// UITestLayoutIssueType names a layout regression the harness can detect.
type UITestLayoutIssueType string

const (
	// UITestIssueInvalidUTF8 marks a normalized line that is not valid UTF-8.
	UITestIssueInvalidUTF8 UITestLayoutIssueType = "invalid_utf8"
	// UITestIssueLineWidthOverflow marks a line wider than the terminal width.
	UITestIssueLineWidthOverflow UITestLayoutIssueType = "line_width_overflow"
	// UITestIssueScreenHeightOverflow marks a view taller than the terminal.
	UITestIssueScreenHeightOverflow UITestLayoutIssueType = "screen_height_overflow"
	// UITestIssueModalWidthOverflow marks a modal whose natural content is
	// wider than the width the box was forced to render at, so root
	// composition squeezes or reflows it (see detectModalFitIssues in
	// uitest_screen.go).
	UITestIssueModalWidthOverflow UITestLayoutIssueType = "modal_width_overflow"
	// UITestIssueModalHeightOverflow marks a modal whose rendered height
	// exceeds the body area root composition gives it, so trailing rows are
	// dropped (see detectModalFitIssues in uitest_screen.go).
	UITestIssueModalHeightOverflow UITestLayoutIssueType = "modal_height_overflow"
	// UITestIssueModalClippedByRoot marks a modal that fits by intrinsic size
	// but is pushed past the body area by its placement offset (e.g. the
	// top-anchored config picker), so composition still drops content.
	UITestIssueModalClippedByRoot UITestLayoutIssueType = "modal_clipped_by_root"
)

// uitestKnownLayoutIssueType reports whether s names a layout issue type the
// harness can emit. It gates the excludes_layout_issue assertion so a scenario
// naming a typo'd or renamed issue fails validation instead of passing
// vacuously (the issue it excludes could never appear).
func uitestKnownLayoutIssueType(s string) bool {
	switch UITestLayoutIssueType(s) {
	case UITestIssueInvalidUTF8, UITestIssueLineWidthOverflow,
		UITestIssueScreenHeightOverflow, UITestIssueModalWidthOverflow,
		UITestIssueModalHeightOverflow, UITestIssueModalClippedByRoot:
		return true
	default:
		return false
	}
}

// UITestLayoutIssue records one detected layout problem. Line is 0-based and
// only meaningful for per-line issues. Actual/Limit describe the overflow: for
// width issues they are measured cells vs. terminal width; for height issues
// they are line count vs. terminal height.
type UITestLayoutIssue struct {
	Type   UITestLayoutIssueType `json:"type"`
	Line   int                   `json:"line,omitempty"`
	Actual int                   `json:"actual,omitempty"`
	Limit  int                   `json:"limit,omitempty"`
	Detail string                `json:"detail,omitempty"`
}

// UITestScreen is a normalized observation of a rendered view: ANSI stripped,
// measured by display cells, with any layout issues attached. Width is the
// widest line and Height is the line count.
type UITestScreen struct {
	Size   UITestSize          `json:"size"`
	Lines  []string            `json:"lines"`
	Width  int                 `json:"width"`
	Height int                 `json:"height"`
	Issues []UITestLayoutIssue `json:"issues,omitempty"`
}

// UITestOptions configures a harness run before any actions are applied.
type UITestOptions struct {
	Name string     `json:"name,omitempty"`
	Size UITestSize `json:"size"`
}

// UITestAssertionFailure is one unmet expectation from a scenario run.
type UITestAssertionFailure struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// uitestResult is the JSON-ready outcome of a single scenario run.
type uitestResult struct {
	Name     string                   `json:"name,omitempty"`
	Passed   bool                     `json:"passed"`
	Screen   UITestScreen             `json:"screen"`
	Failures []UITestAssertionFailure `json:"failures,omitempty"`
}

// UITestAssertionType enumerates the checks a scenario can make about the model
// after its actions have been applied. Each kind reads a small, fixed subset of
// UITestAssertion's fields so the JSON stays compact and reviewable.
type UITestAssertionType string

const (
	// UITestAssertNoLayoutIssues passes when the final observation's screen has
	// no layout issues attached (line/height overflow, invalid UTF-8, and the
	// modal-fit issues layered on in a later session).
	UITestAssertNoLayoutIssues UITestAssertionType = "no_layout_issues"
	// UITestAssertExcludesLayoutIssue passes when the final observation's screen
	// carries no layout issue whose type equals Value. It scopes the layout
	// guarantee to a single issue kind so a scenario can assert (for example)
	// that a modal does not overflow the terminal height while tolerating the
	// deliberately-flagged width reflow modals report at narrow widths.
	UITestAssertExcludesLayoutIssue UITestAssertionType = "excludes_layout_issue"
	// UITestAssertContainsText passes when the final screen contains Text.
	UITestAssertContainsText UITestAssertionType = "contains_text"
	// UITestAssertExcludesText passes when the final screen does not contain Text.
	UITestAssertExcludesText UITestAssertionType = "excludes_text"
	// UITestAssertModeEquals passes when the final observation's mode equals Mode.
	UITestAssertModeEquals UITestAssertionType = "mode_equals"
	// UITestAssertSelectedTitle passes when the selected session's project title
	// equals Value.
	UITestAssertSelectedTitle UITestAssertionType = "selected_title"
	// UITestAssertSelectedProfile passes when the selected session's profile
	// equals Value.
	UITestAssertSelectedProfile UITestAssertionType = "selected_profile"
	// UITestAssertCursorEquals passes when the final observation's cursor equals
	// Cursor.
	UITestAssertCursorEquals UITestAssertionType = "cursor_equals"
	// UITestAssertSelectedAction passes when the actions menu has the entry named
	// by Value under its cursor. It names the action by shared identity rather
	// than by row, because the row number is the one fact about a selection that
	// regrouping the menu is allowed to change.
	UITestAssertSelectedAction UITestAssertionType = "selected_action"
)

// Valid reports whether t is one of the recognized assertion kinds.
func (t UITestAssertionType) Valid() bool {
	switch t {
	case UITestAssertNoLayoutIssues, UITestAssertExcludesLayoutIssue,
		UITestAssertContainsText, UITestAssertExcludesText,
		UITestAssertModeEquals, UITestAssertSelectedTitle, UITestAssertSelectedProfile,
		UITestAssertCursorEquals, UITestAssertSelectedAction:
		return true
	default:
		return false
	}
}

// UITestAssertion is a single expectation checked after a scenario's actions
// run. Only the fields relevant to Type are read; the rest stay zero.
type UITestAssertion struct {
	Type   UITestAssertionType `json:"type"`
	Text   string              `json:"text,omitempty"`   // contains_text / excludes_text
	Mode   string              `json:"mode,omitempty"`   // mode_equals
	Value  string              `json:"value,omitempty"`  // selected_title / selected_profile / selected_action (action id) / excludes_layout_issue (issue type)
	Cursor int                 `json:"cursor,omitempty"` // cursor_equals
}

// UITestScenario is the declarative JSON description of one harness run: where
// the model comes from (exactly one of Fixture or Config), the terminal size to
// render at, the ordered actions to apply, and the assertions to check
// afterward. IncludeObservations is the sole output control; when set, the
// result carries every per-step observation instead of only the final one.
type UITestScenario struct {
	Name                string            `json:"name,omitempty"`
	Fixture             string            `json:"fixture,omitempty"`
	Config              string            `json:"config,omitempty"`
	Size                UITestSize        `json:"size"`
	Actions             []UITestAction    `json:"actions,omitempty"`
	Assertions          []UITestAssertion `json:"assertions,omitempty"`
	IncludeObservations bool              `json:"include_observations,omitempty"`
}

// UITestScenarioResult is the machine-readable outcome of running a scenario. OK
// is true only when every assertion passed. Failures preserves assertion order
// so automation sees deterministic output. Observations is populated only when
// the scenario set IncludeObservations; FinalObservation is always the last
// captured screen so a reviewer can inspect the end state without opting in.
type UITestScenarioResult struct {
	OK               bool                     `json:"ok"`
	Scenario         string                   `json:"scenario,omitempty"`
	Observations     []UITestObservation      `json:"observations,omitempty"`
	Failures         []UITestAssertionFailure `json:"failures,omitempty"`
	FinalObservation UITestObservation        `json:"final_observation"`
}
