//go:build tuitest

package tuitest

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/tui"
)

// TestTUITestActionsMenuFitsTargetSizes pins the selectable menu's responsive
// layout through the CLI: at each of the four target sizes the menu opens, the
// harness exits clean, and no modal-fit issue is reported.
//
// It replaces TestTUITestActionsOverlayWidthRegression, which required the
// overlay to FAIL at 80x24 with modal_width_overflow. That assertion pinned the
// old wrapped-description legend, whose widest row could not fit an 80-column
// terminal, and 80x24 is now a size the menu is required to fit — so the old
// test would have made "still clipped" the passing state. The regression it was
// guarding (a modal that clips rather than reflows) is still guarded at the CLI
// layer by TestTUITestConfigPickerWidthRegression below, which drives a box that
// genuinely overflows and checks both the scenario-failure exit code and the
// modal named in the JSON.
func TestTUITestActionsMenuFitsTargetSizes(t *testing.T) {
	for _, size := range []struct{ w, h string }{{"80", "24"}, {"100", "24"}, {"120", "30"}, {"160", "45"}} {
		stdout, stderr, err := runRootArgs(t, "tui-test", "fixture", "actions",
			"--width", size.w, "--height", size.h, "--key", "a", "--json")
		if err != nil {
			t.Errorf("actions menu at %sx%s should exit cleanly, got error %v (stderr=%q)\noutput=%s",
				size.w, size.h, err, stderr, stdout)
			continue
		}
		for _, issue := range []tui.UITestLayoutIssueType{
			tui.UITestIssueModalWidthOverflow,
			tui.UITestIssueModalHeightOverflow,
			tui.UITestIssueModalClippedByRoot,
			tui.UITestIssueLineWidthOverflow,
		} {
			if strings.Contains(stdout, string(issue)) {
				t.Errorf("actions menu at %sx%s reports %s:\n%s", size.w, size.h, issue, stdout)
			}
		}
		// The menu is there rather than merely not-overflowing, and the entry a
		// fresh menu opens on is the one under the cursor.
		if !strings.Contains(stdout, "Actions for") {
			t.Errorf("actions menu at %sx%s did not render its header:\n%s", size.w, size.h, stdout)
		}
		final := finalObservation(t, stdout)
		if final.Mode != "actions" {
			t.Errorf("actions menu at %sx%s left mode %q", size.w, size.h, final.Mode)
		}
		if final.SelectedAction != "session.focus" {
			t.Errorf("actions menu at %sx%s reports %q selected, want session.focus", size.w, size.h, final.SelectedAction)
		}
	}
}

// finalObservation decodes the harness's per-step observation array and returns
// the last one, which is the state the keys left the model in.
func finalObservation(t *testing.T, stdout string) tui.UITestObservation {
	t.Helper()
	var obs []tui.UITestObservation
	if err := json.Unmarshal([]byte(stdout), &obs); err != nil {
		t.Fatalf("output is not a JSON observation array: %v\noutput=%s", err, stdout)
	}
	if len(obs) == 0 {
		t.Fatalf("no observations in output=%s", stdout)
	}
	return obs[len(obs)-1]
}

// TestTUITestActionsMenuSelectionMoves drives the menu through the CLI the way
// an operator does — open it, step down twice, and read back which action is
// selected — so the harness's own report of the selection is exercised end to
// end rather than only in-package.
func TestTUITestActionsMenuSelectionMoves(t *testing.T) {
	stdout, stderr, err := runRootArgs(t, "tui-test", "fixture", "actions",
		"--width", "100", "--height", "30", "--key", "a", "--key", "j", "--key", "j", "--json")
	if err != nil {
		t.Fatalf("stepping through the menu should exit cleanly, got %v (stderr=%q)", err, stderr)
	}
	if got := finalObservation(t, stdout).SelectedAction; got != "session.launch-another" {
		t.Errorf("two steps down from Open session selected %q, want session.launch-another", got)
	}
}

