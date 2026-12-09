package transcript

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/harness"
)

func TestCodexDiscover_CacheMissReparses(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "05", "24")
	path := filepath.Join(dir, "rollout-2026-05-24T09-00-00-dddddddd-dddd-dddd-dddd-dddddddddddd.jsonl")
	body := `{"timestamp":"2026-05-24T13:00:01.000Z","type":"session_meta","payload":{"id":"fresh-id","timestamp":"2026-05-24T13:00:00.000Z","cwd":"/fresh/cwd"}}` + "\n" +
		`{"timestamp":"2026-05-24T13:00:02.000Z","type":"event_msg","payload":{"type":"user_message","message":"fresh body"}}` + "\n"
	info := writeTranscript(t, path, body)

	staleCached := SessionMeta{
		ID:          "stale-id",
		Harness:     "codex",
		Path:        path,
		FileSize:    info.Size() - 1, // deliberate mismatch
		FileModTime: info.ModTime(),
		Snippet:     "stale snippet",
	}

	r := NewCodexReader()
	metas, err := r.Discover(root, DiscoverOptions{
		Cached: func(p string, size int64, mtime time.Time) (SessionMeta, bool) {
			if size != staleCached.FileSize {
				return SessionMeta{}, false
			}
			return staleCached, true
		},
	})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(metas) != 1 {
		t.Fatalf("got %d metas, want 1", len(metas))
	}
	got := metas[0]
	if got.ID == staleCached.ID {
		t.Errorf("ID should be re-parsed, got stale value %q", got.ID)
	}
	if got.ID != "fresh-id" {
		t.Errorf("ID = %q, want %q", got.ID, "fresh-id")
	}
	if got.Snippet != "fresh body" {
		t.Errorf("Snippet = %q, want %q", got.Snippet, "fresh body")
	}
	if got.FileSize != info.Size() {
		t.Errorf("FileSize = %d, want %d (re-parse should reflect live file)", got.FileSize, info.Size())
	}
}

