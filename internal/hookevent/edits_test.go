package hookevent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func decodeForEdits(t *testing.T, payload string) HookPayload {
	t.Helper()
	decoded, err := DecodeHookPayload(strings.NewReader(payload))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return decoded
}

func TestEditedPathsByHarness(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		payload string
		want    []string
	}{
		{
			name:    "claude edit",
			payload: `{"hook_event_name":"PostToolUse","tool_name":"Edit","tool_input":{"file_path":"/repo/a.go","old_string":"x","new_string":"y"}}`,
			want:    []string{"/repo/a.go"},
		},
		{
			name:    "claude notebook",
			payload: `{"tool_name":"NotebookEdit","tool_input":{"notebook_path":"/repo/n.ipynb"}}`,
			want:    []string{"/repo/n.ipynb"},
		},
		{
			name: "codex apply_patch",
			payload: `{"tool_name":"apply_patch","tool_input":{"command":"*** Begin Patch\n*** Update File: internal/a.go\n@@\n-x\n+y\n` +
				`*** Add File: b.go\n+package b\n*** Delete File: c.go\n*** Update File: d.go\n*** Move to: e.go\n*** End Patch\n"}}`,
			want: []string{"internal/a.go", "b.go", "c.go", "d.go", "e.go"},
		},
		{
			name:    "codex bare patch string",
			payload: `{"tool_name":"apply_patch","tool_input":"*** Begin Patch\n*** Update File: a.go\n*** End Patch"}`,
			want:    []string{"a.go"},
		},
		{
			name:    "copilot args object",
			payload: `{"toolName":"edit","toolArgs":{"path":"/repo/a.go","old_str":"x"}}`,
			want:    []string{"/repo/a.go"},
		},
		{
			name:    "copilot args string",
			payload: `{"toolName":"create","toolArgs":"{\"path\":\"/repo/new.go\",\"file_text\":\"x\"}"}`,
			want:    []string{"/repo/new.go"},
		},
		{
			name:    "shell tools name no files",
			payload: `{"tool_name":"Bash","tool_input":{"command":"*** Update File: a.go","path":"/repo"}}`,
		},
		{
			name:    "read tools name no files",
			payload: `{"tool_name":"Read","tool_input":{"file_path":"/repo/a.go"}}`,
		},
		{
			name:    "missing input",
			payload: `{"tool_name":"Write"}`,
		},
		{
			name:    "unreadable input",
			payload: `{"tool_name":"Write","tool_input":42}`,
		},
		{
			name:    "duplicates and junk",
			payload: `{"tool_name":"apply_patch","tool_input":{"command":"*** Update File: a.go\n*** Update File: a.go\n*** Update File:   \n"}}`,
			want:    []string{"a.go"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := EditedPaths(decodeForEdits(t, tc.payload))
			if !slices.Equal(got, tc.want) {
				t.Fatalf("EditedPaths = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEditedPathsAreBounded(t *testing.T) {
	t.Parallel()
	var patch strings.Builder
	for i := range maxEditedPaths + 10 {
		patch.WriteString("*** Add File: f")
		patch.WriteString(strings.Repeat("x", i+1))
		patch.WriteString(".go\n")
	}
	input, _ := json.Marshal(map[string]string{"command": patch.String()})
	payload := decodeForEdits(t, `{"tool_name":"apply_patch","tool_input":`+string(input)+`}`)
	if got := EditedPaths(payload); len(got) != maxEditedPaths {
		t.Fatalf("len = %d, want %d", len(got), maxEditedPaths)
	}
}

func TestEditedPathsSurviveCompaction(t *testing.T) {
	t.Parallel()
	payload := decodeForEdits(t, `{"hook_event_name":"PostToolUse","tool_name":"Write","tool_input":{"file_path":"/repo/big.go","content":"`+
		strings.Repeat("x", 2048)+`"}}`)
	compact, err := CompactHookPayload(payload)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(compact), "xxxx") {
		t.Fatalf("compact payload kept tool content: %s", compact)
	}
	if got := EditedPaths(decodeForEdits(t, string(compact))); !slices.Equal(got, []string{"/repo/big.go"}) {
		t.Fatalf("EditedPaths after compaction = %q", got)
	}
}

func TestResolveEditedPaths(t *testing.T) {
	t.Parallel()
	got := ResolveEditedPaths([]string{"a.go", "/abs/b.go", "./a.go", "../x/c.go"}, "/repo/sub")
	want := []string{"/repo/sub/a.go", "/abs/b.go", "/repo/x/c.go"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := ResolveEditedPaths([]string{"a.go", "/abs/b.go"}, ""); !slices.Equal(got, []string{"/abs/b.go"}) {
		t.Fatalf("relative path without cwd kept: %q", got)
	}
}
