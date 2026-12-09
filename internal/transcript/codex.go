package transcript

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/sglavoie/agentmux/internal/harness"
	"github.com/sglavoie/agentmux/internal/textutil"
)

// CodexReader parses transcripts written by the Codex harness.
//
// Layout: <homeDir>/sessions/YYYY/MM/DD/rollout-*.jsonl
// Each line is a JSON envelope of the form {timestamp, type, payload}.
// The first line is always a `session_meta` record carrying the canonical
// session id and starting cwd; subsequent lines mix `response_item`,
// `event_msg`, `turn_context`, etc. The reader treats all fields as
// optional and skips anything it cannot understand.
type CodexReader struct{}

// NewCodexReader returns a ready-to-use Codex reader.
func NewCodexReader() CodexReader { return CodexReader{} }

// Harness reports the canonical harness name this reader speaks for.
func (CodexReader) Harness() string { return harness.Codex }

// rolloutPrefix is the filename prefix Codex uses for every transcript.
const rolloutPrefix = "rollout-"

// codexEnvelope is the outer record carried on every line.
type codexEnvelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

// codexSessionMetaPayload is the payload of the first record of every file.
type codexSessionMetaPayload struct {
	ID         string          `json:"id"`
	Timestamp  string          `json:"timestamp"`
	CWD        string          `json:"cwd"`
	Originator string          `json:"originator"`
	Source     json.RawMessage `json:"source"`
}

// codexResponseItemPayload covers the four response_item flavours used:
// message, reasoning, function_call, function_call_output. Unused fields
// are simply absent on a given record.
type codexResponseItemPayload struct {
	Type    string              `json:"type"`
	Role    string              `json:"role"`
	Content []codexContentBlock `json:"content"`
	Name    string              `json:"name"`
	Output  string              `json:"output"`
}

type codexContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// codexEventMsgPayload covers the event_msg flavours. Only user_message is
// promoted into the conversation transcript; the rest (task_started,
// task_completed, ...) are ignored.
type codexEventMsgPayload struct {
	Type    string              `json:"type"`
	Message string              `json:"message"`
	Item    *codexCompletedItem `json:"item"`
}

// codexCompletedItem is the nested item carried by Codex 0.148+
// event_msg/item_completed records. Only UserMessage items are conversation
// input; the other completed item types describe assistant output, reasoning,
// and tool activity already represented elsewhere in the rollout.
type codexCompletedItem struct {
	Type    string              `json:"type"`
	Content []codexContentBlock `json:"content"`
}

// Discover walks <homeDir>/sessions/YYYY/MM/DD/ and returns one SessionMeta
// per rollout-*.jsonl file. Per-file errors are logged at debug level so a
// single corrupt session cannot hide the rest.
func (r CodexReader) Discover(homeDir string, opts DiscoverOptions) ([]SessionMeta, error) {
	if homeDir == "" {
		return nil, nil
	}
	root := harness.Lookup(harness.Codex).TranscriptsDir(homeDir)
	if _, err := os.Stat(root); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var out []SessionMeta
	// unparsed holds the files taken from opts.Superseded, which carry only
	// what choosing a segment needs and are parsed if they are kept.
	unparsed := make(map[string]os.FileInfo)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			slog.Debug("transcript.codex: walk error", "path", path, "err", walkErr)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, rolloutPrefix) || !strings.HasSuffix(name, ".jsonl") {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			slog.Debug("transcript.codex: skip file", "path", path, "err", err)
			return nil
		}
		if !opts.MinTime.IsZero() && info.ModTime().Before(opts.MinTime) {
			return nil
		}
		if opts.Cached != nil {
			if meta, ok := opts.Cached(path, info.Size(), info.ModTime()); ok {
				out = append(out, meta)
				return nil
			}
		}
		if opts.Superseded != nil {
			if meta, ok := opts.Superseded(path, info.Size(), info.ModTime()); ok {
				unparsed[path] = info
				out = append(out, meta)
				return nil
			}
		}
		meta, err := r.parseFile(path, info)
		if err != nil {
			slog.Debug("transcript.codex: skip file", "path", path, "err", err)
			return nil
		}
		out = append(out, meta)
		return nil
	})
	if err != nil {
		return nil, err
	}
	kept, superseded := latestCodexSegments(out)
	out = kept[:0]
	for _, meta := range kept {
		if info, ok := unparsed[meta.Path]; ok {
			// The segment that won before is gone or older now, so the one
			// set aside is the conversation again and needs its full parse.
			parsed, err := r.parseFile(meta.Path, info)
			if err != nil {
				slog.Debug("transcript.codex: skip file", "path", meta.Path, "err", err)
				continue
			}
			meta = parsed
		}
		out = append(out, meta)
	}
	if opts.Supersede != nil {
		for _, meta := range superseded {
			opts.Supersede(meta)
		}
	}
	applyCodexThreadNames(homeDir, out)
	return out, nil
}

