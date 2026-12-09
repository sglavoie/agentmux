//go:build tuitest

// This file is the scenario language: the JSON a scenario is written in, the
// vocabulary of actions and assertions it may use, the key-name grammar its
// keystrokes are spelled with, and the runner that executes one parsed
// scenario and reports what it observed.

package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/session"
	"github.com/sglavoie/agentmux/tui/sessionactions"
)

// This file turns declarative JSON scenarios into driver actions, assertions,
// and a machine-readable result. It is the seam Session 6's hidden CLI plugs
// into: parse a scenario file, run it through the package-level driver (built
// from a built-in fixture or an isolated config), and get back a stable
// pass/fail object without scraping stderr. Parsing and validation are
// path-aware so malformed input fails with a useful message before any model is
// constructed; execution reuses the same offline runner, so a scenario never
// touches a live terminal or the operator's real data.

// UITestScenarioEnv supplies the isolation seam a config-backed scenario needs:
// a throwaway staging root, a setenv callback that applies the isolation env
// vars, and the tmux panes the scenario should report. Fixture-backed
// scenarios ignore every field.
type UITestScenarioEnv struct {
	Root   string
	Setenv func(string, string) error
	Panes  []backend.Pane
}

// parseUITestScenario decodes and validates a scenario from JSON bytes. Unknown
// fields are rejected so a typo like "fixtures" surfaces as an error rather than
// silently selecting nothing.
func parseUITestScenario(data []byte) (UITestScenario, error) {
	var sc UITestScenario
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sc); err != nil {
		return UITestScenario{}, fmt.Errorf("uitest: parsing scenario: %w", err)
	}
	// A scenario file must hold exactly one top-level object. Decoding again must
	// reach EOF (past any trailing whitespace, which the decoder skips); anything
	// else means a second JSON value or stray content trails the object, which we
	// reject so a copy-paste mistake can't silently drop half the file.
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		if err == nil {
			return UITestScenario{}, fmt.Errorf("uitest: parsing scenario: unexpected trailing content after scenario object")
		}
		return UITestScenario{}, fmt.Errorf("uitest: parsing scenario: unexpected trailing content after scenario object: %w", err)
	}
	if err := validateUITestScenario(sc); err != nil {
		return UITestScenario{}, err
	}
	return sc, nil
}

// LoadUITestScenario reads and parses a scenario file, wrapping any error with
// the path so CLI callers report which file was bad.
func LoadUITestScenario(path string) (UITestScenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return UITestScenario{}, fmt.Errorf("uitest: reading scenario %s: %w", path, err)
	}
	sc, err := parseUITestScenario(data)
	if err != nil {
		return UITestScenario{}, fmt.Errorf("%s: %w", path, err)
	}
	return sc, nil
}

// validateUITestScenario rejects ambiguous or malformed scenarios: a missing or
// doubled source, a non-positive size, an unknown/incomplete action, or an
// unknown/incomplete assertion. Errors are path-aware down to the offending
// action or assertion index.
func validateUITestScenario(sc UITestScenario) error {
	where := "uitest: scenario"
	if sc.Name != "" {
		where = fmt.Sprintf("uitest: scenario %q", sc.Name)
	}

	switch {
	case sc.Fixture != "" && sc.Config != "":
		return fmt.Errorf("%s: set only one of fixture or config, not both", where)
	case sc.Fixture == "" && sc.Config == "":
		return fmt.Errorf("%s: missing fixture or config source", where)
	}

	if sc.Size.Width <= 0 || sc.Size.Height <= 0 {
		return fmt.Errorf("%s: size must have positive width and height, got %dx%d", where, sc.Size.Width, sc.Size.Height)
	}

	commandIDs := uitestCommandIDSet()
	for i, act := range sc.Actions {
		if err := validateUITestAction(act, commandIDs); err != nil {
			return fmt.Errorf("%s: actions[%d]: %w", where, i, err)
		}
	}

	modeNames := uitestModeNameSet()
	for i, a := range sc.Assertions {
		if err := validateUITestAssertion(a, modeNames); err != nil {
			return fmt.Errorf("%s: assertions[%d]: %w", where, i, err)
		}
	}
	return nil
}

