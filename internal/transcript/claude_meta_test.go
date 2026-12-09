package transcript

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/harness"
)

func TestClaudeReader_TitlePrefersTheOperatorsLatestName(t *testing.T) {
	t.Parallel()

	const prompt = `{"type":"user","message":{"role":"user","content":"Tighten the parser"},"timestamp":"2026-05-24T17:37:46.000Z","cwd":"/tmp/p"}`
	const aiFirst = `{"type":"ai-title","aiTitle":"Parser work","sessionId":"s"}`
	const aiLater = `{"type":"ai-title","aiTitle":"Parser tightening","sessionId":"s"}`
	const custom = `{"type":"custom-title","customTitle":"My parser","sessionId":"s"}`
	const blank = `{"type":"custom-title","customTitle":"  ","sessionId":"s"}`

	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		{"no title", []string{prompt}, ""},
		{"latest generated title", []string{aiFirst, prompt, aiLater}, "Parser tightening"},
		{"operator name outranks generated", []string{custom, prompt, aiLater}, "My parser"},
		{"blank name is no name", []string{aiFirst, blank, prompt}, "Parser work"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeTranscript(t, filepath.Join(root, "projects", "-tmp-p", "s.jsonl"), strings.Join(tc.lines, "\n")+"\n")
			metas, err := NewClaudeReader().Discover(root, DiscoverOptions{})
			if err != nil || len(metas) != 1 {
				t.Fatalf("Discover = %d sessions, %v; want 1", len(metas), err)
			}
			m := metas[0]
			if m.Title != tc.want || m.Snippet != "Tighten the parser" || m.ReaderVersion != claudeReaderVersion {
				t.Fatalf("Title, Snippet, ReaderVersion = %q, %q, %d; want %q, the prompt, %d", m.Title, m.Snippet, m.ReaderVersion, tc.want, claudeReaderVersion)
			}
		})
	}
}

func TestClaudeCacheFromBeforeTitlesIsReparsed(t *testing.T) {
	t.Parallel()

	if !claudeCachePredatesRules(SessionMeta{Harness: harness.Claude, Snippet: "Tighten the parser"}) {
		t.Fatal("a Claude entry with no ReaderVersion predates titles and must be reparsed once")
	}
	if claudeCachePredatesRules(SessionMeta{Harness: harness.Claude, Snippet: "Tighten the parser", ReaderVersion: claudeReaderVersion}) {
		t.Fatal("a current Claude entry must be read from the cache")
	}
	if claudeCachePredatesRules(SessionMeta{Harness: harness.Codex, Snippet: "Tighten the parser"}) {
		t.Fatal("the Claude reader version must not reparse other harnesses")
	}
}

func TestSessionMetaSummaryPrefersTitle(t *testing.T) {
	t.Parallel()

	if got := (SessionMeta{Snippet: "prompt", Title: "title"}).Summary(); got != "title" {
		t.Fatalf("Summary = %q, want the title", got)
	}
	if got := (SessionMeta{Snippet: "prompt"}).Summary(); got != "prompt" {
		t.Fatalf("Summary = %q, want the opening prompt with no title", got)
	}
}

// The ending is the agent's last prose reply. A later turn that only called a
// tool or only thought says nothing about how the conversation closed, and a
// user prompt after the last reply does not replace it.
func TestClaudeReader_EndingIsTheLastProseReply(t *testing.T) {
	t.Parallel()

	lines := []string{
		`{"type":"user","message":{"role":"user","content":"Tighten the parser"},"timestamp":"2026-05-24T17:37:46.000Z","cwd":"/tmp/p"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Looking at it."}]},"timestamp":"2026-05-24T17:37:47.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"secret plan"},{"type":"text","text":"Committed the fix.\n\nAll   tests pass."}]},"timestamp":"2026-05-24T17:37:48.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","name":"Bash","input":{}}]},"timestamp":"2026-05-24T17:37:49.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"done"}]},"timestamp":"2026-05-24T17:37:50.000Z"}`,
		`{"type":"user","message":{"role":"user","content":"thanks"},"timestamp":"2026-05-24T17:37:51.000Z"}`,
	}
	root := t.TempDir()
	writeTranscript(t, filepath.Join(root, "projects", "-tmp-p", "s.jsonl"), strings.Join(lines, "\n")+"\n")
	metas, err := NewClaudeReader().Discover(root, DiscoverOptions{})
	if err != nil || len(metas) != 1 {
		t.Fatalf("Discover = %d sessions, %v; want 1", len(metas), err)
	}
	if got, want := metas[0].Ending, "Committed the fix. All tests pass."; got != want {
		t.Fatalf("Ending = %q; want %q", got, want)
	}
}

