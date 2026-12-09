//go:build tuitest

package tuitest

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/cli"
	"github.com/sglavoie/agentmux/tui"
	"github.com/spf13/cobra"
)

// runRootArgs drives the tui-test tree from a root command shaped like the real
// binary's (so subcommand and flag resolution match production), captures
// stdout/stderr, and returns the error Execute produced. The tui-test globals
// are reset first because Cobra does not clear flag-bound package variables
// between runs.
func runRootArgs(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	tuiTestJSON = false
	tuiTestWidth = 0
	tuiTestHeight = 0
	tuiTestKeys = nil

	var stdout, stderr bytes.Buffer
	rootCmd := &cobra.Command{Use: "amx"}
	rootCmd.AddCommand(Command())
	rootCmd.SetArgs(args)
	rootCmd.SetOut(&stdout)
	rootCmd.SetErr(&stderr)
	t.Cleanup(func() {
		rootCmd.SetArgs(nil)
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
	})
	err := rootCmd.Execute()
	return stdout.String(), stderr.String(), err
}

// writeScenario writes a scenario JSON file into a temp dir and returns its path.
func writeScenario(t *testing.T, sc tui.UITestScenario) string {
	t.Helper()
	data, err := json.Marshal(sc)
	if err != nil {
		t.Fatalf("marshal scenario: %v", err)
	}
	path := filepath.Join(t.TempDir(), "scenario.json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("write scenario: %v", err)
	}
	return path
}

func TestTUITestListFixtures(t *testing.T) {
	stdout, _, err := runRootArgs(t, "tui-test", "list-fixtures", "--json")
	if err != nil {
		t.Fatalf("list-fixtures returned error: %v", err)
	}
	var names []string
	if err := json.Unmarshal([]byte(stdout), &names); err != nil {
		t.Fatalf("list-fixtures did not emit a JSON array: %v\noutput=%q", err, stdout)
	}
	for _, want := range tui.UITestFixtureNames() {
		found := false
		for _, got := range names {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("list-fixtures JSON missing fixture %q; got %v", want, names)
		}
	}
}

func TestTUITestRunScenarioPass(t *testing.T) {
	path := writeScenario(t, tui.UITestScenario{
		Name:    "pass",
		Fixture: "basic",
		Size:    tui.UITestSize{Width: 120, Height: 40},
		Assertions: []tui.UITestAssertion{
			{Type: tui.UITestAssertModeEquals, Mode: "list"},
		},
	})

	stdout, stderr, err := runRootArgs(t, "tui-test", "run", path, "--json")
	if err != nil {
		t.Fatalf("passing scenario returned error: %v (stderr=%q)", err, stderr)
	}

	var results []tui.UITestScenarioResult
	if err := json.Unmarshal([]byte(stdout), &results); err != nil {
		t.Fatalf("run did not emit a JSON array: %v\noutput=%q", err, stdout)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 scenario result, got %d", len(results))
	}
	if !results[0].OK {
		t.Errorf("expected scenario to pass, got failures: %v", results[0].Failures)
	}
}

func TestTUITestFixtureAdHoc(t *testing.T) {
	stdout, stderr, err := runRootArgs(t, "tui-test", "fixture", "basic", "--width", "120", "--height", "40", "--json")
	if err != nil {
		t.Fatalf("ad hoc fixture run returned error: %v (stderr=%q)", err, stderr)
	}
	var obs []tui.UITestObservation
	if err := json.Unmarshal([]byte(stdout), &obs); err != nil {
		t.Fatalf("fixture run did not emit JSON observations: %v\noutput=%q", err, stdout)
	}
	if len(obs) != 1 {
		t.Fatalf("expected 1 observation (initial only, no actions), got %d", len(obs))
	}
	if obs[0].Mode != "list" {
		t.Errorf("expected initial mode list, got %q", obs[0].Mode)
	}
}