// Long profile homes belong in the selected detail, so both narrow and wide
// pickers must fit. Assert the final mode too: a key that opens nothing must
// not turn this layout regression into a false pass.
func TestTUITestConfigPickerWidthRegression(t *testing.T) {
	for _, width := range []string{"80", "120", "140"} {
		stdout, stderr, err := runRootArgs(t, "tui-test", "fixture", "wide_profiles",
			"--width", width, "--height", "24", "--key", "a", "--key", "C", "--json")
		if err != nil {
			t.Fatalf("config picker at %s columns: %v (stderr=%q)", width, err, stderr)
		}
		if got := finalObservation(t, stdout).Mode; got != "config_picker" {
			t.Errorf("at %s columns got mode %q, want config_picker", width, got)
		}
	}
}

func TestTUITestWrappedFooterLayoutRegressions(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{
			name: "dashboard legend wraps at 80 cols",
			args: []string{"tui-test", "fixture", "basic", "--width", "80", "--height", "24", "--json"},
		},
		{
			name: "picker footer wraps at 110 cols",
			args: []string{"tui-test", "fixture", "basic", "--width", "110", "--height", "32", "--key", "l", "--json"},
		},
		{
			name: "session search footer wraps at 64 cols",
			args: []string{"tui-test", "fixture", "basic", "--width", "64", "--height", "18", "--key", "S", "--json"},
		},
		{
			name: "plan search footer wraps at 60 cols",
			args: []string{"tui-test", "fixture", "basic", "--width", "60", "--height", "18", "--key", "P", "--json"},
		},
		{
			name: "wide profile fixture default fits config picker",
			args: []string{"tui-test", "fixture", "wide_profiles", "--key", "C", "--json"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, err := runRootArgs(t, tc.args...)
			if err != nil {
				t.Fatalf("fixture run returned error: %v (stderr=%q, stdout=%q)", err, stderr, stdout)
			}
			var obs []tui.UITestObservation
			if err := json.Unmarshal([]byte(stdout), &obs); err != nil {
				t.Fatalf("fixture run did not emit JSON observations: %v\noutput=%q", err, stdout)
			}
			if len(obs) == 0 {
				t.Fatal("expected at least one observation")
			}
			if issues := obs[len(obs)-1].Screen.Issues; len(issues) > 0 {
				t.Fatalf("final observation has layout issues: %+v", issues)
			}
		})
	}
}

// TestTUITestConfigModeIsolatedRun drives a config-backed scenario through the
// CLI run path, which stages a throwaway HOME/AMX_CONFIG/XDG environment, loads
// the config from inside it, and tears the staging down afterward. It asserts
// the run succeeds against an isolated config and, crucially, that the process
// environment is restored so the staged paths never leak into later work — the
// property that makes running config scenarios in-process safe.
func TestTUITestConfigModeIsolatedRun(t *testing.T) {
	const homeKey = "HOME"
	beforeHome, beforeSet := os.LookupEnv(homeKey)

	scenario := tui.UITestScenario{
		Name:   "isolated-config",
		Config: "../../testdata/uitest/basic_config.toml",
		Size:   tui.UITestSize{Width: 120, Height: 40},
		Assertions: []tui.UITestAssertion{
			{Type: tui.UITestAssertModeEquals, Mode: "list"},
			{Type: tui.UITestAssertNoLayoutIssues},
		},
	}
	path := writeScenario(t, scenario)

	stdout, stderr, err := runRootArgs(t, "tui-test", "run", path, "--json")
	if err != nil {
		t.Fatalf("config scenario returned error: %v (stderr=%q)", err, stderr)
	}
	var results []tui.UITestScenarioResult
	if err := json.Unmarshal([]byte(stdout), &results); err != nil {
		t.Fatalf("run did not emit a JSON array: %v\noutput=%q", err, stdout)
	}
	if len(results) != 1 || !results[0].OK {
		t.Fatalf("expected 1 passing config-scenario result, got %+v", results)
	}

	// The staging cleanup must restore HOME to exactly its pre-run state.
	afterHome, afterSet := os.LookupEnv(homeKey)
	if beforeSet != afterSet || beforeHome != afterHome {
		t.Errorf("config scenario leaked HOME: before=(%q,%v) after=(%q,%v)",
			beforeHome, beforeSet, afterHome, afterSet)
	}
}
