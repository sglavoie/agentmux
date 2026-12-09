package transcript

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/harness"
)

func TestRefresh_FastPathSkipsUnchangedFiles(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	transcriptPath := filepath.Join(tmp, "home", "projects", "-tmp-foo", "sess-1.jsonl")
	writeTranscript(t, transcriptPath, "{}\n")

	cfg := &config.Config{
		Profiles: []config.Account{{
			Name:    "work",
			Harness: harness.Claude,
			HomeDir: filepath.Join(tmp, "home"),
		}},
	}

	var parsedPaths []string
	fr := &fakeReader{
		harness: harness.Claude,
		discover: func(_ string, opts DiscoverOptions) ([]SessionMeta, error) {
			stat, err := os.Stat(transcriptPath)
			if err != nil {
				return nil, err
			}
			if opts.Cached != nil {
				if meta, ok := opts.Cached(transcriptPath, stat.Size(), stat.ModTime()); ok {
					return []SessionMeta{meta}, nil
				}
			}
			parsedPaths = append(parsedPaths, transcriptPath)
			return []SessionMeta{{
				ID:            "sess-1",
				Harness:       harness.Claude,
				CWD:           "/tmp/foo",
				Path:          transcriptPath,
				FileSize:      stat.Size(),
				FileModTime:   stat.ModTime(),
				MessageCount:  4,
				Snippet:       "original",
				SearchText:    "original",
				ReaderVersion: claudeReaderVersion,
			}}, nil
		},
	}

	idx := newTestIndex(t)
	if err := idx.Refresh(cfg, map[string]Reader{harness.Claude: fr}); err != nil {
		t.Fatalf("first Refresh: %v", err)
	}
	if len(parsedPaths) != 1 {
		t.Fatalf("first Refresh: parsed %d files, want 1", len(parsedPaths))
	}
	parsedPaths = nil
	if err := idx.Refresh(cfg, map[string]Reader{harness.Claude: fr}); err != nil {
		t.Fatalf("second Refresh: %v", err)
	}
	if len(parsedPaths) != 0 {
		t.Errorf("second Refresh: parsed %d files, want 0 (cache should short-circuit)", len(parsedPaths))
	}
}

func TestRefresh_PassesScanCutoffToDiscovery(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		days     int
		wantZero bool
	}{
		{name: "positive days", days: 3},
		{name: "negative days unlimited", days: -1, wantZero: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{
				Defaults: config.Defaults{
					SessionArchive: config.SessionArchiveConfig{ScanMaxAgeDays: tc.days},
				},
				Profiles: []config.Account{{
					Name:    "work",
					Harness: harness.Claude,
					HomeDir: t.TempDir(),
				}},
			}

			var got time.Time
			fr := &fakeReader{
				harness: harness.Claude,
				discover: func(_ string, opts DiscoverOptions) ([]SessionMeta, error) {
					got = opts.MinTime
					return nil, nil
				},
			}

			before := time.Now().Add(-time.Duration(tc.days) * 24 * time.Hour)
			if err := newTestIndex(t).Refresh(cfg, map[string]Reader{harness.Claude: fr}); err != nil {
				t.Fatalf("Refresh: %v", err)
			}
			after := time.Now().Add(-time.Duration(tc.days) * 24 * time.Hour)

			if tc.wantZero {
				if !got.IsZero() {
					t.Fatalf("MinTime = %v, want zero", got)
				}
				return
			}
			if got.IsZero() {
				t.Fatalf("MinTime is zero, want cutoff")
			}
			if got.Before(before) || got.After(after) {
				t.Fatalf("MinTime = %v, want between %v and %v", got, before, after)
			}
		})
	}
}

func TestRefresh_SkipsFileChangedBeforeMerge(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	transcriptPath := filepath.Join(tmp, "home", "x", "sess-stale.jsonl")
	info := writeTranscript(t, transcriptPath, "{}\n")
	key := IndexKey(harness.Claude, "sess-stale")

	cfg := &config.Config{
		Profiles: []config.Account{{
			Name:    "work",
			Harness: harness.Claude,
			HomeDir: filepath.Join(tmp, "home"),
		}},
	}

	started := make(chan struct{})
	unblock := make(chan struct{})
	fr := &fakeReader{
		harness: harness.Claude,
		discover: func(string, DiscoverOptions) ([]SessionMeta, error) {
			close(started)
			<-unblock
			return []SessionMeta{{
				ID:          "sess-stale",
				Harness:     harness.Claude,
				Path:        transcriptPath,
				FileSize:    info.Size(),
				FileModTime: info.ModTime(),
				SearchText:  "stale body",
			}}, nil
		},
	}

	idx := newTestIndex(t)
	refreshDone := make(chan error, 1)
	go func() {
		refreshDone <- idx.Refresh(cfg, map[string]Reader{harness.Claude: fr})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("Discover did not start")
	}

	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(transcriptPath, []byte("{}\n{}\n"), 0o644); err != nil {
		close(unblock)
		t.Fatalf("rewrite transcript: %v", err)
	}
	close(unblock)
	select {
	case err := <-refreshDone:
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Refresh did not finish")
	}

	if _, ok := idx.Get(key); ok {
		t.Fatalf("stale discovery result was merged")
	}
	exists, err := idx.SearchTextExists(key)
	if err != nil {
		t.Fatalf("SearchTextExists: %v", err)
	}
	if exists {
		t.Fatalf("stale discovery search sidecar was written")
	}
}

func TestRefresh_RepairsMissingSearchSidecar(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	transcriptPath := filepath.Join(tmp, "home", "projects", "-tmp-foo", "sess-repair.jsonl")
	info := writeTranscript(t, transcriptPath, "{}\n")
	key := IndexKey(harness.Claude, "sess-repair")

	cfg := &config.Config{
		Profiles: []config.Account{{
			Name:    "work",
			Harness: harness.Claude,
			HomeDir: filepath.Join(tmp, "home"),
		}},
	}

	parsed := 0
	fr := &fakeReader{
		harness: harness.Claude,
		discover: func(_ string, opts DiscoverOptions) ([]SessionMeta, error) {
			if opts.Cached != nil {
				if meta, ok := opts.Cached(transcriptPath, info.Size(), info.ModTime()); ok {
					return []SessionMeta{meta}, nil
				}
			}
			parsed++
			return []SessionMeta{{
				ID:           "sess-repair",
				Harness:      harness.Claude,
				Path:         transcriptPath,
				FileSize:     info.Size(),
				FileModTime:  info.ModTime(),
				MessageCount: 2,
				SearchText:   "fresh search body",
			}}, nil
		},
	}

	idx := newTestIndex(t)
	must(t, idx.SetEntryForTest(key, SessionMeta{
		ID:           "sess-repair",
		Harness:      harness.Claude,
		Path:         transcriptPath,
		FileSize:     info.Size(),
		FileModTime:  info.ModTime(),
		MessageCount: 2,
	}))

	if err := idx.Refresh(cfg, map[string]Reader{harness.Claude: fr}); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if parsed != 1 {
		t.Fatalf("parsed = %d, want 1 to repair missing sidecar", parsed)
	}
	got, err := idx.ReadSearchText(key)
	if err != nil {
		t.Fatalf("ReadSearchText: %v", err)
	}
	if got != "fresh search body" {
		t.Fatalf("sidecar = %q, want %q", got, "fresh search body")
	}
}
