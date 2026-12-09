package transcript

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sglavoie/agentmux/internal/searchquery"
	"github.com/sglavoie/agentmux/internal/textutil"
)

// previewPick chooses a transcript's preview across its messages. A line
// someone wrote, the operator or the agent, is preferred to a line a tool
// printed: searching `daemon` previewed the file name
// daemon_state_acceptance_doc_test.go out of an ls result, and `worktree
// branch` a line of git log, in conversations that talked about both. Within
// each, the first line where every term starts a word is preferred, else the
// first line holding every term. Failing those, the first term that starts a
// word, written before printed, else the first occurrence of any.
type previewPick struct {
	preview string
	rank    int
	picked  bool
}

// bestPreviewRank is the rank of a written line where every term starts a
// word; nothing ranks higher.
const bestPreviewRank = 6

// previewRank orders a preview by its fit and by whether it was written
// rather than printed by a tool. A printed line holding every term still beats
// a written line holding one of them.
func previewRank(fit searchquery.PreviewFit, written bool) int {
	switch fit {
	case searchquery.FitWords, searchquery.FitLine:
		rank := 3 + int(fit-searchquery.FitLine)
		if written {
			rank += 2
		}
		return rank
	case searchquery.FitTerm:
		if written {
			return 2
		}
		return 1
	}
	return 0
}

// offer considers one message, given its lowered text, the earliest term
// occurrence in it, and the part of text someone wrote (Message.proseForSource).
func (p *previewPick) offer(terms searchquery.Terms, text, lower string, first int, prose string) {
	if p.rank == bestPreviewRank || first < 0 {
		return
	}
	if prose == text {
		p.consider(terms, text, lower, first, true)
		return
	}
	if prose != "" {
		proseLower := strings.ToLower(prose)
		p.consider(terms, prose, proseLower, terms.First(proseLower), true)
	}
	p.consider(terms, text, lower, first, false)
}

func (p *previewPick) consider(terms searchquery.Terms, text, lower string, first int, written bool) {
	if first < 0 {
		return
	}
	pos, fit := terms.PreviewAt(lower, first)
	rank := previewRank(fit, written)
	if p.picked && rank <= p.rank {
		return
	}
	p.preview = firstMatchLine(text, originalOffsetForFoldedByte(text, pos))
	p.rank = rank
	p.picked = true
}

func messagesSearchText(msgs []Message) string {
	var buf strings.Builder
	for _, msg := range msgs {
		appendSearchText(&buf, msg.Text)
	}
	return buf.String()
}

// countMatchesInSearchText counts case-insensitive occurrences of terms
// inside the precomputed (already-lowercased) search text, and 0 when any term
// is absent. The preview is the line searchquery.PreviewAt prefers, else the line
// containing the first match — necessarily lowercased, since the sidecar is the
// only source available without re-reading the file.
func countMatchesInSearchText(searchText string, terms searchquery.Terms) (int, string) {
	if terms.Empty() {
		return 0, ""
	}
	tally := terms.NewTally()
	first := tally.Add(searchText)
	total := tally.Total()
	if total == 0 {
		return 0, ""
	}
	pos, _ := terms.PreviewAt(searchText, first)
	return total, firstMatchLine(searchText, pos)
}

// countMatches walks msgs in order, counting case-insensitive occurrences
// of terms across each message's Text, and returns 0 when any term is absent
// from the transcript as a whole. The line searchquery.PreviewAt prefers, else the
// first line that contains a match, is captured as the preview, kept stable so
// callers see deterministic output for a given input.
func countMatches(msgs []Message, terms searchquery.Terms) (int, string) {
	tally := terms.NewTally()
	var pick previewPick
	for _, msg := range msgs {
		lower := strings.ToLower(msg.Text)
		pick.offer(terms, msg.Text, lower, tally.Add(lower), msg.proseForSource("any"))
	}
	total := tally.Total()
	if total == 0 {
		return 0, ""
	}
	return total, pick.preview
}

// originalOffsetForFoldedByte maps a byte offset in strings.ToLower(text)
// back to the corresponding byte offset in text. Some Unicode case mappings
// change UTF-8 byte length, so offsets from the folded haystack cannot be
// used directly to slice the original text for previews.
func originalOffsetForFoldedByte(text string, foldedPos int) int {
	if foldedPos <= 0 {
		return 0
	}
	foldedOffset := 0
	for originalOffset, r := range text {
		lower := strings.ToLower(string(r))
		nextFolded := foldedOffset + len(lower)
		size := utf8.RuneLen(r)
		if size < 0 {
			size = 1
		}
		if foldedPos < nextFolded {
			return originalOffset
		}
		if foldedPos == nextFolded {
			return originalOffset + size
		}
		foldedOffset = nextFolded
	}
	return len(text)
}

// firstMatchLine returns the line of text containing the byte offset pos,
// truncated like a snippet, entered just before a deep match the way
// searchquery.MatchLine decides. Callers pass the original (non-lowered) text
// so the returned preview preserves the user's case.
func firstMatchLine(text string, pos int) string {
	line, clipped := searchquery.MatchLine(text, pos)
	if clipped {
		return "…" + textutil.Snippet(line, snippetMaxLen)
	}
	return textutil.Snippet(line, snippetMaxLen)
}

// sortResults orders results by LastAt desc, breaking ties with
// StartedAt desc so output is deterministic for tests and the TUI list.
func sortResults(rs []Result) {
	sort.SliceStable(rs, func(a, b int) bool {
		if !rs[a].Meta.LastAt.Equal(rs[b].Meta.LastAt) {
			return rs[a].Meta.LastAt.After(rs[b].Meta.LastAt)
		}
		if !rs[a].Meta.StartedAt.Equal(rs[b].Meta.StartedAt) {
			return rs[a].Meta.StartedAt.After(rs[b].Meta.StartedAt)
		}
		if rs[a].Meta.Harness != rs[b].Meta.Harness {
			return rs[a].Meta.Harness < rs[b].Meta.Harness
		}
		return rs[a].Meta.ID < rs[b].Meta.ID
	})
}