// validateUITestAction checks one action's type and the fields that type reads.
// commandIDs is the set of catalog IDs a command action may name; it is passed
// in rather than rebuilt per action because the whole scenario is checked
// against one catalog.
func validateUITestAction(a UITestAction, commandIDs map[string]bool) error {
	if !a.Type.Valid() {
		return fmt.Errorf("unknown action type %q", a.Type)
	}
	switch a.Type {
	case UITestActionKey:
		if a.Key == "" {
			return fmt.Errorf("key action requires a non-empty key")
		}
		if _, err := parseUITestKey(a.Key); err != nil {
			return err
		}
	case UITestActionText:
		if a.Text == "" {
			return fmt.Errorf("text action requires non-empty text")
		}
	case UITestActionResize:
		if a.Width <= 0 || a.Height <= 0 {
			return fmt.Errorf("resize action requires positive width and height, got %dx%d", a.Width, a.Height)
		}
	case UITestActionTick:
		if a.Count < 0 {
			return fmt.Errorf("tick action count must not be negative")
		}
	case UITestActionMouse:
		if a.X < 0 || a.Y < 0 {
			return fmt.Errorf("mouse action coordinates must not be negative, got %d,%d", a.X, a.Y)
		}
		switch a.Event {
		case UITestMouseLeft, UITestMouseWheelUp, UITestMouseWheelDown:
		default:
			return fmt.Errorf("mouse action has unknown event %q", a.Event)
		}
	case UITestActionCommand:
		if a.CommandID == "" {
			return fmt.Errorf("command action requires a non-empty command_id")
		}
		// A typo'd or retired ID is caught here rather than at run time,
		// because a scenario that names nothing would otherwise report a
		// missing palette row — which reads like a visibility bug in the
		// screen under test instead of a broken scenario file.
		if !commandIDs[a.CommandID] {
			return fmt.Errorf("command action has unknown command_id %q", a.CommandID)
		}
	}
	return nil
}

// uitestCommandIDSet is the set of stable IDs a command action may name: the
// dashboard catalog, which is the complete list of commands the palette can
// ever offer.
func uitestCommandIDSet() map[string]bool {
	catalog := commandCatalog()
	set := make(map[string]bool, len(catalog))
	for _, candidate := range catalog {
		set[string(candidate.ID)] = true
	}
	return set
}

// validateUITestAssertion checks one assertion's type and required fields.
func validateUITestAssertion(a UITestAssertion, modeNames map[string]bool) error {
	if !a.Type.Valid() {
		return fmt.Errorf("unknown assertion type %q", a.Type)
	}
	switch a.Type {
	case UITestAssertContainsText, UITestAssertExcludesText:
		if a.Text == "" {
			return fmt.Errorf("%s assertion requires non-empty text", a.Type)
		}
	case UITestAssertModeEquals:
		if a.Mode == "" {
			return fmt.Errorf("mode_equals assertion requires a mode")
		}
		if !modeNames[a.Mode] {
			return fmt.Errorf("mode_equals assertion has unknown mode %q", a.Mode)
		}
	case UITestAssertSelectedTitle, UITestAssertSelectedProfile:
		if a.Value == "" {
			return fmt.Errorf("%s assertion requires a value", a.Type)
		}
	case UITestAssertExcludesLayoutIssue:
		if a.Value == "" {
			return fmt.Errorf("excludes_layout_issue assertion requires a value (the issue type)")
		}
		if !uitestKnownLayoutIssueType(a.Value) {
			return fmt.Errorf("excludes_layout_issue assertion has unknown issue type %q", a.Value)
		}
	case UITestAssertCursorEquals:
		if a.Cursor < 0 {
			return fmt.Errorf("cursor_equals assertion cursor must not be negative")
		}
	case UITestAssertSelectedAction:
		if a.Value == "" {
			return fmt.Errorf("selected_action assertion requires a value (the action id)")
		}
		if !uitestKnownMenuAction(a.Value) {
			return fmt.Errorf("selected_action assertion has unknown action id %q", a.Value)
		}
	}
	return nil
}

