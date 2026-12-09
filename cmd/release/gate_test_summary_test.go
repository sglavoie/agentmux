package release

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sglavoie/agentmux/internal/release"
	"github.com/spf13/cobra"
)

// TestReleaseGateSurfacesAStrandedPairTag guards the half of "durably record and
// surface" that the evidence file cannot cover.
//
// A stranded tag is the one gate outcome that leaves state outside the evidence
// directory, in a repository the operator will go on using. The record names it,
// but a record nobody opens is not a surface, so the summary has to name it too
// -- and it has to carry the command rather than tell the reader to go find it.
func TestReleaseGateSurfacesAStrandedPairTag(t *testing.T) {
	var out strings.Builder
	writeReleaseGateTagFailure(&out, &release.TagFailure{
		Error:         "release: tagging asl exited 128: fatal: cannot lock ref",
		Stranded:      []release.TagEvidence{{Repo: "agentmux", Tag: "amx-asl-1.0123456789abcdef"}},
		RollbackError: "release: removing tag amx-asl-1.0123456789abcdef from agentmux exited 1",
		Recovery:      []string{"git -C /src/agentmux update-ref -d refs/tags/amx-asl-1.0123456789abcdef abc123"},
	})
	summary := out.String()

	for _, want := range []string{
		"STRANDED agentmux amx-asl-1.0123456789abcdef",
		"this pair is not released",
		"cannot lock ref",
		"git -C /src/agentmux update-ref -d refs/tags/amx-asl-1.0123456789abcdef abc123",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary does not contain %q:\n%s", want, summary)
		}
	}
	// "tagged" is what a released pair prints. A half-tagged one must not borrow
	// the word an operator scans for.
	for _, line := range strings.Split(summary, "\n") {
		if strings.Contains(line, "  tagged ") {
			t.Errorf("a stranded tag is reported with the released-pair wording: %q", line)
		}
	}

	// A completed rollback says so and offers nothing to run, because there is
	// nothing left to clear.
	out.Reset()
	writeReleaseGateTagFailure(&out, &release.TagFailure{
		Error:      "release: tagging asl exited 128",
		RolledBack: []release.TagEvidence{{Repo: "agentmux", Tag: "amx-asl-1.0123456789abcdef"}},
	})
	rolled := out.String()
	if !strings.Contains(rolled, "rolled back agentmux") {
		t.Errorf("a rolled-back attempt is not reported:\n%s", rolled)
	}
	if strings.Contains(rolled, "STRANDED") || strings.Contains(rolled, "clear it with") {
		t.Errorf("a rolled-back attempt asks the operator to clean up after it:\n%s", rolled)
	}

	// And a run that tagged cleanly prints none of this.
	out.Reset()
	writeReleaseGateTagFailure(&out, nil)
	if out.Len() != 0 {
		t.Errorf("a successful run reports a tagging failure:\n%s", out.String())
	}
}

// TestReleaseGateSummaryDoesNotSayTaggedWhenTheTagsWereTakenBack is the CLI half
// of `release.TestFinalEvidenceSigningFailureRollsBackPairTags`.
//
// That run passes every step and really does write both pair tags, so its
// summary reads almost exactly like a release. Two things must differ: the word
// an operator scans for -- the tags were retracted because the record that
// vouches for them could not be signed, and a summary that still printed
// "tagged" would report a release that no longer exists in either repository --
// and the outcome on the first line, which is the only part a reader takes in
// before deciding whether to read the rest.
//
// Both output modes are rendered from the same record, so both are checked
// here. The human summary and the JSON a script consumes must not be able to
// disagree about whether the pair was released.
func TestReleaseGateSummaryDoesNotSayTaggedWhenTheTagsWereTakenBack(t *testing.T) {
	pairID := "amx-asl-1.0123456789abcdef"
	cause := "release: the record that vouches for the pair tags could not be published: " +
		"release: signing evidence exited 255: sign_and_send_pubkey: signing failed"
	ev := &release.Evidence{
		SchemaVersion: release.SchemaVersion,
		PairID:        pairID,
		// The gate itself passed and both tags were written; the result is what
		// the retraction left behind, and it is not `passed`.
		Result: release.StatusNotReleased,
		Repositories: []release.RepoEvidence{
			{Repo: "agentmux", Revision: "aaaaaaaaaaaaaaaaaaaa", Clean: true},
			{Repo: "asl", Revision: "bbbbbbbbbbbbbbbbbbbb", Clean: true},
		},
		Steps: []release.StepResult{{Name: "cockpit-smoke", Status: release.StatusPassed, DurationMS: 1000}},
		Path:  "/evidence/" + pairID + ".json",
		Signature: release.Signature{
			Signed:    true,
			Namespace: release.SigningNamespace,
			Path:      release.SignaturePath("/evidence/" + pairID + ".json"),
		},
		TagFailure: &release.TagFailure{
			Error:      cause,
			RolledBack: []release.TagEvidence{{Repo: "asl", Tag: pairID}, {Repo: "agentmux", Tag: pairID}},
		},
	}
	if ev.Passed() {
		t.Fatal("the record the summary is rendered from reads as a passed release")
	}

	summary := renderReleaseGateResult(t, ev, false)

	for _, line := range strings.Split(summary, "\n") {
		if strings.Contains(line, "  tagged ") {
			t.Errorf("a run whose tags were rolled back reports them as written: %q", line)
		}
	}
	for _, want := range []string{
		"pair " + pairID + " (" + release.StatusNotReleased + ")",
		"tagging did not complete",
		"vouches for the pair tags",
		"rolled back asl " + pairID,
		"rolled back agentmux " + pairID,
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary does not contain %q:\n%s", want, summary)
		}
	}
	// The outcome line is what a reader scanning the top of a long summary
	// takes away, so it must not carry the word a release carries.
	if strings.Contains(summary, "("+release.StatusPassed+")") {
		t.Errorf("summary reports a run that released nothing as passed:\n%s", summary)
	}
	// Nothing was left behind, so the operator is asked to do nothing.
	for _, absent := range []string{"STRANDED", "clear it with"} {
		if strings.Contains(summary, absent) {
			t.Errorf("summary asks the operator to clean up after a completed rollback:\n%s", summary)
		}
	}

	// The JSON surface is the record itself, so what a script reads has to be
	// the same outcome the operator was shown and the same one the command
	// exited on: not released, no tags, both refs accounted for as taken back.
	var decoded release.Evidence
	document := renderReleaseGateResult(t, ev, true)
	if err := json.Unmarshal([]byte(document), &decoded); err != nil {
		t.Fatalf("decoding the JSON summary: %v\n%s", err, document)
	}
	if decoded.Result != release.StatusNotReleased || decoded.Passed() {
		t.Errorf("JSON result = %q, want %q", decoded.Result, release.StatusNotReleased)
	}
	if len(decoded.Tags) != 0 {
		t.Errorf("JSON tags = %+v, want none: neither repository carries the pair tag", decoded.Tags)
	}
	failure := decoded.TagFailure
	if failure == nil {
		t.Fatal("the JSON record says nothing about the tagging attempt it took back")
	}
	if failure.Error != cause {
		t.Errorf("JSON tag_failure.error = %q, want the returned error's cause %q", failure.Error, cause)
	}
	if len(failure.RolledBack) != 2 || len(failure.Stranded) != 0 {
		t.Errorf("JSON rolled_back = %+v, stranded = %+v, want both tags rolled back and none stranded",
			failure.RolledBack, failure.Stranded)
	}
}

