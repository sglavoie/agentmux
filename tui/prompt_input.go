package tui

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sglavoie/agentmux/tui/textedit"
)

// A paste has text and no key, even if the clipboard contains "enter" or "esc".
type promptInput struct{ key, text string }

func promptKey(msg tea.KeyPressMsg) promptInput {
	key, text := msg.String(), msg.Key().Text
	if msg.Mod == tea.ModCtrl {
		key, text = msg.Keystroke(), ""
	} else if key == keySpace {
		text = " "
	}
	return promptInput{key, text}
}

func (in promptInput) edit(state *textedit.State, value *string, multiline bool) bool {
	before := *value
	if in.text != "" {
		state.Insert(value, in.text, multiline)
	} else {
		state.Edit(value, in.key)
	}
	return before != *value
}

func (m *Model) resetPrompt() { m.prompt = textedit.State{} }

func (m Model) focusedPrompt() func(promptInput) (tea.Model, tea.Cmd) {
	switch {
	case m.mode == ModePicker && m.pickerDirMode:
		return m.handlePickerDirKey
	case m.mode == ModePicker && m.pickerSearchMode:
		return m.handlePickerSearchKey
	case m.mode == ModeSearch:
		return m.handleSearchKey
	case m.mode == ModeSessionSearch && m.sessionSearchMode:
		return m.handleSessionSearchTextKey
	case m.mode == ModePlanSearch && m.planSearchMode:
		return m.handlePlanSearchTextKey
	case m.mode == ModeCommandPalette:
		return m.handleCommandPaletteKey
	case m.mode == ModeChipPicker && m.chipPickerSearchMode:
		return m.handleChipPickerSearchKey
	case m.mode == ModeProjectSwitcher && m.projectSwitcherSearch:
		return m.handleProjectSwitcherSearchKey
	case m.mode == ModeWorktrees && m.worktreeFilterMode:
		return m.handleWorktreeFilterKey
	case m.mode == ModeASLResponse:
		return m.handleASLResponseKey
	}
	return nil
}
