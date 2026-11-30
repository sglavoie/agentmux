package hooks

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// restoreCodexTrustedOrder repairs the group moves made by older hook syncs.
// No trust records are written: an event is reordered only when every command
// has one unique, exact-definition approval at its destination index.
func restoreCodexTrustedOrder(homeDir, path string, data []byte) ([]byte, error) {
	settings, err := readCodexSettings(filepath.Join(homeDir, "config.toml"))
	if err != nil {
		return nil, err
	}
	if len(settings.Hooks.State) == 0 {
		return data, nil
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	var events map[string]json.RawMessage
	if err := json.Unmarshal(file["hooks"], &events); err != nil {
		return nil, err
	}
	changed := false
	for event, raw := range events {
		var groups []codexRawHookGroup
		if json.Unmarshal(raw, &groups) != nil || len(groups) < 2 {
			continue
		}
		var original []json.RawMessage
		if err := json.Unmarshal(raw, &original); err != nil {
			return nil, err
		}
		ordered := make([]json.RawMessage, len(groups))
		managed, complete, moved := false, true, false
		for index, group := range groups {
			if len(group.Hooks) != 1 || group.Hooks[0].Type != "command" {
				complete = false
				break
			}
			handler := group.Hooks[0]
			managed = managed || strings.Contains(handler.Command, " hook-indicator "+event+" --harness=codex")
			hash := codexDefinitionHash(event, group.Matcher, handler)
			destination := -1
			for candidate := range groups {
				key := fmt.Sprintf("%s:%s:%d:0", canonical, eventSnakeCase(event), candidate)
				if settings.Hooks.State[key].TrustedHash != hash {
					continue
				}
				if destination >= 0 {
					complete = false // Ambiguous approvals cannot establish an order.
					break
				}
				destination = candidate
			}
			if !complete || destination < 0 || ordered[destination] != nil {
				complete = false
				break
			}
			ordered[destination] = original[index]
			moved = moved || destination != index
		}
		if !managed || !complete || !moved {
			continue
		}
		encoded, err := json.Marshal(ordered)
		if err != nil {
			return nil, err
		}
		events[event] = encoded
		changed = true
	}
	if !changed {
		return data, nil
	}
	encoded, err := json.Marshal(events)
	if err != nil {
		return nil, err
	}
	file["hooks"] = encoded
	encoded, err = json.MarshalIndent(file, "", "  ")
	return append(encoded, '\n'), err
}