// renderReleaseGateResult runs the command's own result writer in one of its two
// output modes. The mode is a package-level flag rather than a parameter, so it
// is set and restored here instead of in every caller.
func renderReleaseGateResult(t *testing.T, ev *release.Evidence, asJSON bool) string {
	t.Helper()
	previous := releaseGateJSON
	releaseGateJSON = asJSON
	t.Cleanup(func() { releaseGateJSON = previous })

	var out strings.Builder
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := writeReleaseGateResult(cmd, ev); err != nil {
		t.Fatalf("rendering the result: %v", err)
	}
	return out.String()
}

// TestReleaseGateSummaryOffersNoDeletionForAnUnidentifiedTag is the CLI half of
// `release.TestUnreadableCreatedTagDoesNotOfferNameOnlyDeletion`.
//
// The library refuses to put a name-only deletion in the record; this is the
// second place that refusal has to hold, because the summary is what an operator
// actually reads and pastes. A stranded tag whose object the run established
// prints a command to run, and one whose object it never established must print
// something an operator cannot mistake for that command -- so the two are checked
// side by side in a single failure, which is the arrangement that would tempt a
// renderer to treat them alike.
func TestReleaseGateSummaryOffersNoDeletionForAnUnidentifiedTag(t *testing.T) {
	pairID := "amx-asl-1.0123456789abcdef"
	ref := "refs/tags/" + pairID
	var out strings.Builder
	writeReleaseGateTagFailure(&out, &release.TagFailure{
		Error:         "release: reading back the tag just written to asl: exited 128",
		Stranded:      []release.TagEvidence{{Repo: "agentmux", Tag: pairID}, {Repo: "asl", Tag: pairID}},
		RollbackError: "release: the tag written to asl was never identified",
		Recovery:      []string{"git -C /src/agentmux update-ref -d " + ref + " abc123"},
		Unidentified: []release.UnidentifiedTag{{
			Repo:   "asl",
			Tag:    pairID,
			Reason: "release: the tag written to asl was never identified, so removing it could delete a ref this run did not create",
			Inspect: []string{
				"git -C /src/asl rev-parse " + ref,
				"git -C /src/asl cat-file -p " + ref,
			},
			Requirement: "confirm the object under " + ref + " in /src/asl is this run's annotated tag -- " +
				"its message reads `paired release " + pairID + "` -- then remove it by object with " +
				"`git -C /src/asl update-ref -d " + ref + " <the object id the inspection printed>`, never by name",
		}},
	})
	summary := out.String()

	// The identified tag still gets the pasteable compare-and-delete.
	for _, want := range []string{
		"STRANDED agentmux " + pairID,
		"clear it with: git -C /src/agentmux update-ref -d " + ref + " abc123",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary does not contain %q:\n%s", want, summary)
		}
	}
	// The unidentified one gets an inspection and a precondition, under wording
	// that does not read as something to run and be done with.
	for _, want := range []string{
		"UNIDENTIFIED asl " + pairID,
		"never identified",
		"inspect it with: git -C /src/asl rev-parse " + ref,
		"inspect it with: git -C /src/asl cat-file -p " + ref,
		"before removing it: ",
		"never by name",
	} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary does not contain %q:\n%s", want, summary)
		}
	}
	// The unidentified tag is never offered under the wording that means
	// "pasteable, and then you are finished".
	for _, line := range strings.Split(summary, "\n") {
		if strings.Contains(line, "clear it with") && strings.Contains(line, "/src/asl") {
			t.Errorf("an unidentified tag is offered as a ready-to-run removal: %q", line)
		}
	}
	// And under no wording at all does a deletion by name appear.
	if strings.Contains(summary, "tag -d") {
		t.Errorf("the summary publishes a deletion by name:\n%s", summary)
	}
}
