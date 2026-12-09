package transcript

import (
	"encoding/json"
	"strings"
	"time"
)

// messageFromRecord lifts a single line into a Message when the record is a
// top-level user or assistant turn (ignoring meta markers). All other line
// types — snapshots, summaries, permission-mode flips, etc. — are skipped.
func messageFromRecord(rec claudeRecord) (Message, bool) {
	if rec.IsMeta || rec.Message == nil {
		return Message{}, false
	}
	if rec.Type != "user" && rec.Type != "assistant" {
		return Message{}, false
	}
	text := flattenClaudeContent(rec.Message.Content)
	if text == "" {
		return Message{}, false
	}
	ts, _ := parseClaudeTimestamp(rec.Timestamp)
	role := rec.Message.Role
	if role == "" {
		role = rec.Type
	}
	if claudeHarnessNotice(rec) {
		empty := ""
		return Message{Role: "system", Text: text, Timestamp: ts, handoffText: &empty,
			sourceUserText: &empty, sourceHarnessText: &text}, true
	}
	handoffText := flattenClaudeHandoffContent(rec.Message.Content)
	if rec.Type == "user" {
		if shown, handoff, ok := claudeUserText(text); ok {
			if shown == "" {
				return Message{}, false
			}
			empty := ""
			if command, _, _ := claudeSlashCommand(text); command == "" {
				// Local stdout, stderr, and caveats are harness output even
				// though Claude stores them in user-role records.
				return Message{Role: role, Text: shown, Timestamp: ts, handoffText: &handoff,
					sourceUserText: &empty, sourceHarnessText: &shown}, true
			}
			return Message{Role: role, Text: shown, Timestamp: ts, handoffText: &handoff,
				sourceUserText: &shown, sourceHarnessText: &empty}, true
		}
	}
	msg := Message{Role: role, Text: text, Timestamp: ts, handoffText: &handoffText}
	if rec.Type == "user" {
		userText, harnessText := splitClaudeUserContent(rec.Message.Content)
		msg.sourceUserText, msg.sourceHarnessText = &userText, &harnessText
	} else {
		empty := ""
		msg.sourceUserText, msg.sourceHarnessText = &empty, &text
	}
	return msg, true
}

func splitClaudeUserContent(raw json.RawMessage) (string, string) {
	var plain string
	if json.Unmarshal(raw, &plain) == nil {
		return plain, ""
	}
	var blocks []map[string]any
	if json.Unmarshal(raw, &blocks) != nil {
		return "", ""
	}
	var user, harness strings.Builder
	for _, block := range blocks {
		switch blockType, _ := block["type"].(string); blockType {
		case "text":
			if value, ok := block["text"].(string); ok {
				appendClaudeContentLine(&user, value)
			}
		case "thinking", "tool_use", "tool_result":
			encoded, err := json.Marshal([]map[string]any{block})
			if err == nil {
				appendClaudeContentLine(&harness, flattenClaudeContent(encoded))
			}
		}
	}
	return user.String(), harness.String()
}

// flattenClaudeHandoffContent retains ordinary visible text while excluding
// thinking, tool_use, and tool_result blocks. flattenClaudeContent remains the
// richer display/search representation used by existing transcript features.
func flattenClaudeHandoffContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var plain string
	if err := json.Unmarshal(raw, &plain); err == nil {
		return plain
	}
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return ""
	}
	var out strings.Builder
	for _, block := range blocks {
		if blockType, _ := block["type"].(string); blockType == "text" {
			if text, _ := block["text"].(string); text != "" {
				appendClaudeContentLine(&out, text)
			}
		}
	}
	return out.String()
}

// flattenClaudeContent reduces the polymorphic `message.content` payload to
// a single display string. Claude encodes user content as a plain string
// and assistant content as an array of `{type, ...}` blocks; this helper
// concatenates text/thinking blocks and renders tool_use / tool_result as
// brief placeholders so searches can still find tool-related sessions.
func flattenClaudeContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	// Try string form first.
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	// Otherwise expect an array of blocks.
	var blocks []map[string]any
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return ""
	}
	var sb strings.Builder
	for _, b := range blocks {
		blockType, _ := b["type"].(string)
		switch blockType {
		case "text", "thinking":
			if t, ok := b[blockType].(string); ok {
				if sb.Len() > 0 {
					sb.WriteByte('\n')
				}
				sb.WriteString(t)
			}
		case "tool_use":
			if name, ok := b["name"].(string); ok {
				if sb.Len() > 0 {
					sb.WriteByte('\n')
				}
				sb.WriteString("[tool_use: ")
				sb.WriteString(name)
				sb.WriteByte(']')
			}
		case "tool_result":
			for _, content := range flattenClaudeToolResultContent(b["content"]) {
				appendClaudeContentLine(&sb, content)
			}
		}
	}
	return sb.String()
}

func appendClaudeContentLine(sb *strings.Builder, text string) {
	if text == "" {
		return
	}
	if sb.Len() > 0 {
		sb.WriteByte('\n')
	}
	sb.WriteString(text)
}

func flattenClaudeToolResultContent(raw any) []string {
	switch content := raw.(type) {
	case string:
		return []string{content}
	case []any:
		out := make([]string, 0, len(content))
		for _, item := range content {
			switch v := item.(type) {
			case string:
				if v != "" {
					out = append(out, v)
				}
			case map[string]any:
				if text, ok := v["text"].(string); ok && text != "" {
					out = append(out, text)
				}
			}
		}
		return out
	default:
		return nil
	}
}

func parseClaudeTimestamp(s string) (time.Time, bool) {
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