// RunUITestScenario validates the scenario, builds a driver from its fixture or
// isolated config, applies each action, and evaluates every assertion against
// the final state. It returns a structured result whose OK flag and ordered
// Failures reflect the assertions in scenario order. A validation error, an
// unknown fixture, an isolated-config staging failure, or an action that fails
// to apply is returned as an error rather than an assertion failure, so callers
// (Session 6's CLI) can distinguish invalid input from a genuine regression.
func RunUITestScenario(sc UITestScenario, env UITestScenarioEnv) (UITestScenarioResult, error) {
	if err := validateUITestScenario(sc); err != nil {
		return UITestScenarioResult{}, err
	}

	d, err := scenarioDriver(sc, env)
	if err != nil {
		return UITestScenarioResult{}, err
	}

	obs, err := runUITestActions(d, sc.Actions)
	if err != nil {
		return UITestScenarioResult{}, err
	}

	final := obs[len(obs)-1]
	failures := evaluateUITestAssertions(sc, obs, d.Model())

	result := UITestScenarioResult{
		OK:               len(failures) == 0,
		Scenario:         sc.Name,
		Failures:         failures,
		FinalObservation: final,
	}
	if sc.IncludeObservations {
		result.Observations = obs
	}
	return result, nil
}

// scenarioDriver resolves a scenario's source into a live driver plus the
// recording client it drives. Fixture sources build directly; config sources
// stage an isolated environment under env.Root using env.Setenv so no real user
// data is touched.
func scenarioDriver(sc UITestScenario, env UITestScenarioEnv) (*uitestDriver, error) {
	switch {
	case sc.Fixture != "":
		fx, err := uitestFixtureByName(sc.Fixture)
		if err != nil {
			return nil, err
		}
		d := newUITestFixtureDriver(fx, sc.Size)
		return d, nil
	case sc.Config != "":
		if env.Root == "" {
			return nil, fmt.Errorf("uitest: scenario %q: config source requires a staging root", sc.Name)
		}
		if env.Setenv == nil {
			return nil, fmt.Errorf("uitest: scenario %q: config source requires a setenv callback", sc.Name)
		}
		d, _, err := newUITestConfigDriver(env.Root, sc.Config, env.Panes, sc.Size, env.Setenv)
		if err != nil {
			return nil, err
		}
		return d, nil
	default:
		// Unreachable after validation, but kept so this function is safe to
		// call independently.
		return nil, fmt.Errorf("uitest: scenario %q: missing fixture or config source", sc.Name)
	}
}

// evaluateUITestAssertions runs every assertion in order and collects the
// failures, preserving scenario order for deterministic output.
func evaluateUITestAssertions(sc UITestScenario, obs []UITestObservation, m Model) []UITestAssertionFailure {
	final := obs[len(obs)-1]
	var failures []UITestAssertionFailure
	for _, a := range sc.Assertions {
		if f := evaluateUITestAssertion(a, final, m); f != nil {
			failures = append(failures, *f)
		}
	}
	return failures
}

