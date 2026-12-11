package tui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Suppress the live dashboard's startup commands while exercising Bubble Tea's
// actual terminal decoder and the dashboard's normal Update and View.
type pickerTerminalFixture struct{ Model }

func (pickerTerminalFixture) Init() tea.Cmd { return nil }

func TestDirectoryPromptTerminalInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// d opens the prefilled path, Ctrl+U cuts it, terminal paste inserts the
	// replacement, and Ctrl+B moves inside it before the second paste.
	input := "d\x15\x1b[200~/tmp/ab\x1b[201~\x02\x1b[200~ café \x1b[201~\x03"
	program := tea.NewProgram(pickerTerminalFixture{pickerModel(t)}, tea.WithContext(ctx),
		tea.WithInput(strings.NewReader(input)), tea.WithOutput(io.Discard), tea.WithoutRenderer())
	result, err := program.Run()
	if err != nil {
		t.Fatal(err)
	}
	m := result.(Model)
	if !m.pickerDirMode || m.pickerDirValue != "/tmp/a café b" {
		t.Fatalf("directory after terminal input = %q, open = %t", m.pickerDirValue, m.pickerDirMode)
	}
	if got := stripAnsi(renderPickerList(m, 0)); !strings.Contains(got, "/tmp/a café █b") {
		t.Fatalf("directory caret missing from picker:\n%s", got)
	}
}

func TestDashboardPromptEditingAndPaste(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      Mode
		value     func(Model) string
		multiline bool
	}{
		{"session filter", ModeSearch, func(m Model) string { return m.filterText }, false},
		{"launcher filter", ModePicker, func(m Model) string { return m.pickerFilter }, false},
		{"past sessions", ModeSessionSearch, func(m Model) string { return m.sessionQuery }, false},
		{"plans", ModePlanSearch, func(m Model) string { return m.planQuery }, false},
		{"palette", ModeCommandPalette, func(m Model) string { return m.commandQuery }, false},
		{"chip filter", ModeChipPicker, func(m Model) string { return m.chipPickerQuery }, false},
		{"project filter", ModeProjectSwitcher, func(m Model) string { return m.projectSwitcherQuery }, false},
		{"worktrees", ModeWorktrees, func(m Model) string { return m.worktreeFilter }, false},
		{"review note", ModeReviewNote, func(m Model) string { return m.reviewEditor.Input.Draft }, false},
		{"send", ModeSend, func(m Model) string { return m.send.Draft }, true},
		{"ASL reply", ModeASLResponse, func(m Model) string { return string(m.aslResponse.Draft()) }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testModelWithSessions()
			m.mode = tc.mode
			m.pickerSearchMode, m.sessionSearchMode, m.planSearchMode = true, true, true
			m.chipPickerSearchMode, m.projectSwitcherSearch, m.worktreeFilterMode = true, true, true
			m.aslResponse.Active, m.send.Active = true, true
			step := func(msg tea.Msg) { next, _ := m.Update(msg); m = next.(Model) }
			step(tea.PasteMsg{Content: "enter"})
			if got := tc.value(m); got != "enter" {
				t.Fatalf("pasting a key name inserted %q", got)
			}
			step(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
			step(tea.PasteMsg{Content: "abcd"})
			step(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
			step(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
			step(tea.PasteMsg{Content: "esc\nenter"})
			want := "esc enterd"
			if tc.multiline {
				want = "esc\nenterd"
			}
			if got := tc.value(m); got != want || m.mode != tc.mode {
				t.Fatalf("after editing and paste got %q in mode %v, want %q in mode %v", got, m.mode, want, tc.mode)
			}
		})
	}
}

func TestPasteDoesNotActivateNavigationOrButtons(t *testing.T) {
	m := pickerModel(t)
	m.aslResponse.Active, m.aslResponse.FocusButtons = true, true
	for _, mode := range []Mode{ModeList, ModePicker, ModeASLResponse} {
		m.mode = mode
		updated, cmd := m.Update(tea.PasteMsg{Content: "enter"})
		got := updated.(Model)
		if got.mode != mode || cmd != nil || got.aslResponse.Draft() != "" || got.pickerFilter != "" {
			t.Fatalf("paste was acted on outside a text field in %v", mode)
		}
	}
}

func TestDirectoryCompletionKeepsSuffixAndIgnoresMovedCursor(t *testing.T) {
	m := pressKey(pickerModel(t), "d")
	m.pickerSessions[m.pickerDirIdx].Directory = t.TempDir()
	if err := os.Mkdir(filepath.Join(m.pickerSessions[m.pickerDirIdx].Directory, "folder"), 0o755); err != nil {
		t.Fatal(err)
	}
	m = pressKey(m, "ctrl+u")
	next, _ := m.Update(tea.PasteMsg{Content: "fochild"})
	m = next.(Model)
	m = pressKey(m, "home")
	m = pressKey(pressKey(m, "right"), "right")
	next, complete := m.Update(keyPress("tab"))
	m = next.(Model)
	completed := complete()
	moved := pressKey(m, "left")
	next, _ = moved.Update(completed)
	if got := next.(Model).pickerDirValue; got != "fochild" {
		t.Fatalf("stale completion applied: %q", got)
	}
	next, _ = m.Update(completed)
	m = next.(Model)
	if got := stripAnsi(renderPickerList(m, 0)); !strings.Contains(got, "dir: folder/█child") {
		t.Fatalf("completion lost suffix or caret:\n%s", got)
	}
}
