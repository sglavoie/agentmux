package transcript

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/textutil"
)

// parseFile streams one transcript end to end to produce SessionMeta. The
// loop tracks first/last timestamp, message count, snippet, cwd, and id —
// using whichever subset of fields each line happens to carry.
func (r CodexReader) parseFile(path string, info os.FileInfo) (SessionMeta, error) {
	if hook := codexParseHookForTest.Load(); hook != nil {
		(*hook)(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return SessionMeta{}, err
	}
	defer func() { _ = f.Close() }()

	scanner := newJSONLScanner(f)

	meta := SessionMeta{
		Harness:     harness.Codex,
		Path:        path,
		FileSize:    info.Size(),
		FileModTime: info.ModTime(),
	}
	var searchBuf strings.Builder
	classEvidence := sessionClassEvidence{}

	for scanner.Scan() {
		var env codexEnvelope
		if err := json.Unmarshal(scanner.Bytes(), &env); err != nil {
			continue
		}
		if ts, ok := parseCodexTimestamp(env.Timestamp); ok {
			if meta.StartedAt.IsZero() {
				meta.StartedAt = ts
			}
			meta.LastAt = ts
		}
		switch env.Type {
		case "session_meta":
			var p codexSessionMetaPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			if meta.ID == "" && p.ID != "" {
				meta.ID = p.ID
			}
			if meta.CWD == "" && p.CWD != "" {
				meta.CWD = p.CWD
			}
			observeCodexSessionMeta(&classEvidence, p.Originator, p.Source)
			// Prefer the session_meta inner timestamp (session start) over
			// the envelope timestamp (line write time) when both exist.
			if ts, ok := parseCodexTimestamp(p.Timestamp); ok {
				meta.StartedAt = ts
			}
		case "event_msg":
			var p codexEventMsgPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			if text, user := cleanCodexUserMessage(p); user {
				if text != "" {
					meta.MessageCount++
				}
				if meta.Snippet == "" && text != "" {
					meta.Snippet = textutil.Snippet(text, snippetMaxLen)
				}
				appendSearchText(&searchBuf, text)
			}
		case "response_item":
			var p codexResponseItemPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			switch p.Type {
			case "message":
				if p.Role != "assistant" {
					continue
				}
				if text := flattenCodexContent(p.Content); text != "" {
					appendSearchText(&searchBuf, text)
					if strings.TrimSpace(text) != "" {
						meta.MessageCount++
						meta.Ending = textutil.Snippet(strings.TrimSpace(text), snippetMaxLen)
					}
				}
			case "function_call":
				if p.Name != "" {
					appendSearchText(&searchBuf, "[tool_use: "+p.Name+"]")
				}
			case "function_call_output":
				if p.Output != "" {
					appendSearchText(&searchBuf, p.Output)
				}
			}
		}
	}
	meta.SearchText = searchBuf.String()
	meta.SessionClass = classEvidence.class()
	meta.ReaderVersion = codexReaderVersion

	// Fallback id: extract the UUID tail from the filename if no
	// session_meta record was found (corrupt or pre-session_meta vintage).
	if meta.ID == "" {
		meta.ID = codexIDFromFilename(filepath.Base(path))
	}

	return meta, scanner.Err()
}

// cleanCodexUserMessage extracts the canonical user turn from both rollout
// generations. The boolean distinguishes a recognized empty user event from an
// unrelated event so metadata counting stays compatible with legacy files.
// response_item user messages deliberately never reach this function: those
// records can contain injected AGENTS and environment context.
func cleanCodexUserMessage(p codexEventMsgPayload) (string, bool) {
	switch p.Type {
	case "user_message":
		return p.Message, true
	case "item_completed":
		if p.Item == nil || p.Item.Type != "UserMessage" {
			return "", false
		}
		var sb strings.Builder
		for _, block := range p.Item.Content {
			if block.Type != "text" || block.Text == "" {
				continue
			}
			if sb.Len() > 0 {
				sb.WriteByte('\n')
			}
			sb.WriteString(block.Text)
		}
		return sb.String(), true
	default:
		return "", false
	}
}

// flattenCodexContent reduces an assistant message's content array to a
// single display string. Assistant turns carry blocks of type
// "output_text"; user/developer turns (skipped before this is called) use
// "input_text". Both shapes share the same {type, text} structure.
func flattenCodexContent(blocks []codexContentBlock) string {
	if len(blocks) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, b := range blocks {
		if b.Text == "" {
			continue
		}
		if sb.Len() > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(b.Text)
	}
	return sb.String()
}

// codexIDFromFilename strips the rollout- prefix, .jsonl suffix, and the
// 19-character ISO timestamp (YYYY-MM-DDTHH-MM-SS) to recover the UUID.
// Returns the trimmed filename as-is if it does not match the layout.
func codexIDFromFilename(name string) string {
	stem := strings.TrimSuffix(name, ".jsonl")
	stem = strings.TrimPrefix(stem, rolloutPrefix)
	const tsLen = len("2006-01-02T15-04-05")
	if len(stem) > tsLen+1 && stem[tsLen] == '-' {
		return stem[tsLen+1:]
	}
	return stem
}

func parseCodexTimestamp(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// codexReaderVersion is the version of the Codex metadata rules parseFile
// applies. Version 1 added Ending; entries cached before it carry 0 and are
// reparsed once by cachePredatesRules. Version 2 counts only messages with
// text, the ones session show --last prints. Version 3 rescans entries that
// may have stopped at a 16 MiB JSONL record.
const codexReaderVersion = 3