// evaluateUITestAssertion checks one assertion against the final observation,
// model, and recording client. It returns nil when the assertion holds, or a
// populated failure describing the mismatch.
func evaluateUITestAssertion(a UITestAssertion, final UITestObservation, m Model) *UITestAssertionFailure {
	switch a.Type {
	case UITestAssertNoLayoutIssues:
		if n := len(final.Screen.Issues); n > 0 {
			return uitestAssertionFail(a, fmt.Sprintf("found %d layout issue(s); first: %s", n, final.Screen.Issues[0].Type))
		}
	case UITestAssertExcludesLayoutIssue:
		want := UITestLayoutIssueType(a.Value)
		for _, iss := range final.Screen.Issues {
			if iss.Type == want {
				return uitestAssertionFail(a, fmt.Sprintf("screen unexpectedly has %s issue: %s", want, iss.Detail))
			}
		}
	case UITestAssertContainsText:
		if !strings.Contains(uitestScreenText(final), a.Text) {
			return uitestAssertionFail(a, fmt.Sprintf("screen does not contain %q", a.Text))
		}
	case UITestAssertExcludesText:
		if strings.Contains(uitestScreenText(final), a.Text) {
			return uitestAssertionFail(a, fmt.Sprintf("screen unexpectedly contains %q", a.Text))
		}
	case UITestAssertModeEquals:
		if final.Mode != a.Mode {
			return uitestAssertionFail(a, fmt.Sprintf("mode is %q, want %q", final.Mode, a.Mode))
		}
	case UITestAssertCursorEquals:
		if final.Cursor != a.Cursor {
			return uitestAssertionFail(a, fmt.Sprintf("cursor is %d, want %d", final.Cursor, a.Cursor))
		}
	case UITestAssertSelectedAction:
		if final.Mode != ModeActions.String() {
			return uitestAssertionFail(a, fmt.Sprintf("mode is %q, so no action is selected", final.Mode))
		}
		if final.SelectedAction != a.Value {
			return uitestAssertionFail(a, fmt.Sprintf("selected action is %q, want %q", final.SelectedAction, a.Value))
		}
	case UITestAssertSelectedTitle:
		sess, ok := uitestSelectedSession(m)
		if !ok {
			return uitestAssertionFail(a, "no session is selected")
		}
		if got := sess.EffectiveProject(); got != a.Value {
			return uitestAssertionFail(a, fmt.Sprintf("selected title is %q, want %q", got, a.Value))
		}
	case UITestAssertSelectedProfile:
		sess, ok := uitestSelectedSession(m)
		if !ok {
			return uitestAssertionFail(a, "no session is selected")
		}
		if got := sess.EffectiveProfile(); got != a.Value {
			return uitestAssertionFail(a, fmt.Sprintf("selected profile is %q, want %q", got, a.Value))
		}
	}
	return nil
}

// uitestKnownMenuAction reports whether id names an action the menu actually
// offers. Validating it here means a scenario with a misspelled identity is
// rejected outright rather than failing later with a message that reads like a
// selection bug.
func uitestKnownMenuAction(id string) bool {
	for _, definition := range sessionactions.MenuDefinitions() {
		if string(definition.ID) == id {
			return true
		}
	}
	return false
}

// uitestAssertionFail builds a failure keyed by the assertion type.
func uitestAssertionFail(a UITestAssertion, msg string) *UITestAssertionFailure {
	return &UITestAssertionFailure{Kind: string(a.Type), Message: msg}
}

// uitestScreenText joins a screen's normalized lines so text assertions can run
// a single substring search across the whole view.
func uitestScreenText(obs UITestObservation) string {
	return strings.Join(obs.Screen.Lines, "\n")
}

// uitestSelectedSession returns the running session under the list cursor, which
// is also the target of the actions overlay. It reports false when the item list
// is empty, when the cursor is out of range, and when the selected item is not a
// session leaf, so selection assertions observe exactly what the row-targeted
// actions would resolve rather than a parallel notion of "the current row".
func uitestSelectedSession(m Model) (session.RunningSession, bool) {
	return m.selectedSession()
}

// uitestModeNameSet builds the set of valid mode-name strings from the same
// mapping observations use, so scenario validation and observation output can
// never drift on mode names.
func uitestModeNameSet() map[string]bool {
	set := make(map[string]bool)
	for mode := ModeList; mode <= ModeFlightLog; mode++ {
		set[mode.String()] = true
	}
	return set
}

// This file is the package-level entry point that turns a set of options plus a
// list of actions into a sequence of observations. It is the seam Session 4's
// scenario parser and Session 6's CLI plug into: prepare config and a client,
// describe the initial size and the steps, and get back one normalized
// observation per step. The runner owns no CLI, filesystem, or terminal concerns —
// those are supplied by the caller through cfg and client.
