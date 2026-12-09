//go:build tuitest

// This file builds a driver and applies a scenario's actions to it, including
// the key-name grammar its keystrokes are spelled with.

package tui

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/sglavoie/agentmux/internal/config"
)

// runUITest builds a driver from cfg and client at opts.Size, then applies each
// action in order. It returns one observation per step: index 0 is the initial
// render before any action, and index i+1 is the screen after actions[i]. The
// returned slice therefore always has len(actions)+1 entries on success. On the
// first action error the observations captured so far are returned alongside the
// error so callers can still inspect how far the run got.
func runUITest(cfg *config.Config, client any, opts UITestOptions, actions []UITestAction) ([]UITestObservation, error) {
	return runUITestActions(newUITestDriver(cfg, client, opts.Size), actions)
}

// RunUITestFixture builds a driver from the named built-in fixture and applies
// each action, returning one observation per step (index 0 is the initial
// render before any action). opts.Size overrides the fixture's default size
// when non-zero. An unknown fixture name returns a structured
// *uitestFixtureError before any driver is constructed.
func RunUITestFixture(name string, opts UITestOptions, actions []UITestAction) ([]UITestObservation, error) {
	fx, err := uitestFixtureByName(name)
	if err != nil {
		return nil, err
	}
	d := newUITestFixtureDriver(fx, opts.Size)
	return runUITestActions(d, actions)
}

// runUITestModel is runUITest for callers that have already prepared a Model
// (for example, one with sessions preloaded). opts.Size sets the initial
// viewport; the model's prior width/height are overwritten by the driver's
// initial resize.
func runUITestModel(m Model, opts UITestOptions, actions []UITestAction) ([]UITestObservation, error) {
	return runUITestActions(newUITestDriverModel(m, opts.Size), actions)
}

// runUITestActions captures the initial observation, then applies each action
// and captures an observation after it. Shared by both public entry points.
func runUITestActions(d *uitestDriver, actions []UITestAction) (obs []UITestObservation, retErr error) {
	defer func() { retErr = errors.Join(retErr, d.Close()) }()
	if err := d.Err(); err != nil {
		return nil, err
	}
	obs = make([]UITestObservation, 0, len(actions)+1)
	obs = append(obs, d.Observe())
	for i, a := range actions {
		if err := d.Apply(a); err != nil {
			return obs, fmt.Errorf("uitest: action %d (%s): %w", i, a.Type, err)
		}
		obs = append(obs, d.Observe())
	}
	return obs, nil
}

// parseUITestKey converts a scenario key spec into a Bubble Tea key-press
// message. It mirrors the key-code choices used by the in-package test helper
// (see keyPress in model_test.go) so harness-driven key events behave exactly
// like production key handling once fed to Model.Update.
//
// Accepted specs:
//   - named keys: enter, esc, tab, shift+tab, backspace, space, up, down, left, right,
//     home, end, pgup, pgdown
//   - control chords: ctrl+<printable>, e.g. ctrl+c, ctrl+d
//   - any single printable rune, e.g. "j", "/", "?"
func parseUITestKey(spec string) (tea.KeyPressMsg, error) {
	if spec == "" {
		return tea.KeyPressMsg{}, fmt.Errorf("uitest: empty key spec")
	}

	if named, ok := namedUITestKey(spec); ok {
		return named, nil
	}

	if rest, ok := strings.CutPrefix(spec, "ctrl+"); ok {
		r, err := singleUITestRune(rest)
		if err != nil {
			return tea.KeyPressMsg{}, fmt.Errorf("uitest: invalid ctrl chord %q: %w", spec, err)
		}
		return tea.KeyPressMsg(tea.Key{Code: r, Mod: tea.ModCtrl}), nil
	}

	r, err := singleUITestRune(spec)
	if err != nil {
		return tea.KeyPressMsg{}, fmt.Errorf("uitest: unknown key %q: %w", spec, err)
	}
	return tea.KeyPressMsg(tea.Key{Code: r, Text: spec}), nil
}

// namedUITestKey resolves the fixed set of named keys the harness supports.
// Space is intentionally created without Text so its String() reports "space",
// matching how production key handling sees the spacebar.
func namedUITestKey(spec string) (tea.KeyPressMsg, bool) {
	switch spec {
	case "enter":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}), true
	case "esc":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyEsc}), true
	case "tab":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}), true
	case "shift+tab":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift}), true
	case "backspace":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace}), true
	case "space":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeySpace}), true
	case "up":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}), true
	case "down":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}), true
	case "left":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft}), true
	case "right":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}), true
	case "home":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyHome}), true
	case "end":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyEnd}), true
	case "pgup":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}), true
	case "pgdown":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}), true
	default:
		return tea.KeyPressMsg{}, false
	}
}

// singleUITestRune returns the sole rune of s, erroring when s is empty, holds
// invalid UTF-8, or carries more than one rune.
func singleUITestRune(s string) (rune, error) {
	if s == "" {
		return 0, fmt.Errorf("empty")
	}
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && size <= 1 {
		return 0, fmt.Errorf("invalid UTF-8")
	}
	if size != len(s) {
		return 0, fmt.Errorf("expected a single character, got %q", s)
	}
	return r, nil
}
