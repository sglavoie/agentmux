package transcript

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/harness"
)

func TestHistoryBoundsExcerptsAndReportsLocation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	home := filepath.Join(root, "claude-home")
	dir := filepath.Join(root, "projects", "bounded")
	path := filepath.Join(home, "projects", "-bounded", "bounded-session.jsonl")

	var lines []string
	for i := range 6 {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		lines = append(lines, `{"type":"`+role+`","timestamp":"2026-08-01T10:0`+string(rune('0'+i))+
			`:00.000Z","sessionId":"bounded-session","cwd":"`+dir+
			`","message":{"role":"`+role+`","content":[{"type":"text","text":"`+strings.Repeat("x", 50)+`"}]}}`)
	}
	writeTranscript(t, path, strings.Join(lines, "\n")+"\n")

	cfg := &config.Config{Profiles: []config.Account{{
		Name: "work", Harness: harness.Claude, HomeDir: home,
	}}}
	readers := map[string]Reader{harness.Claude: NewClaudeReader()}

	result, err := History(cfg, readers, newDirectoryAuthorizer(dir), HistoryRequest{
		Limits: HistoryLimits{Messages: 2, ExcerptChars: 10},
	})
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(result.Conversations) != 1 {
		t.Fatalf("Conversations = %d, want 1", len(result.Conversations))
	}
	conv := result.Conversations[0]
	if conv.MessageCount != 6 {
		t.Fatalf("MessageCount = %d, want 6", conv.MessageCount)
	}
	if !conv.Truncated {
		t.Fatal("Truncated = false, want true: four messages were dropped")
	}
	if len(conv.Excerpts) != 2 {
		t.Fatalf("Excerpts = %d, want 2", len(conv.Excerpts))
	}
	// The tail is what an incident is about, and each excerpt says where in the
	// conversation it came from.
	if conv.Excerpts[0].Index != 4 || conv.Excerpts[1].Index != 5 {
		t.Fatalf("excerpt indices = %d,%d, want 4,5", conv.Excerpts[0].Index, conv.Excerpts[1].Index)
	}
	if conv.Excerpts[0].Role != "user" || conv.Excerpts[1].Role != "assistant" {
		t.Fatalf("excerpt roles = %q,%q, want user,assistant", conv.Excerpts[0].Role, conv.Excerpts[1].Role)
	}
	if conv.Excerpts[1].Timestamp.IsZero() {
		t.Fatal("excerpt timestamp is zero")
	}
	for _, excerpt := range conv.Excerpts {
		if len([]rune(excerpt.Text)) != 10 || !excerpt.Truncated {
			t.Fatalf("excerpt text = %q (truncated=%v), want 10 runes and truncated", excerpt.Text, excerpt.Truncated)
		}
	}
	if conv.SessionClass == "" {
		t.Fatal("SessionClass is empty; the answer must classify the session")
	}
	if result.Limits.Messages != 2 || result.Limits.ExcerptChars != 10 || result.Limits.Conversations != DefaultHistoryConversations {
		t.Fatalf("reported limits = %+v, want the applied bounds", result.Limits)
	}
}

func TestHistoryLimitsNormalizeAndClamp(t *testing.T) {
	t.Parallel()

	zero := HistoryLimits{}.Normalized()
	if zero.Conversations != DefaultHistoryConversations || zero.Messages != DefaultHistoryMessages || zero.ExcerptChars != DefaultHistoryExcerptChars {
		t.Fatalf("zero limits normalized to %+v, want the defaults", zero)
	}
	huge := HistoryLimits{Conversations: 1 << 20, Messages: 1 << 20, ExcerptChars: 1 << 20}.Normalized()
	if huge.Conversations != MaxHistoryConversations || huge.Messages != MaxHistoryMessages || huge.ExcerptChars != MaxHistoryExcerptChars {
		t.Fatalf("oversized limits clamped to %+v, want the ceilings", huge)
	}
}

