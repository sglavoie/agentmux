package plans

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestFilesystemPlanDeleteSidecarFailureKeepsCleanState(t *testing.T) {
	t.Parallel()

	root, planDir := filesystemPlanFixture(t)
	path := filepath.Join(t.TempDir(), "plans.json")
	idx, err := LoadIndexAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := idx.Refresh(root); err != nil {
		t.Fatal(err)
	}
	key := PlanKey(planDir)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sidecar := idx.store.Path(key)
	if err := os.Remove(sidecar); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sidecar, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sidecar, "block-removal"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := idx.Delete(key); err == nil {
		t.Fatal("Delete succeeded despite sidecar removal failure")
	}
	if _, ok := idx.Get(key); !ok {
		t.Fatal("index entry was removed after sidecar failure")
	}
	idx.mu.Lock()
	dirty := idx.filesystemDirty
	idx.mu.Unlock()
	if dirty {
		t.Fatal("sidecar failure changed a clean index to dirty")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Fatalf("sidecar failure changed metadata\nbefore: %s\nafter:  %s", before, after)
	}
}

func TestFilesystemPlanAtomicReplacementLeavesNoTemporaryFiles(t *testing.T) {
	t.Parallel()

	root, _ := filesystemPlanFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "plans.json")
	idx, err := LoadIndexAt(path)
	if err != nil {
		t.Fatal(err)
	}
	for iteration := 0; iteration < 3; iteration++ {
		if err := idx.Refresh(root); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if matched, _ := filepath.Match(".plans.json.*.tmp", entry.Name()); matched {
			t.Fatalf("atomic replacement left temporary file %s", entry.Name())
		}
	}
}

func TestFilesystemPlanUnreadableCacheAbortsMutations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		mutate func(*Index, string, string) error
	}{
		{name: "Save", mutate: func(idx *Index, _, _ string) error {
			return idx.Save()
		}},
		{name: "Delete", mutate: func(idx *Index, _, key string) error {
			return idx.Delete(key)
		}},
		{name: "Refresh", mutate: func(idx *Index, root, _ string) error {
			return idx.Refresh(root)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			idx, root, key, path, before, restore := staleUnreadablePlanCache(t)
			if err := tt.mutate(idx, root, key); err == nil {
				t.Fatalf("%s succeeded with an unreadable cache", tt.name)
			}
			restore()
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after, before) {
				t.Fatalf("%s rewrote an unreadable cache\nbefore: %s\nafter:  %s", tt.name, before, after)
			}
			readable, err := idx.store.Readable(key)
			if err != nil {
				t.Fatal(err)
			}
			if !readable {
				t.Fatalf("%s removed a search sidecar before aborting", tt.name)
			}
		})
	}
}

func staleUnreadablePlanCache(t *testing.T) (*Index, string, string, string, []byte, func()) {
	t.Helper()
	root, planDir := filesystemPlanFixture(t)
	path := filepath.Join(t.TempDir(), "plans.json")
	seed, err := LoadIndexAt(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := seed.Refresh(root); err != nil {
		t.Fatal(err)
	}
	key := PlanKey(planDir)
	stale, err := LoadIndexAt(path)
	if err != nil {
		t.Fatal(err)
	}
	newer, err := LoadIndexAt(path)
	if err != nil {
		t.Fatal(err)
	}
	newer.mu.Lock()
	newer.entries[PlanKey(filepath.Join(root, "concurrent-aabb112233cc"))] = PlanMeta{
		Name: "concurrent", DirPath: filepath.Join(root, "concurrent-aabb112233cc"),
	}
	newer.filesystemDirty = true
	newer.mu.Unlock()
	if err := newer.Save(); err != nil {
		t.Fatal(err)
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if restored {
			return
		}
		restored = true
		if err := os.Chmod(path, 0o644); err != nil {
			t.Errorf("restoring cache permissions: %v", err)
		}
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	if file, openErr := os.Open(path); openErr == nil {
		_ = file.Close()
		t.Skip("file permissions do not make the cache unreadable for this user")
	}
	return stale, root, key, path, before, restore
}