func TestCodexIDFromFilename(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in, want string
	}{
		{
			"rollout-2026-05-24T09-00-00-aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa.jsonl",
			"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
		},
		{"rollout-shortname.jsonl", "shortname"},
		{"weird.jsonl", "weird"},
	}
	for _, c := range cases {
		if got := codexIDFromFilename(c.in); got != c.want {
			t.Errorf("codexIDFromFilename(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// copyCodexFixture copies the Codex fixture home into a temp directory so a
// test can add a session index beside it.
func copyCodexFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	err := filepath.WalkDir(codexFixtureRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(codexFixtureRoot, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCodexDiscover_TitleComesFromTheLatestThreadName(t *testing.T) {
	t.Parallel()

	root := copyCodexFixture(t)
	const id = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
	index := `{"id":"` + id + `","thread_name":"Magic links","updated_at":"2026-05-24T13:00:00Z"}
not json
{"id":"other","thread_name":"Unrelated","updated_at":"2026-05-24T13:00:01Z"}
{"id":"` + id + `","thread_name":"Magic link auth","updated_at":"2026-05-24T13:00:02Z"}
`
	if err := os.WriteFile(filepath.Join(root, codexSessionIndex), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	metas, err := NewCodexReader().Discover(root, DiscoverOptions{})
	if err != nil || len(metas) != 1 {
		t.Fatalf("Discover = %d sessions, %v; want 1", len(metas), err)
	}
	if metas[0].Title != "Magic link auth" || metas[0].Snippet != "Refactor the auth flow to support magic links." {
		t.Fatalf("Title, Snippet = %q, %q; want the latest thread name beside the opening prompt", metas[0].Title, metas[0].Snippet)
	}

	// A rename touches only the index, so a cached entry still takes the
	// current name rather than the one it was cached with.
	cached := metas[0]
	cached.Title = "Magic links"
	metas, err = NewCodexReader().Discover(root, DiscoverOptions{Cached: func(string, int64, time.Time) (SessionMeta, bool) { return cached, true }})
	if err != nil || len(metas) != 1 || metas[0].Title != "Magic link auth" {
		t.Fatalf("cached Discover = %+v, %v; want the current thread name", metas, err)
	}
}

func TestCodexDiscover_NoSessionIndexLeavesTitlesEmpty(t *testing.T) {
	t.Parallel()

	metas, err := NewCodexReader().Discover(codexFixtureRoot, DiscoverOptions{})
	if err != nil || len(metas) != 1 || metas[0].Title != "" {
		t.Fatalf("Discover = %+v, %v; want one untitled session", metas, err)
	}
}

func TestCodexDiscover_RemovedSessionIndexClearsCachedTitles(t *testing.T) {
	t.Parallel()
	root := copyCodexFixture(t)
	metas, err := NewCodexReader().Discover(root, DiscoverOptions{})
	if err != nil || len(metas) != 1 {
		t.Fatalf("Discover = %+v, %v", metas, err)
	}
	cached := metas[0]
	cached.Title = "Old thread name"
	metas, err = NewCodexReader().Discover(root, DiscoverOptions{Cached: func(string, int64, time.Time) (SessionMeta, bool) {
		return cached, true
	}})
	if err != nil || len(metas) != 1 || metas[0].Title != "" {
		t.Fatalf("Discover retained an obsolete thread name: %+v, %v", metas, err)
	}
}

// Codex's paginated history continues a conversation in a second rollout,
// rollout-<ts>-<id>_<segment>.jsonl, whose session_meta repeats the original
// ID. Discovery keeps the later segment only, and repeated refreshes leave the
// entry and its search sidecar where they are instead of trading them between
// the two files.
func TestCodexContinuationSegmentIsOneConversation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "10", "04")
	const id = "01a108ac-75f4-7dd0-bf85-6f583dfa0983"
	meta := func(ts string) string {
		return `{"timestamp":"` + ts + `","type":"session_meta","payload":{"id":"` + id + `","timestamp":"` + ts + `","cwd":"/cwd"}}` + "\n"
	}
	user := func(ts, text string) string {
		return `{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"user_message","message":"` + text + `","images":[]}}` + "\n"
	}
	original := filepath.Join(dir, "rollout-2026-10-04T14-48-02-"+id+".jsonl")
	continued := filepath.Join(dir, "rollout-2026-10-04T14-48-08-"+id+"_01a108ac-8e06-7361-92ac-87b005c3254c.jsonl")
	writeTranscript(t, original, meta("2026-10-04T20:48:02.000Z")+user("2026-10-04T20:48:03.000Z", "aborted start"))
	writeTranscript(t, continued, meta("2026-10-04T20:48:08.000Z")+user("2026-10-04T20:48:09.000Z", "the real conversation")+user("2026-10-04T20:55:00.000Z", "and its follow-up"))

	metas, err := NewCodexReader().Discover(root, DiscoverOptions{})
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if len(metas) != 1 || metas[0].ID != id || metas[0].Path != continued {
		t.Fatalf("Discover = %+v, want only the continuation segment for %s", metas, id)
	}

	idx, err := LoadIndexAt(filepath.Join(t.TempDir(), "transcripts.json"))
	if err != nil {
		t.Fatalf("LoadIndexAt: %v", err)
	}
	cfg := &config.Config{Profiles: []config.Account{{Name: "work", Harness: harness.Codex, HomeDir: root}}}
	readers := map[string]Reader{harness.Codex: NewCodexReader()}
	for refresh := 1; refresh <= 3; refresh++ {
		if err := idx.Refresh(cfg, readers); err != nil {
			t.Fatalf("Refresh %d: %v", refresh, err)
		}
		status, err := Status(idx.Path())
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		if status.VisibleEntries != 1 || status.MissingSidecars != 0 || status.SidecarCount != 1 {
			t.Fatalf("after refresh %d: visible %d sidecars %d missing %d, want 1/1/0",
				refresh, status.VisibleEntries, status.SidecarCount, status.MissingSidecars)
		}
	}
}

func TestCodexDiscover_EndingIsTheLastAssistantReply(t *testing.T) {
	t.Parallel()

	metas, err := NewCodexReader().Discover(codexFixtureRoot, DiscoverOptions{})
	if err != nil || len(metas) != 1 {
		t.Fatalf("Discover = %d sessions, %v; want 1", len(metas), err)
	}
	if got := metas[0]; got.Ending != "Done. See the diff above." || got.ReaderVersion != codexReaderVersion {
		t.Fatalf("Ending, ReaderVersion = %q, %d; want the closing reply, %d", got.Ending, got.ReaderVersion, codexReaderVersion)
	}
}

// A rollout set aside for a later segment of its conversation is remembered
// in the cache with its size and mtime, so later refreshes leave it unparsed
// while it is unchanged; once the segment that won is gone, the one set aside
// is parsed and indexed again.
func TestCodexSupersededSegmentIsNotReparsedOnEveryRefresh(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dir := filepath.Join(root, "sessions", "2026", "10", "05")
	const id = "01a108ac-75f4-7dd0-bf85-6f583dfa0984"
	meta := func(ts string) string {
		return `{"timestamp":"` + ts + `","type":"session_meta","payload":{"id":"` + id + `","timestamp":"` + ts + `","cwd":"/cwd"}}` + "\n"
	}
	user := func(ts, text string) string {
		return `{"timestamp":"` + ts + `","type":"event_msg","payload":{"type":"user_message","message":"` + text + `","images":[]}}` + "\n"
	}
	original := filepath.Join(dir, "rollout-2026-10-05T14-48-02-"+id+".jsonl")
	continued := filepath.Join(dir, "rollout-2026-10-05T14-48-08-"+id+"_01a108ac-8e06-7361-92ac-87b005c3254d.jsonl")
	writeTranscript(t, original, meta("2026-10-05T20:48:02.000Z")+user("2026-10-05T20:48:03.000Z", "aborted start"))
	writeTranscript(t, continued, meta("2026-10-05T20:48:08.000Z")+user("2026-10-05T20:48:09.000Z", "the real conversation"))

	var mu sync.Mutex
	parses := map[string]int{}
	hook := func(path string) {
		if strings.HasPrefix(path, root) {
			mu.Lock()
			parses[path]++
			mu.Unlock()
		}
	}
	codexParseHookForTest.Store(&hook)
	t.Cleanup(func() { codexParseHookForTest.CompareAndSwap(&hook, nil) })
	parsed := func(path string) int {
		mu.Lock()
		defer mu.Unlock()
		return parses[path]
	}

	path := filepath.Join(t.TempDir(), "transcripts.json")
	cfg := &config.Config{Profiles: []config.Account{{Name: "work", Harness: harness.Codex, HomeDir: root}}}
	readers := map[string]Reader{harness.Codex: NewCodexReader()}
	refresh := func() {
		t.Helper()
		// A fresh load each time, as a new process would, so the set-aside
		// file must be remembered in the cache rather than in memory.
		idx, err := LoadIndexAt(path)
		if err != nil {
			t.Fatalf("LoadIndexAt: %v", err)
		}
		if err := idx.Refresh(cfg, readers); err != nil {
			t.Fatalf("Refresh: %v", err)
		}
	}
	for range 3 {
		refresh()
	}
	if got := parsed(original); got != 1 {
		t.Errorf("superseded segment parsed %d times over 3 refreshes, want 1", got)
	}
	if got := parsed(continued); got != 1 {
		t.Errorf("kept segment parsed %d times over 3 refreshes, want 1", got)
	}

	if err := os.Remove(continued); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	refresh()
	idx, err := LoadIndexAt(path)
	if err != nil {
		t.Fatalf("LoadIndexAt: %v", err)
	}
	got, ok := idx.Get(IndexKey(harness.Codex, id))
	if !ok || got.Path != original || got.Snippet != "aborted start" {
		t.Fatalf("entry = %+v (found %v), want the original segment parsed again", got, ok)
	}
}