func TestHistoryTruncatesAtTheConversationBoundWithoutReadingTheRest(t *testing.T) {
	t.Parallel()

	corpus := stageClaudeCorpus(t)
	// Both conversations are authorized; only one fits the bound. The one that
	// does not fit must not be opened.
	newest := corpus.allowedPath
	oldest := corpus.excludedPath
	if err := os.Chtimes(oldest, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if err := os.Chtimes(newest, time.Now(), time.Now()); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	reader := newGuardedReader(t, NewClaudeReader(), oldest)
	result, err := History(corpus.cfg, map[string]Reader{harness.Claude: reader},
		newDirectoryAuthorizer(corpus.allowedDir, corpus.excludedDir),
		HistoryRequest{Limits: HistoryLimits{Conversations: 1}})
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if len(result.Conversations) != 1 || result.Conversations[0].ID != "allowed-session" {
		t.Fatalf("Conversations = %+v, want only the newest", result.Conversations)
	}
	if !result.Truncated {
		t.Fatal("Truncated = false, want true: an admitted conversation was dropped")
	}
}

func TestHistoryFiltersByHarnessAndSince(t *testing.T) {
	t.Parallel()

	corpus := stageClaudeCorpus(t)
	readers := map[string]Reader{harness.Claude: newGuardedReader(t, NewClaudeReader(), corpus.allowedPath, corpus.excludedPath)}

	result, err := History(corpus.cfg, readers, newDirectoryAuthorizer(corpus.allowedDir), HistoryRequest{
		Harnesses: []string{harness.Codex},
	})
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if result.Examined != 0 || len(result.Conversations) != 0 {
		t.Fatalf("harness filter admitted %d conversations, want 0", len(result.Conversations))
	}

	result, err = History(corpus.cfg, readers, newDirectoryAuthorizer(corpus.allowedDir), HistoryRequest{
		Since: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	if result.Examined != 0 {
		t.Fatalf("since filter examined %d conversations, want 0", result.Examined)
	}
}

// --- metadata discovery -----------------------------------------------------

// The candidate a decision is taken on must contain no message content at all.
// This asserts the whole serialized candidate rather than a chosen field, so a
// future field that happened to carry content would fail here.
func TestDiscoverMetadataYieldsNoMessageContent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	claudeHome := filepath.Join(root, "claude-home")
	writeTranscript(t, filepath.Join(claudeHome, "projects", "-work", "claude-session.jsonl"),
		claudeTranscript("claude-session", "/work/repo", secretBody))

	codexHome := filepath.Join(root, "codex-home")
	writeTranscript(t, filepath.Join(codexHome, "sessions", "2026", "08", "01",
		"rollout-2026-08-01T10-00-00-codex-session.jsonl"), strings.Join([]string{
		`{"timestamp":"2026-08-01T10:00:00.000Z","type":"session_meta","payload":{"id":"codex-session","timestamp":"2026-08-01T10:00:00.000Z","cwd":"/work/repo","originator":"codex-tui"}}`,
		`{"timestamp":"2026-08-01T10:00:02.000Z","type":"event_msg","payload":{"type":"user_message","message":"` + secretBody + `"}}`,
		`{"timestamp":"2026-08-01T10:00:04.000Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"` + secretBody + `"}]}}`,
	}, "\n")+"\n")

	copilotHome := filepath.Join(root, "copilot-home")
	writeTranscript(t, filepath.Join(copilotHome, "session-state", "copilot-session", "events.jsonl"), strings.Join([]string{
		`{"type":"session.start","timestamp":"2026-08-01T10:00:00.000Z","data":{"sessionId":"copilot-session","startTime":"2026-08-01T10:00:00.000Z","context":{"cwd":"/work/repo"}}}`,
		`{"type":"user.message","timestamp":"2026-08-01T10:00:02.000Z","data":{"content":"` + secretBody + `"}}`,
		`{"type":"assistant.message","timestamp":"2026-08-01T10:00:04.000Z","data":{"content":"` + secretBody + `"}}`,
	}, "\n")+"\n")

	cases := []struct {
		name       string
		discoverer MetadataDiscoverer
		home       string
		wantID     string
	}{
		{"claude", NewClaudeReader(), claudeHome, "claude-session"},
		{"codex", NewCodexReader(), codexHome, "codex-session"},
		{"copilot", NewCopilotReader(), copilotHome, "copilot-session"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			candidates, err := tc.discoverer.DiscoverMetadata(tc.home, MetadataOptions{})
			if err != nil {
				t.Fatalf("DiscoverMetadata: %v", err)
			}
			if len(candidates) != 1 {
				t.Fatalf("candidates = %d, want 1", len(candidates))
			}
			candidate := candidates[0]
			if candidate.ID != tc.wantID {
				t.Fatalf("ID = %q, want %q", candidate.ID, tc.wantID)
			}
			dir, single := candidate.Directory()
			if !single || dir != "/work/repo" {
				t.Fatalf("Directory() = %q,%v, want /work/repo,true", dir, single)
			}
			if candidate.FileSize == 0 || candidate.FileModTime.IsZero() {
				t.Fatalf("candidate is missing file metadata: %+v", candidate)
			}
			encoded, err := json.Marshal(candidate)
			if err != nil {
				t.Fatalf("marshal candidate: %v", err)
			}
			if strings.Contains(string(encoded), secretBody) {
				t.Fatalf("candidate carries message content: %s", encoded)
			}
		})
	}
}

// A Codex conversation that changed directory mid-run writes a turn_context per
// turn, and the metadata scan must see every one of them. Stopping at the first
// identity record would report a mixed-project conversation as single-project
// and authorize it against a directory covering only part of its content.
func TestDiscoverMetadataSeesEveryWorkingDirectory(t *testing.T) {
	t.Parallel()

	home := filepath.Join(t.TempDir(), "codex-home")
	writeTranscript(t, filepath.Join(home, "sessions", "2026", "08", "01",
		"rollout-2026-08-01T10-00-00-moved-session.jsonl"), strings.Join([]string{
		`{"timestamp":"2026-08-01T10:00:00.000Z","type":"session_meta","payload":{"id":"moved-session","timestamp":"2026-08-01T10:00:00.000Z","cwd":"/work/first","originator":"codex-tui"}}`,
		`{"timestamp":"2026-08-01T10:00:02.000Z","type":"event_msg","payload":{"type":"user_message","message":"` + secretBody + `"}}`,
		`{"timestamp":"2026-08-01T10:05:00.000Z","type":"turn_context","payload":{"cwd":"/work/second","approval_policy":"on-request"}}`,
	}, "\n")+"\n")

	candidates, err := NewCodexReader().DiscoverMetadata(home, MetadataOptions{})
	if err != nil {
		t.Fatalf("DiscoverMetadata: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(candidates))
	}
	if got := candidates[0].Directories; len(got) != 2 || got[0] != "/work/first" || got[1] != "/work/second" {
		t.Fatalf("Directories = %v, want both directories in first-seen order", got)
	}
	if _, single := candidates[0].Directory(); single {
		t.Fatal("Directory() reported a single directory for a conversation that moved")
	}
}

func TestClaudeDiscoverMetadataFallsBackToTheEncodedDirectory(t *testing.T) {
	t.Parallel()

	home := filepath.Join(t.TempDir(), "claude-home")
	// No record carries a cwd, so the encoded project directory name is the only
	// identity available.
	writeTranscript(t, filepath.Join(home, "projects", "-Users-dev-projects-foo", "fallback-session.jsonl"),
		`{"type":"user","timestamp":"2026-08-01T10:00:00.000Z","message":{"role":"user","content":"`+secretBody+`"}}`+"\n")

	candidates, err := NewClaudeReader().DiscoverMetadata(home, MetadataOptions{})
	if err != nil {
		t.Fatalf("DiscoverMetadata: %v", err)
	}
	if len(candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(candidates))
	}
	if candidates[0].ID != "fallback-session" {
		t.Fatalf("ID = %q, want the filename stem", candidates[0].ID)
	}
	dir, single := candidates[0].Directory()
	if !single || dir != "/Users/dev/projects/foo" {
		t.Fatalf("Directory() = %q,%v, want the decoded directory", dir, single)
	}
}

func TestDiscoverMetadataOnAbsentHomeIsEmpty(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "absent")
	for name, discoverer := range map[string]MetadataDiscoverer{
		"claude":  NewClaudeReader(),
		"codex":   NewCodexReader(),
		"copilot": NewCopilotReader(),
	} {
		candidates, err := discoverer.DiscoverMetadata(missing, MetadataOptions{})
		if err != nil {
			t.Fatalf("%s DiscoverMetadata on absent home: %v", name, err)
		}
		if len(candidates) != 0 {
			t.Fatalf("%s returned %d candidates for an absent home", name, len(candidates))
		}
		empty, err := discoverer.DiscoverMetadata("", MetadataOptions{})
		if err != nil || len(empty) != 0 {
			t.Fatalf("%s DiscoverMetadata on an empty home = %v, %v", name, empty, err)
		}
	}
}

func TestClipRunesDoesNotSplitMultiByteCharacters(t *testing.T) {
	t.Parallel()

	text, truncated := clipRunes("héllo wörld", 5)
	if !truncated || text != "héllo" {
		t.Fatalf("clipRunes = %q,%v, want héllo,true", text, truncated)
	}
	if got, truncated := clipRunes("short", 100); truncated || got != "short" {
		t.Fatalf("clipRunes = %q,%v, want short,false", got, truncated)
	}
}
