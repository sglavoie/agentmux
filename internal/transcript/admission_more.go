package transcript

import (
	"errors"
	"sort"
	"strings"
)

func filterCandidates(candidates []Candidate, req HistoryRequest) []Candidate {
	if len(req.Harnesses) == 0 && req.Since.IsZero() {
		return candidates
	}
	out := make([]Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if !matchAny(candidate.Harness, req.Harnesses) {
			continue
		}
		if !req.Since.IsZero() && candidate.FileModTime.Before(req.Since) {
			continue
		}
		out = append(out, candidate)
	}
	return out
}

// sortCandidates orders by file modification time, newest first. That is
// filesystem metadata rather than a timestamp parsed out of the file, so the
// order is the same whether or not a transcript carried readable timestamps.
func sortCandidates(candidates []Candidate) {
	sort.Slice(candidates, func(a, b int) bool {
		if !candidates[a].FileModTime.Equal(candidates[b].FileModTime) {
			return candidates[a].FileModTime.After(candidates[b].FileModTime)
		}
		if candidates[a].Harness != candidates[b].Harness {
			return candidates[a].Harness < candidates[b].Harness
		}
		return candidates[a].ID < candidates[b].ID
	})
}

func withhold(candidate Candidate, reason string) Withheld {
	return Withheld{Harness: candidate.Harness, ID: candidate.ID, Reason: reason}
}

func admissionReason(admission Admission) string {
	if reason := strings.TrimSpace(admission.Reason); reason != "" {
		return reason
	}
	return AdmissionUnauthorized
}

// readConversation is the only place message content is opened, and it is
// reachable only from the admitted branch above.
//
// Excerpts come from Message.TextForHandoff rather than Message.Text: the
// display representation folds in thinking blocks and tool payloads, and an
// authorization to read a conversation is not an authorization to read the
// reasoning and tool traffic the harness kept out of the conversation itself.
func readConversation(reader Reader, candidate Candidate, admission Admission, limits HistoryLimits) (Conversation, error) {
	if reader == nil {
		return Conversation{}, errors.New("no reader for harness " + candidate.Harness)
	}
	messages, err := reader.ReadMessages(candidate.Path)
	if err != nil {
		return Conversation{}, err
	}

	directory, _ := candidate.Directory()
	conversation := Conversation{
		Harness:      candidate.Harness,
		ID:           candidate.ID,
		Profiles:     append([]string(nil), candidate.Profiles...),
		Directory:    directory,
		Projects:     append([]string(nil), admission.Projects...),
		Path:         candidate.Path,
		StartedAt:    candidate.StartedAt,
		LastAt:       candidate.LastAt,
		SessionClass: classifyAdmitted(reader, candidate.Path),
	}

	type located struct {
		index int
		msg   Message
		text  string
	}
	var safe []located
	for _, msg := range messages {
		text, ok := msg.TextForHandoff()
		if !ok {
			continue
		}
		safe = append(safe, located{index: len(safe), msg: msg, text: text})
	}
	conversation.MessageCount = len(safe)

	// The tail is what an incident is about: a run blocked now is explained by
	// what was said last, not by how the conversation opened.
	start := 0
	if len(safe) > limits.Messages {
		start = len(safe) - limits.Messages
		conversation.Truncated = true
	}
	for _, entry := range safe[start:] {
		text, truncated := clipRunes(entry.text, limits.ExcerptChars)
		conversation.Excerpts = append(conversation.Excerpts, Excerpt{
			Index:     entry.index,
			Role:      strings.ToLower(strings.TrimSpace(entry.msg.Role)),
			Timestamp: entry.msg.Timestamp,
			Text:      text,
			Truncated: truncated,
		})
	}
	return conversation, nil
}

// classifyAdmitted asks the reader for its own session classification. It runs
// after admission, not before it: classification is part of the evidence being
// returned rather than an input to the decision, and running it earlier would
// open a file the decision might refuse.
func classifyAdmitted(reader Reader, path string) SessionClass {
	classifier, ok := reader.(sessionClassifier)
	if !ok {
		return SessionClassUnknown
	}
	class, err := classifier.ClassifySession(path)
	if err != nil {
		return SessionClassUnknown
	}
	return normalizedSessionClass(class)
}

// clipRunes bounds an excerpt by runes so a multi-byte character cannot be cut
// in half. The boolean reports that clipping happened.
func clipRunes(text string, limit int) (string, bool) {
	if limit <= 0 {
		return "", text != ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text, false
	}
	return string(runes[:limit]), true
}
