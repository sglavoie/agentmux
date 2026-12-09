package worktree

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestResolveSelectorExactPrefixBranchPathAndAmbiguity(t *testing.T) {
	t.Parallel()

	pathRoot := t.TempDir()
	canonicalRoot, err := canonicalDirectory(pathRoot)
	if err != nil {
		t.Fatal(err)
	}
	entries := []Entry{
		{ID: "aaaaaaaa-1111", Branch: "shared", Path: canonicalAdjacentPath("/tmp/one")},
		{ID: "aaaaaaaa-2222", Branch: "shared", Path: canonicalAdjacentPath("/tmp/two")},
		{ID: "bbbbbbbb-3333", Branch: "unique", Path: canonicalRoot},
	}
	for selector, want := range map[string]string{
		"aaaaaaaa-1111": "aaaaaaaa-1111", "bbbb": "bbbbbbbb-3333", "unique": "bbbbbbbb-3333", "/tmp/two": "aaaaaaaa-2222", pathRoot: "bbbbbbbb-3333",
	} {
		got, err := ResolveSelector(entries, selector)
		if err != nil || got.ID != want {
			t.Fatalf("ResolveSelector(%q) = %+v, %v; want %s", selector, got, err, want)
		}
	}
	_, err = ResolveSelector(entries, "aaaaaaaa")
	var selectorErr *SelectorError
	if !errors.Is(err, ErrSelectorAmbiguous) || !errors.As(err, &selectorErr) || len(selectorErr.Candidates) != 2 ||
		selectorErr.Candidates[0].ID != "aaaaaaaa-1111" {
		t.Fatalf("prefix ambiguity error = %#v", err)
	}
	_, err = ResolveSelector(entries, "shared")
	if !errors.Is(err, ErrSelectorAmbiguous) {
		t.Fatalf("branch ambiguity error = %v", err)
	}
	_, err = ResolveSelector(entries, "missing")
	if !errors.Is(err, ErrSelectorNotFound) {
		t.Fatalf("not-found error = %v", err)
	}
}

func TestResolveSelectorOffersNearMissBranchesWhenNothingMatches(t *testing.T) {
	t.Parallel()

	entries := []Entry{
		{ID: "cccccccc-1111", Branch: "amx/fix-plans-footer", Path: "/tmp/one"},
		{ID: "bbbbbbbb-2222", Branch: "amx/fix-dashboard", Path: "/tmp/two"},
		{ID: "aaaaaaaa-3333", Branch: "amx/plans", Path: "/tmp/three"},
		{ID: "dddddddd-4444", Path: "/tmp/detached"},
	}
	candidateIDs := func(selector string) []string {
		t.Helper()
		_, err := ResolveSelector(entries, selector)
		var selectorErr *SelectorError
		if !errors.Is(err, ErrSelectorNotFound) || !errors.As(err, &selectorErr) {
			t.Fatalf("ResolveSelector(%q) error = %v, want not found", selector, err)
		}
		ids := []string{}
		for _, candidate := range selectorErr.Candidates {
			ids = append(ids, candidate.ID)
		}
		return ids
	}
	// Containment ranks ahead of edit distance; ties keep selector order.
	if got, want := candidateIDs("PLANS"), []string{"aaaaaaaa-3333", "cccccccc-1111"}; !slices.Equal(got, want) {
		t.Fatalf("substring candidates = %v, want %v", got, want)
	}
	if got, want := candidateIDs("amx/plnas"), []string{"aaaaaaaa-3333"}; !slices.Equal(got, want) {
		t.Fatalf("typo candidates = %v, want %v", got, want)
	}
	if got := candidateIDs("unrelated"); len(got) != 0 {
		t.Fatalf("unrelated selector candidates = %v, want none", got)
	}
}