// latestCodexSegments keeps one rollout per session ID. Codex's paginated
// history continues a conversation in a second file named
// rollout-<ts>-<id>_<segment>.jsonl whose session_meta repeats the original ID,
// and an index keyed by (harness, id) that saw both would let each refresh
// overwrite the entry with whichever file it parsed last — dropping the search
// sidecar whenever the two disagreed. The segment with the latest activity is
// the conversation as it now stands and the one a resume continues, so it is
// the one kept; ties fall to the later modification time, then the later path,
// so the choice does not depend on walk order. The segments set aside are
// returned too, so a refresh can remember them instead of parsing them again.
func latestCodexSegments(metas []SessionMeta) (out, superseded []SessionMeta) {
	kept := make(map[string]int, len(metas))
	out = metas[:0]
	for _, meta := range metas {
		if meta.ID == "" {
			out = append(out, meta)
			continue
		}
		at, seen := kept[meta.ID]
		if !seen {
			kept[meta.ID] = len(out)
			out = append(out, meta)
			continue
		}
		if codexSegmentIsLater(meta, out[at]) {
			superseded = append(superseded, out[at])
			out[at] = meta
			continue
		}
		superseded = append(superseded, meta)
	}
	return out, superseded
}

func codexSegmentIsLater(a, b SessionMeta) bool {
	if !a.LastAt.Equal(b.LastAt) {
		return a.LastAt.After(b.LastAt)
	}
	if !a.FileModTime.Equal(b.FileModTime) {
		return a.FileModTime.After(b.FileModTime)
	}
	return a.Path > b.Path
}

// codexParseHookForTest lets same-package tests see which rollouts discovery
// parses without changing the production parse path. It is atomic because
// the reader's other tests run in parallel with the one that sets it.
var codexParseHookForTest atomic.Pointer[func(path string)]

// codexSessionIndex is the file Codex records thread names in, one
// {"id","thread_name","updated_at"} line per rename, beside sessions/.
const codexSessionIndex = "session_index.jsonl"

// applyCodexThreadNames sets each session's Title from Codex's session index.
// A rename touches only the index, never the rollout, so the title is read on
// every discovery rather than cached with the parsed transcript. The latest
// line for an ID is its current name. A missing or unreadable index leaves
// every title empty: titles decorate a list and are never worth an error.
func applyCodexThreadNames(homeDir string, metas []SessionMeta) {
	// Cached rollout metadata can still hold a previous name after the
	// separate naming index disappears or becomes unreadable.
	for i := range metas {
		metas[i].Title = ""
	}
	f, err := os.Open(filepath.Join(homeDir, codexSessionIndex))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Debug("transcript.codex: session index unreadable", "home", homeDir, "err", err)
		}
		return
	}
	defer func() { _ = f.Close() }()
	names := map[string]string{}
	scanner := newJSONLScanner(f)
	for scanner.Scan() {
		var entry struct {
			ID         string `json:"id"`
			ThreadName string `json:"thread_name"`
		}
		if json.Unmarshal(scanner.Bytes(), &entry) != nil || entry.ID == "" {
			continue
		}
		names[entry.ID] = strings.TrimSpace(entry.ThreadName)
	}
	for i := range metas {
		metas[i].Title = textutil.Snippet(names[metas[i].ID], snippetMaxLen)
	}
}

// ReadMessages decodes a single transcript into role-tagged Message entries
// suitable for display and substring search. Non-conversation records
// (session_meta, turn_context, reasoning, task_started, ...) are skipped.
// User turns are taken from the canonical, clean event_msg user records so the
// auto-injected developer prompt and <environment_context> response_item
// records do not pollute the transcript.
func (r CodexReader) ReadMessages(path string) ([]Message, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	scanner := newJSONLScanner(f)

	var msgs []Message
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var env codexEnvelope
		if err := json.Unmarshal(line, &env); err != nil {
			slog.Debug("transcript.codex: malformed line", "path", path, "err", err)
			continue
		}
		ts, _ := parseCodexTimestamp(env.Timestamp)
		switch env.Type {
		case "event_msg":
			var p codexEventMsgPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			if text, user := cleanCodexUserMessage(p); user && text != "" {
				msgs = append(msgs, Message{Role: "user", Text: text, Timestamp: ts})
			}
		case "response_item":
			var p codexResponseItemPayload
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				continue
			}
			switch p.Type {
			case "message":
				// Skip developer/system injections and the user record
				// duplicated by event_msg/user_message above.
				if p.Role != "assistant" {
					continue
				}
				if text := flattenCodexContent(p.Content); text != "" {
					msgs = append(msgs, Message{Role: "assistant", Text: text, Timestamp: ts})
				}
			case "function_call":
				if p.Name != "" {
					msgs = append(msgs, Message{
						Role:      "tool",
						Text:      "[tool_use: " + p.Name + "]",
						Timestamp: ts,
					})
				}
			case "function_call_output":
				if p.Output != "" {
					msgs = append(msgs, Message{Role: "tool", Text: p.Output, Timestamp: ts})
				}
			}
		}
	}
	return msgs, scanner.Err()
}

// ClassifySession inspects only Codex session metadata. Native subagents,
// non-interactive exec sessions, and ASL workers are automated; a recognized
// interactive thread/origin marker is required for main.
func (r CodexReader) ClassifySession(path string) (SessionClass, error) {
	f, err := os.Open(path)
	if err != nil {
		return SessionClassUnknown, err
	}
	defer func() { _ = f.Close() }()

	scanner := newJSONLScanner(f)
	evidence := sessionClassEvidence{}
	for scanner.Scan() {
		var env codexEnvelope
		if json.Unmarshal(scanner.Bytes(), &env) != nil || env.Type != "session_meta" {
			continue
		}
		var payload codexSessionMetaPayload
		if json.Unmarshal(env.Payload, &payload) != nil {
			continue
		}
		observeCodexSessionMeta(&evidence, payload.Originator, payload.Source)
		return evidence.class(), nil
	}
	if err := scanner.Err(); err != nil {
		return SessionClassUnknown, err
	}
	return evidence.class(), nil
}