// TestTUITestFixturePartialSizeUsesFixtureDefault pins the fix for a partial
// size override at the CLI layer: passing only --width must report the fixture's
// default height in the JSON observation rather than a literal 0 for the omitted
// dimension. The wide_profiles fixture defaults to 140x36.
func TestTUITestFixturePartialSizeUsesFixtureDefault(t *testing.T) {
	stdout, stderr, err := runRootArgs(t, "tui-test", "fixture", "wide_profiles", "--width", "140", "--json")
	if err != nil {
		t.Fatalf("partial-size fixture run returned error: %v (stderr=%q)", err, stderr)
	}
	var obs []tui.UITestObservation
	if err := json.Unmarshal([]byte(stdout), &obs); err != nil {
		t.Fatalf("fixture run did not emit JSON observations: %v\noutput=%q", err, stdout)
	}
	if len(obs) != 1 {
		t.Fatalf("expected 1 observation (initial only, no actions), got %d", len(obs))
	}
	if obs[0].Size.Width != 140 {
		t.Errorf("expected supplied width 140 to be preserved, got %d", obs[0].Size.Width)
	}
	if obs[0].Size.Height != 36 {
		t.Errorf("expected omitted height to fall back to fixture default 36, got %d", obs[0].Size.Height)
	}
}

// asExitError extracts an *cli.ExitError from a Cobra error chain, failing the test
// when the error is missing or of the wrong type.
func asExitError(t *testing.T, err error) *cli.ExitError {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
	var ee *cli.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("expected *cli.ExitError, got %T: %v", err, err)
	}
	return ee
}

func TestExitCodeScenarioFailure(t *testing.T) {
	path := writeScenario(t, tui.UITestScenario{
		Name:    "fail",
		Fixture: "basic",
		Size:    tui.UITestSize{Width: 120, Height: 40},
		Assertions: []tui.UITestAssertion{
			{Type: tui.UITestAssertModeEquals, Mode: "search"},
		},
	})

	stdout, stderr, err := runRootArgs(t, "tui-test", "run", path, "--json")
	ee := asExitError(t, err)
	if ee.Code != cli.ExitScenarioFailure {
		t.Errorf("scenario failure should exit %d, got %d", cli.ExitScenarioFailure, ee.Code)
	}
	if !ee.Quiet {
		t.Errorf("scenario failure that already printed JSON should be Quiet")
	}
	// The JSON result is still written to stdout even on a failing run.
	if !strings.Contains(stdout, "\"ok\": false") {
		t.Errorf("expected failing JSON result on stdout, got %q", stdout)
	}
	// Quiet failures must not add a redundant stderr line (Execute enforces this;
	// here we confirm Cobra itself stayed silent).
	if strings.Contains(stderr, "Error:") {
		t.Errorf("Cobra should stay silent for the harness, got stderr=%q", stderr)
	}
}

func TestExitCodeInvalidScenarioFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")
	_, _, err := runRootArgs(t, "tui-test", "run", missing, "--json")
	ee := asExitError(t, err)
	if ee.Code != cli.ExitInvalidInput {
		t.Errorf("missing scenario file should exit %d, got %d", cli.ExitInvalidInput, ee.Code)
	}
	if ee.Quiet {
		t.Errorf("an invalid-input error should not be Quiet so Execute prints the reason")
	}
}

func TestExitCodeUnknownFixture(t *testing.T) {
	_, _, err := runRootArgs(t, "tui-test", "fixture", "no-such-fixture", "--json")
	ee := asExitError(t, err)
	if ee.Code != cli.ExitInvalidInput {
		t.Errorf("unknown fixture should exit %d, got %d", cli.ExitInvalidInput, ee.Code)
	}
}

func TestExitCodeDistinguishesFailureFromInvalid(t *testing.T) {
	if cli.ExitScenarioFailure == cli.ExitInvalidInput {
		t.Fatal("scenario failure and invalid input must use distinct exit codes")
	}
}