func TestSortEntriesAttentionAndTieBreakers(t *testing.T) {
	t.Parallel()

	when := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	entries := []Entry{
		{ID: "clean", Classification: ClassificationValid, GitAvailable: true, CreatedAt: when},
		{ID: "dirty", Classification: ClassificationValid, GitAvailable: true, Dirty: true, CreatedAt: when},
		{ID: "live", Classification: ClassificationValid, GitAvailable: true, Usage: Usage{Live: true}, CreatedAt: when},
		{ID: "missing", Classification: ClassificationMissing, CreatedAt: when},
		{ID: "invalid-new", Classification: ClassificationMetadataInvalid, CreatedAt: when.Add(time.Hour)},
	}
	SortEntries(entries)
	got := make([]string, len(entries))
	for index := range entries {
		got[index] = entries[index].ID
	}
	want := []string{"invalid-new", "missing", "live", "dirty", "clean"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// testInventory runs real Git, but gives a read-only probe the time a mutating
// command gets: the suite runs in parallel and under -race, and on a loaded
// machine a probe can outlast its two-second production budget, which would
// fail a test about something else. Tests of a probe timing out inject their
// own runner.
func testInventory(root string) *Inventory {
	git := func(ctx context.Context, directory string, timeout time.Duration, args ...string) ([]byte, error) {
		return runGit(ctx, directory, max(timeout, gitCommandTimeout), args...)
	}
	return &Inventory{directory: func() (string, error) { return root, nil }, git: git, workers: maxInventoryWorkers}
}

// The status probes run in checkouts an agent may be committing in, so they
// must never take index.lock. A file whose stat information is stale is what
// makes a plain status refresh and rewrite the index; with
// --no-optional-locks the index is left exactly as it was.
func TestGitProbesLeaveTheIndexAlone(t *testing.T) {
	t.Parallel()

	repo := testRepository(t)
	root := filepath.Join(t.TempDir(), "worktrees")
	workflow := testWorkflow(root)
	result, err := workflow.Create(context.Background(), Request{
		ProjectLabel: "api", SourceCWD: repo, SessionID: "source-1", Profile: "work", Harness: "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workflow.RemoveUnused(context.Background(), result) })

	stale := time.Now().Add(-time.Hour)
	indexes := map[string][]byte{}
	for _, directory := range []string{repo, result.Path} {
		if err := os.Chtimes(filepath.Join(directory, "README.md"), stale, stale); err != nil {
			t.Fatal(err)
		}
		index := strings.TrimSpace(gitOutput(t, directory, "rev-parse", "--path-format=absolute", "--git-path", "index"))
		data, err := os.ReadFile(index)
		if err != nil {
			t.Fatal(err)
		}
		indexes[index] = data
	}

	if dirty, err := gitDirty(context.Background(), repo); err != nil || dirty {
		t.Fatalf("gitDirty() = %v, %v; want a clean source", dirty, err)
	}
	inventory := testInventory(root)
	entries, err := inventory.List(context.Background())
	if err != nil || len(entries) != 1 || !entries[0].StatusAvailable || entries[0].Dirty {
		t.Fatalf("List() = %+v, %v; want one clean checkout", entries, err)
	}
	if review, err := inventory.Review(context.Background(), entries[0], ReviewOptions{Patch: true}); err != nil || len(review.Files) != 0 || review.Patch != "" {
		t.Fatalf("Review() = %+v, %v; want no changes", review, err)
	}
	for index, before := range indexes {
		after, err := os.ReadFile(index)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(before, after) {
			t.Errorf("%s was rewritten by a status probe", index)
		}
	}
}

func metadataForInventory(path, common, source, id string) Metadata {
	return Metadata{
		SchemaVersion: MetadataSchemaVersion, ID: id, ProjectLabel: "api", Path: filepath.Clean(path),
		Branch: "amx/api/branch", GitCommonDir: filepath.Clean(common), SourceRoot: filepath.Clean(source),
		SourceBranch: "main", BaseCommit: strings.Repeat("a", 40), SourceConversationID: "source",
		CreatedAt: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC),
	}
}

func fakeInventoryGit(directory, common string, args ...string) ([]byte, error) {
	command := strings.Join(args, " ")
	switch command {
	case "rev-parse --path-format=absolute --show-toplevel":
		return []byte(directory + "\n"), nil
	case "rev-parse --path-format=absolute --git-common-dir":
		return []byte(common + "\n"), nil
	case "worktree list --porcelain -z":
		return []byte("worktree " + directory + "\x00HEAD " + strings.Repeat("b", 40) + "\x00branch refs/heads/amx/api/branch\x00\x00"), nil
	case "--no-optional-locks status --porcelain=v1 -z --untracked-files=normal --ignore-submodules=none":
		return nil, nil
	case "rev-parse --verify --quiet refs/heads/main^{commit}":
		return []byte(strings.Repeat("c", 40) + "\n"), nil
	case "rev-list --left-right --count refs/heads/main...HEAD":
		return []byte("0\t0\n"), nil
	case "rev-list -n 1 HEAD --not refs/heads/main":
		return nil, nil
	default:
		return nil, fmt.Errorf("unexpected fake Git command %q", command)
	}
}

func treeSnapshot(t *testing.T, root string) []string {
	t.Helper()
	var snapshot []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		snapshot = append(snapshot, fmt.Sprintf("%s|%s|%d|%d", rel, info.Mode(), info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(snapshot)
	return snapshot
}

func execGit(directory string, args ...string) error {
	_, err := runGit(context.Background(), directory, gitCommandTimeout, args...)
	return err
}
