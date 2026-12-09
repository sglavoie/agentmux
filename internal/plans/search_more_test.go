package plans

import (
	"os"
	"testing"
	"time"

	"github.com/sglavoie/agentmux/internal/searchquery"
)

func TestSortResults_ByMatches(t *testing.T) {
	t.Parallel()

	older := time.Now().Add(-1 * time.Hour)
	newer := time.Now()
	rs := []Result{
		{Meta: PlanMeta{DirPath: "low-newer", ModTime: newer}, Matches: 1},
		{Meta: PlanMeta{DirPath: "high-older", ModTime: older}, Matches: 5},
		{Meta: PlanMeta{DirPath: "low-older", ModTime: older}, Matches: 1},
	}
	SortResults(rs, SortByMatches)
	got := []string{rs[0].Meta.DirPath, rs[1].Meta.DirPath, rs[2].Meta.DirPath}
	want := []string{"high-older", "low-newer", "low-older"}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("SortByMatches order[%d] = %q, want %q (full order %v)",
				i, got[i], want[i], got)
		}
	}
}

func TestSortResults_ByModTime(t *testing.T) {
	t.Parallel()

	older := time.Now().Add(-1 * time.Hour)
	newer := time.Now()
	rs := []Result{
		{Meta: PlanMeta{DirPath: "low-newer", ModTime: newer}, Matches: 1},
		{Meta: PlanMeta{DirPath: "high-older", ModTime: older}, Matches: 5},
		{Meta: PlanMeta{DirPath: "high-newer", ModTime: newer}, Matches: 5},
	}
	SortResults(rs, SortByModTime)
	got := []string{rs[0].Meta.DirPath, rs[1].Meta.DirPath, rs[2].Meta.DirPath}
	want := []string{"high-newer", "low-newer", "high-older"}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("SortByModTime order[%d] = %q, want %q (full order %v)",
				i, got[i], want[i], got)
		}
	}
}

func TestSearch_QuerySortByModTime(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// planA: many matches, older mtime — would win under SortByMatches.
	planA := seedPlanDir(t, root, "alpha-aabb112233cc", map[string]string{
		"manifest.md":  "# Plan A",
		"session-1.md": "alpha alpha alpha extra text",
	})
	// planB: one match, newest mtime — must win under SortByModTime.
	planB := seedPlanDir(t, root, "beta-ccdd44556677", map[string]string{
		"manifest.md":  "# Plan B",
		"session-1.md": "single alpha mention",
	})

	older := time.Now().Add(-1 * time.Hour)
	newer := time.Now()
	for _, f := range []string{"manifest.md", "session-1.md"} {
		if err := os.Chtimes(planA+"/"+f, older, older); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(planB+"/"+f, newer, newer); err != nil {
			t.Fatal(err)
		}
	}

	idx := newTestIndex(t)
	if err := idx.Refresh(root); err != nil {
		t.Fatalf("Refresh: %v", err)
	}

	results, err := Search(idx, Query{Text: "alpha", Sort: SortByModTime})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("len(results) = %d, want 2", len(results))
	}
	if results[0].Meta.DirPath != planB {
		t.Errorf("results[0] = %q, want planB %q (newer mtime should win regardless of match count)",
			results[0].Meta.DirPath, planB)
	}
	if results[1].Meta.DirPath != planA {
		t.Errorf("results[1] = %q, want planA %q", results[1].Meta.DirPath, planA)
	}
}

func TestSearch_NilIndexReturnsError(t *testing.T) {
	t.Parallel()

	if _, err := Search(nil, Query{Text: "anything"}); err == nil {
		t.Errorf("Search(nil, ...) returned nil error; expected non-nil")
	}
}

func TestSearch_WhitespaceOnlyQueryTreatedAsEmpty(t *testing.T) {
	t.Parallel()

	idx, _, _ := seedTwoPlans(t)

	results, err := Search(idx, Query{Text: "   \t  "})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("len(results) = %d, want 2 (whitespace-only query is empty)", len(results))
	}
	for i, r := range results {
		if r.Matches != 0 {
			t.Errorf("results[%d].Matches = %d, want 0", i, r.Matches)
		}
	}
}

// A plan line matched deep inside is previewed from just before the match, the
// way transcript search previews are, so a narrow list still shows the match.
func TestPlanSearchPreviewEntersALongLineNearTheMatch(t *testing.T) {
	t.Parallel()

	text := "# plan\nthe daemon renderer keeps a single writer and the companion hub debounces its publishes\n"
	count, preview := countMatchesInSearchText(text, searchquery.Parse("debounces"))
	if count != 1 || preview != "…and the companion hub debounces its publishes" {
		t.Fatalf("count = %d, preview = %q; want the line entered near the match", count, preview)
	}
}

// A multi-word query previews the line that holds every word, not the first
// line that happens to hold one of them.
func TestPlanSearchPreviewPrefersALineHoldingEveryTerm(t *testing.T) {
	t.Parallel()

	text := "# plan\nthe daemon owns the renderer\nthe socket is private\nthe daemon socket is 0600\n"
	count, preview := countMatchesInSearchText(text, searchquery.Parse("socket daemon"))
	if count != 4 || preview != "the daemon socket is 0600" {
		t.Fatalf("count = %d, preview = %q; want the line holding both words", count, preview)
	}
}