// The message count is the prompts and replies with prose, the same messages
// session show --last prints. Tool calls, tool results, and turns that only
// thought are records of their own in a Claude transcript and are left out.
func TestClaudeReader_MessageCountLeavesOutToolRecords(t *testing.T) {
	t.Parallel()

	lines := []string{
		`{"type":"user","message":{"role":"user","content":"Tighten the parser"},"timestamp":"2026-05-24T17:37:46.000Z","cwd":"/tmp/p"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]},"timestamp":"2026-05-24T17:37:47.000Z"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]},"timestamp":"2026-05-24T17:37:48.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"done"}]},"timestamp":"2026-05-24T17:37:49.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Fixed it."}]},"timestamp":"2026-05-24T17:37:50.000Z"}`,
	}
	root := t.TempDir()
	path := filepath.Join(root, "projects", "-tmp-p", "s.jsonl")
	writeTranscript(t, path, strings.Join(lines, "\n")+"\n")
	metas, err := NewClaudeReader().Discover(root, DiscoverOptions{})
	if err != nil || len(metas) != 1 {
		t.Fatalf("Discover = %d sessions, %v; want 1", len(metas), err)
	}
	if got := metas[0].MessageCount; got != 2 {
		t.Fatalf("MessageCount = %d, want 2 (the prompt and the prose reply)", got)
	}
	messages, err := NewClaudeReader().ReadMessages(path)
	if err != nil {
		t.Fatal(err)
	}
	shown := 0
	for _, message := range messages {
		if text, ok := message.TextForHandoff(); ok && strings.TrimSpace(text) != "" {
			shown++
		}
	}
	if shown != metas[0].MessageCount {
		t.Fatalf("MessageCount = %d, but %d messages have text to show", metas[0].MessageCount, shown)
	}
}

func TestOutdatedReaderCacheIsReparsedForEveryHarness(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		harness string
		current int
	}{
		{harness.Claude, claudeReaderVersion},
		{harness.Codex, codexReaderVersion},
		{harness.Copilot, copilotReaderVersion},
	} {
		if !cachePredatesRules(SessionMeta{Harness: tc.harness, Snippet: "x", ReaderVersion: tc.current - 1}) {
			t.Errorf("%s entry from an older reader must be reparsed once", tc.harness)
		}
		if cachePredatesRules(SessionMeta{Harness: tc.harness, Snippet: "x", ReaderVersion: tc.current}) {
			t.Errorf("current %s entry must be read from the cache", tc.harness)
		}
	}
}

// A background task's <task-notification> is written as a user record, but
// Claude Code wrote it, not the operator: it is not counted, summarized, handed
// off, or matched as the operator's words, and stays searchable as harness
// text.
func TestClaudeReader_TaskNotificationIsNotAPrompt(t *testing.T) {
	t.Parallel()

	notice := "<task-notification>\n<task-id>a1</task-id>\n<summary>Agent \"Audit\" finished</summary>\n<result>All clear</result>\n</task-notification>"
	encoded, err := json.Marshal(notice)
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"user","message":{"role":"user","content":` + string(encoded) + `},"origin":{"kind":"task-notification","producer":"session-task"},"promptSource":"system","timestamp":"2026-05-24T17:37:45.000Z","cwd":"/tmp/p"}`,
		`{"type":"user","message":{"role":"user","content":"Tighten the parser"},"origin":{"kind":"human"},"promptSource":"typed","timestamp":"2026-05-24T17:37:46.000Z"}`,
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Fixed it."}]},"timestamp":"2026-05-24T17:37:50.000Z"}`,
	}
	root := t.TempDir()
	path := filepath.Join(root, "projects", "-tmp-p", "s.jsonl")
	writeTranscript(t, path, strings.Join(lines, "\n")+"\n")
	metas, err := NewClaudeReader().Discover(root, DiscoverOptions{})
	if err != nil || len(metas) != 1 {
		t.Fatalf("Discover = %d sessions, %v; want 1", len(metas), err)
	}
	if got := metas[0]; got.MessageCount != 2 || got.Snippet != "Tighten the parser" {
		t.Fatalf("MessageCount, Snippet = %d, %q; want 2 and the typed prompt", got.MessageCount, got.Snippet)
	}
	messages, err := NewClaudeReader().ReadMessages(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 {
		t.Fatalf("ReadMessages = %d messages, want 3", len(messages))
	}
	got := messages[0]
	if got.Role != "system" {
		t.Fatalf("notice role = %q, want system", got.Role)
	}
	if _, ok := got.TextForHandoff(); ok {
		t.Fatal("a task notification must not be handed off as a conversation message")
	}
	if text := got.SearchTextForSource("user"); text != "" {
		t.Fatalf("user-source text = %q, want none", text)
	}
	if text := got.SearchTextForSource("harness"); !strings.Contains(text, "All clear") {
		t.Fatalf("harness-source text = %q, want the notification", text)
	}
}

// An origin of a shape the reader does not expect costs only the notice
// check, never the record.
func TestClaudeReader_UnexpectedOriginKeepsTheRecord(t *testing.T) {
	t.Parallel()

	line := `{"type":"user","message":{"role":"user","content":"Tighten the parser"},"origin":"human","timestamp":"2026-05-24T17:37:46.000Z","cwd":"/tmp/p"}`
	root := t.TempDir()
	path := filepath.Join(root, "projects", "-tmp-p", "s.jsonl")
	writeTranscript(t, path, line+"\n")
	metas, err := NewClaudeReader().Discover(root, DiscoverOptions{})
	if err != nil || len(metas) != 1 {
		t.Fatalf("Discover = %d sessions, %v; want 1", len(metas), err)
	}
	if got := metas[0]; got.MessageCount != 1 || got.Snippet != "Tighten the parser" {
		t.Fatalf("MessageCount, Snippet = %d, %q; want 1 and the prompt", got.MessageCount, got.Snippet)
	}
}
