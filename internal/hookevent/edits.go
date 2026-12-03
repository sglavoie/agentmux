package hookevent

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

// maxEditedPaths bounds how many file paths one tool call may report. A patch
// touching more files than this is still recorded, by its first paths only, so
// a pathological payload cannot grow the daemon's per-session edit set.
const maxEditedPaths = 32

// maxEditedPathBytes drops a path no file system would accept, which is the
// only free text the edit extraction forwards.
const maxEditedPathBytes = 4096

// editTools names the file-writing tools of every supported harness, folded to
// lower case. Claude uses Edit/Write/MultiEdit/NotebookEdit, Codex routes every
// file change through apply_patch, and Copilot's editor tools are edit, create,
// and str_replace_editor. Shell tools are absent on purpose: a command line
// does not say which files it writes.
var editTools = map[string]bool{
	"edit":               true,
	"multiedit":          true,
	"write":              true,
	"notebookedit":       true,
	"apply_patch":        true,
	"applypatch":         true,
	"create":             true,
	"str_replace_editor": true,
	"str_replace":        true,
	"write_file":         true,
	"create_file":        true,
	"edit_file":          true,
}

// pathKeys are the tool-input fields that name the file a tool writes.
var pathKeys = []string{"file_path", "filePath", "notebook_path", "notebookPath", "path"}

// patchKeys are the tool-input fields that may carry apply_patch text.
var patchKeys = []string{"command", "patch", "input"}

// patchHeaders introduce a file in apply_patch text.
var patchHeaders = []string{"*** Update File:", "*** Add File:", "*** Delete File:", "*** Move to:"}

// IsEditTool reports whether a tool name is one of the harness file-writing
// tools whose payload names the files it changes.
func IsEditTool(toolName string) bool {
	return editTools[strings.ToLower(strings.TrimSpace(toolName))]
}

// EditedPaths returns the files a file-writing tool call changes, as the
// payload names them: absolute, or relative to the payload's cwd. It returns
// nil for any other tool, and for a payload whose input it cannot read. A
// compacted payload carries the paths already extracted by the hook client.
func EditedPaths(payload HookPayload) []string {
	if payload.EditedPathsHint != "" {
		var hint []string
		if err := json.Unmarshal([]byte(payload.EditedPathsHint), &hint); err != nil {
			return nil
		}
		return boundEditedPaths(hint)
	}
	if !IsEditTool(payload.EffectiveToolName()) {
		return nil
	}
	input := payload.effectiveToolInput()
	if input == nil {
		return nil
	}
	var paths []string
	for _, key := range pathKeys {
		if value, ok := input[key].(string); ok {
			paths = append(paths, value)
		}
	}
	for _, key := range patchKeys {
		if value, ok := input[key].(string); ok {
			paths = append(paths, patchPaths(value)...)
		}
	}
	return boundEditedPaths(paths)
}

// ResolveEditedPaths makes edited paths absolute and clean. A relative path is
// read against cwd; with no absolute cwd a relative path is dropped, because a
// guess could match an unrelated checkout.
func ResolveEditedPaths(paths []string, cwd string) []string {
	cwd = strings.TrimSpace(cwd)
	var out []string
	seen := map[string]bool{}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			if !filepath.IsAbs(cwd) {
				continue
			}
			path = filepath.Join(cwd, path)
		}
		path = filepath.Clean(path)
		if seen[path] {
			continue
		}
		seen[path] = true
		out = append(out, path)
	}
	return out
}

// effectiveToolInput decodes tool_input (Claude, Codex) or toolArgs (Copilot).
// Copilot may send its arguments as a JSON object or as a string holding one.
// apply_patch input may also be the bare patch text.
func (p HookPayload) effectiveToolInput() map[string]any {
	for _, raw := range []RawJSON{p.ToolInput, p.ToolInputCamel, p.ToolArgs} {
		if raw == "" {
			continue
		}
		var object map[string]any
		if err := json.Unmarshal([]byte(raw), &object); err == nil {
			return object
		}
		var text string
		if err := json.Unmarshal([]byte(raw), &text); err != nil {
			continue
		}
		if err := json.Unmarshal([]byte(text), &object); err == nil {
			return object
		}
		return map[string]any{"input": text}
	}
	return nil
}

// patchPaths reads the file headers of apply_patch text. A rename contributes
// both its source and its destination.
func patchPaths(patch string) []string {
	var paths []string
	for _, line := range strings.Split(patch, "\n") {
		line = strings.TrimSpace(line)
		for _, header := range patchHeaders {
			if rest, ok := strings.CutPrefix(line, header); ok {
				paths = append(paths, strings.TrimSpace(rest))
				break
			}
		}
	}
	return paths
}

func boundEditedPaths(paths []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" || len(path) > maxEditedPathBytes || strings.ContainsAny(path, "\x00\n\r") || seen[path] {
			continue
		}
		seen[path] = true
		out = append(out, path)
		if len(out) == maxEditedPaths {
			break
		}
	}
	return out
}
