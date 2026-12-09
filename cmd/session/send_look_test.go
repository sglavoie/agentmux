package session

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/runtimesession"
	"github.com/sglavoie/agentmux/internal/screenstate"
	"github.com/sglavoie/agentmux/internal/session"
)

func TestSendLookShowsTheScreenAndWritesNothing(t *testing.T) {
	w := newSendWorld(t)
	w.sent(t, w.id(), "look-marker", "--no-enter")
	w.waitTyped(t, "look-marker", 1)
	before := w.operation(t)

	w.screen = screenstate.Blocked
	out, err := w.run(t, "", w.id(), "--look", "--json")
	if err != nil {
		t.Fatalf("send --look: %v\n%s", err, out)
	}
	var envelope struct {
		SchemaVersion int          `json:"schema_version"`
		Data          sendLookData `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil || envelope.SchemaVersion != 1 {
		t.Fatalf("decode %q: %v", out, err)
	}
	data := envelope.Data
	if data.RuntimeSessionID != w.id() || data.Backend != "tmux" || data.Project != "api" || data.Screen != "blocked" {
		t.Fatalf("payload = %+v", data)
	}
	if len(data.Lines) == 0 || !strings.Contains(strings.Join(data.Lines, "\n"), "look-marker") {
		t.Fatalf("lines = %q, want the screen's tail", data.Lines)
	}
	if last := data.Lines[len(data.Lines)-1]; strings.TrimSpace(last) == "" {
		t.Fatalf("the tail ends in a blank row: %q", data.Lines)
	}
	// Looking is not sending: nothing was typed, recorded, or asked of the daemon.
	queries := w.queries
	if text, err := w.run(t, "", w.id(), "--look"); err != nil || !strings.Contains(text, "look-marker") {
		t.Fatalf("text output = %q, %v", text, err)
	}
	if got := w.operation(t); got != before || w.queries != queries {
		t.Fatalf("a look recorded %q (was %q) and asked the daemon %d times", got, before, w.queries-queries)
	}
	w.waitTyped(t, "look-marker", 1)

	// A harness no adapter reads can still be looked at.
	w.noAdapter = true
	if out, err := w.run(t, "", w.id(), "--look", "--json"); err != nil || !strings.Contains(out, `"screen":"unknown"`) {
		t.Fatalf("look with no adapter = %q, %v", out, err)
	}
	for name, args := range map[string][]string{
		"with text":  {w.id(), "text", "--look"},
		"with a key": {w.id(), "--key", "y", "--look"},
		"with stdin": {w.id(), "--stdin", "--look"},
	} {
		out, err := w.run(t, "", append(args, "--json")...)
		if err == nil || closeErrorCode(t, out) != "invalid_arguments" {
			t.Errorf("%s: err=%v out=%s, want invalid_arguments", name, err, out)
		}
	}
}

func TestSendLookSearchContextIsReadOnlyAndCannotBeUsedWithInput(t *testing.T) {
	w := newSendWorld(t)
	w.sent(t, w.id(), "search-context-marker", "--no-enter")
	w.waitTyped(t, "search-context-marker", 1)
	before := w.operation(t)
	out, err := w.run(t, "", w.id(), "--look", "--search-context", "--json")
	if err != nil {
		t.Fatalf("look: %s %v", out, err)
	}
	var envelope struct {
		Data sendLookData `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.Data.Search == nil || envelope.Data.Search.Scope != "terminal_history" {
		t.Fatalf("search = %+v", envelope.Data.Search)
	}
	text, err := w.run(t, "", w.id(), "--look", "--search-context")
	if err != nil || !strings.HasPrefix(text, "Search (terminal_history): \"\"\n") || !strings.Contains(text, "search-context-marker") {
		t.Fatalf("text search context = %q, %v", text, err)
	}
	if w.operation(t) != before {
		t.Fatal("reading search wrote an input receipt")
	}
	out, err = w.run(t, "", w.id(), "never send this", "--search-context", "--json")
	if err == nil || !strings.Contains(out, "invalid_arguments") {
		t.Fatalf("input accepted: %s %v", out, err)
	}
	if w.operation(t) != before {
		t.Fatal("refused input wrote a receipt")
	}
}

// Unimplemented methods panic if looking tries to send or record input.
type promptLookTerminal struct {
	sendTerminal
	record runtimesession.Record
	text   string
}

func (term promptLookTerminal) Discover() ([]backend.Pane, error) {
	return []backend.Pane{{
		Ref:  backend.PaneID(term.record.Target.Ref),
		Vars: map[string]string{session.RuntimeSessionVar: string(term.record.ID)},
	}}, nil
}

func (term promptLookTerminal) Observe(ref backend.Ref) (backend.Screen, error) {
	return backend.Screen{Instance: term.record.Target.Instance, Pane: ref, Text: term.text, CapturedAt: time.Now()}, nil
}

func TestSendLookPromptJSONAndUnchangedText(t *testing.T) {
	previousJSON, previousSearch, previousClassify := sendJSON, sendSearchContext, sendClassify
	t.Cleanup(func() {
		sendJSON, sendSearchContext, sendClassify = previousJSON, previousSearch, previousClassify
	})
	sendSearchContext = false
	for _, tt := range []struct {
		file, harness, question, summary, first string
	}{
		{"claude_permission_prompt.txt", "claude", "Do you want to create perm-demo.txt?", "Do you want to create perm-demo.txt?", "Yes"},
		{"codex_prompt_command_approval.txt", "codex", "Would you like to run the following command?", "rm -f /tmp/amx-fixture-capture/perm-demo.txt", "Yes, proceed (y)"},
		{"copilot_permission_prompt.txt", "copilot", "Do you want to run this command?", "rm -f notes.txt", "Yes"},
		{"claude_idle_completed.txt", "claude", "", "", ""},
		{"codex_working.txt", "codex", "", "", ""},
		{"unreadable choices", "", "", "", ""},
	} {
		t.Run(tt.file, func(t *testing.T) {
			text := "Allow?\n1. Yes\n3. No"
			sendClassify = func(string, string) (screenstate.State, bool) { return screenstate.Blocked, true }
			if tt.harness != "" {
				data, err := os.ReadFile(filepath.Join("..", "..", "internal", "screenstate", "testdata", tt.file))
				if err != nil {
					t.Fatal(err)
				}
				text = string(data)
				adapter, ok := screenstate.For(tt.harness)
				if !ok {
					t.Fatalf("no adapter for %s", tt.harness)
				}
				sendClassify = func(_, screen string) (screenstate.State, bool) { return adapter.Classify(screen).State, true }
			}
			record := runtimesession.Record{ID: "rs-look", Project: "api", Target: &runtimesession.Target{Ref: "%1"}}
			term := promptLookTerminal{record: record, text: text}
			var output bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetOut(&output)
			sendJSON = true
			if err := runSendLook(cmd, term, record); err != nil {
				t.Fatal(err)
			}
			var envelope struct {
				Data struct {
					Screen string          `json:"screen"`
					Lines  []string        `json:"lines"`
					Prompt json.RawMessage `json:"prompt"`
				} `json:"data"`
			}
			if err := json.Unmarshal(output.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if tt.first == "" {
				if envelope.Data.Prompt != nil {
					t.Fatalf("prompt must be omitted: %s", output.String())
				}
			} else {
				// Decode independently of the production payload tags.
				var prompt struct {
					Question string `json:"question"`
					Summary  string `json:"summary"`
					Options  []struct {
						Key      string `json:"key"`
						Label    string `json:"label"`
						Selected *bool  `json:"selected"`
					} `json:"options"`
				}
				if err := json.Unmarshal(envelope.Data.Prompt, &prompt); err != nil {
					t.Fatal(err)
				}
				if envelope.Data.Screen != "blocked" || prompt.Question != tt.question || prompt.Summary != tt.summary || len(prompt.Options) != 3 {
					t.Fatalf("payload = %s", output.String())
				}
				for i, option := range prompt.Options {
					if option.Key != string(rune('1'+i)) || option.Selected == nil || *option.Selected != (i == 0) {
						t.Fatalf("option %d = %+v", i+1, option)
					}
				}
				if prompt.Options[0].Label != tt.first {
					t.Fatalf("first label = %q", prompt.Options[0].Label)
				}
			}
			output.Reset()
			sendJSON = false
			if err := runSendLook(cmd, term, record); err != nil {
				t.Fatal(err)
			}
			if want := strings.Join(envelope.Data.Lines, "\n") + "\n"; output.String() != want {
				t.Fatalf("plain text = %q; want %q", output.String(), want)
			}
		})
	}
}
