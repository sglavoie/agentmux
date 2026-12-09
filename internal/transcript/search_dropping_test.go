package transcript

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/harness"
)

func TestSearch_NoReaderMeansSessionDropped(t *testing.T) {
	t.Parallel()

	idx := newTestIndex(t)
	must(t, idx.SetEntryForTest("claude:a", SessionMeta{
		ID: "a", Harness: harness.Claude, Path: "/tmp/a.jsonl",
		LastAt: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
	}))
	// readers map exists but has no claude entry
	results, err := Search(idx, map[string]Reader{
		harness.Codex: &fakeReader{harness: harness.Codex},
	}, Query{Text: "x"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results when reader missing, got %d", len(results))
	}
}

func TestSearch_ReadErrorDropsSession(t *testing.T) {
	t.Parallel()

	idx := newTestIndex(t)
	must(t, idx.SetEntryForTest("claude:a", SessionMeta{
		ID: "a", Harness: harness.Claude, Path: "/tmp/a.jsonl",
		LastAt: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
	}))
	readers := map[string]Reader{
		harness.Claude: &fakeReader{
			harness: harness.Claude,
			readErr: errors.New("boom"),
		},
	}
	results, err := Search(idx, readers, Query{Text: "x"})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results on read error, got %d", len(results))
	}
}

func TestSearch_ResultsSortedByLastAtThenStartedAt(t *testing.T) {
	t.Parallel()

	idx := newTestIndex(t)
	must(t, idx.SetEntryForTest("claude:older", SessionMeta{
		ID: "older", Harness: harness.Claude,
		StartedAt: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC),
		LastAt:    time.Date(2026, 5, 5, 0, 0, 0, 0, time.UTC),
	}))
	must(t, idx.SetEntryForTest("claude:newer", SessionMeta{
		ID: "newer", Harness: harness.Claude,
		StartedAt: time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC),
		LastAt:    time.Date(2026, 5, 5, 0, 0, 0, 0, time.UTC),
	}))
	must(t, idx.SetEntryForTest("claude:freshest", SessionMeta{
		ID: "freshest", Harness: harness.Claude,
		StartedAt: time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC),
		LastAt:    time.Date(2026, 5, 9, 0, 0, 0, 0, time.UTC),
	}))

	results, err := Search(idx, nil, Query{})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("len=%d, want 3", len(results))
	}
	wantOrder := []string{"freshest", "newer", "older"}
	for i, want := range wantOrder {
		if results[i].Meta.ID != want {
			t.Errorf("results[%d]=%q, want %q", i, results[i].Meta.ID, want)
		}
	}
}

func TestSearch_NilIndexReturnsError(t *testing.T) {
	t.Parallel()

	if _, err := Search(nil, nil, Query{}); err == nil {
		t.Errorf("expected error for nil index")
	}
}

// dispatchReader returns canned messages keyed by path. Used to drive
// per-session text differences in the same Search call.
type dispatchReader struct {
	harness string
	byPath  map[string][]Message
}

func (d *dispatchReader) Harness() string { return d.harness }
func (d *dispatchReader) Discover(string, DiscoverOptions) ([]SessionMeta, error) {
	return nil, nil
}
func (d *dispatchReader) ReadMessages(path string) ([]Message, error) {
	return d.byPath[path], nil
}

func TestSearch_SinceDropsOlderSessionsBeforeReadingAnything(t *testing.T) {
	t.Parallel()

	idx := newTestIndex(t)
	must(t, idx.SetEntryForTest("claude:old", SessionMeta{ID: "old", Harness: harness.Claude, Snippet: "old", LastAt: time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)}))
	must(t, idx.SetEntryForTest("claude:new", SessionMeta{ID: "new", Harness: harness.Claude, Snippet: "new", LastAt: time.Date(2026, 5, 9, 0, 0, 0, 0, time.UTC)}))
	results, err := Search(idx, nil, Query{Since: time.Date(2026, 5, 5, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 || results[0].Meta.ID != "new" {
		t.Fatalf("results = %+v, want only the session active after Since", results)
	}
}

// The preview marks a line entered partway with a leading ellipsis; where the
// line is entered is searchquery.MatchLine's to decide and test.
func TestFirstMatchLineMarksALineEnteredNearTheMatch(t *testing.T) {
	t.Parallel()

	line := "d446830 feat(macos): Add the Agent Mux.app skeleton, toolchain, and packaging for release"
	if got := firstMatchLine(line, strings.Index(line, "packaging")); got != "…toolchain, and packaging for release" {
		t.Fatalf("preview = %q, want an ellipsis before the lead-in", got)
	}
	if got := firstMatchLine("Fix the packaging step", 8); got != "Fix the packaging step" {
		t.Fatalf("preview = %q, want a near-start match unmarked", got)
	}
}

type scopedReadRecorder struct {
	dispatchReader
	paths []string
}

func (r *scopedReadRecorder) ReadMessages(path string) ([]Message, error) {
	r.paths = append(r.paths, path)
	return []Message{{Role: "user", Text: "needle"}}, nil
}
func TestSearchConversationScopePrecedesTranscriptReads(t *testing.T) {
	t.Parallel()

	idx := newTestIndex(t)
	for _, entry := range []SessionMeta{
		{ID: "same", Harness: "claude", Path: "wanted", Project: "API"},
		{ID: "same", Harness: "codex", Path: "wrong-harness", Project: "API"},
		{ID: "same-prefix", Harness: "claude", Path: "wrong-id", Project: "API"},
	} {
		must(t, idx.SetEntryForTest(IndexKey(entry.Harness, entry.ID), entry))
	}
	reader := &scopedReadRecorder{}
	result, err := Search(idx, map[string]Reader{"claude": reader, "codex": reader}, Query{Text: "needle", Conversation: "claude:same", Project: []string{"API"}})
	if err != nil || len(result) != 1 || len(reader.paths) != 1 || reader.paths[0] != "wanted" {
		t.Fatalf("result=%v paths=%v err=%v", result, reader.paths, err)
	}
	reader.paths = nil
	_, err = Search(idx, map[string]Reader{"claude": reader}, Query{Text: "needle", Conversation: "claude:same", Project: []string{"Elsewhere"}})
	if err != nil || len(reader.paths) != 0 {
		t.Fatalf("project scope read unrelated transcript: %v %v", reader.paths, err)
	}
}
