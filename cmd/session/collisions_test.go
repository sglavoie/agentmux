package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

func collisionStates() map[int]protocol.WindowStateSnapshot {
	peer := func(id int, rs, title string, at int64) protocol.EditPeer {
		return protocol.EditPeer{WindowID: id, RuntimeSessionID: rs, Title: title, At: at}
	}
	return map[int]protocol.WindowStateSnapshot{
		1: {Collisions: []protocol.EditCollision{
			{Path: "/repo/a.go", At: 200, Peers: []protocol.EditPeer{peer(2, "rs-b", "api 🐙", 200)}},
			{Path: "/repo/b.go", At: 100, Peers: []protocol.EditPeer{peer(2, "rs-b", "api 🐙", 100), peer(3, "", "", 90)}},
		}},
		2: {Collisions: []protocol.EditCollision{
			{Path: "/repo/a.go", At: 200, Peers: []protocol.EditPeer{peer(1, "rs-a", "api 🦊", 150)}},
			{Path: "/repo/b.go", At: 100, Peers: []protocol.EditPeer{peer(1, "rs-a", "api 🦊", 95), peer(3, "", "", 90)}},
		}},
		3: {Collisions: []protocol.EditCollision{
			{Path: "/repo/b.go", At: 100, Peers: []protocol.EditPeer{peer(1, "rs-a", "api 🦊", 95), peer(2, "rs-b", "api 🐙", 100)}},
		}},
		4: {IconState: "bolt"},
	}
}

func TestBuildCollisionReportGroupsByFile(t *testing.T) {
	report := buildCollisionReport(collisionStates())
	if len(report.Collisions) != 2 || report.Collisions[0].Path != "/repo/a.go" || report.Collisions[1].Path != "/repo/b.go" {
		t.Fatalf("report = %+v", report)
	}
	a := report.Collisions[0]
	if len(a.Sessions) != 2 || a.Sessions[0].Title != "api 🐙" || a.Sessions[1].RuntimeSessionID != "rs-a" {
		t.Fatalf("a.go sessions = %+v", a.Sessions)
	}
	if got := len(report.Collisions[1].Sessions); got != 3 {
		t.Fatalf("b.go sessions = %d, want 3", got)
	}
}

func runCollisionsCommand(t *testing.T, jsonOutput bool, daemon func(protocol.Request) (protocol.Response, error)) (string, error) {
	t.Helper()
	previous, previousJSON := sessionCommandsDaemon, sessionCollisionsJSON
	t.Cleanup(func() { sessionCommandsDaemon, sessionCollisionsJSON = previous, previousJSON })
	sessionCommandsDaemon, sessionCollisionsJSON = daemon, jsonOutput
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	err := runSessionCollisions(cmd, nil)
	return out.String(), err
}

func TestSessionCollisionsCommand(t *testing.T) {
	answer := func(states map[int]protocol.WindowStateSnapshot) func(protocol.Request) (protocol.Response, error) {
		return func(req protocol.Request) (protocol.Response, error) {
			if req.Type != protocol.TypeStateQuery {
				t.Fatalf("request = %s", req.Type)
			}
			return protocol.Response{OK: true, States: states}, nil
		}
	}

	text, err := runCollisionsCommand(t, false, answer(collisionStates()))
	if err != nil || !strings.Contains(text, "⚠ /repo/a.go\n  api 🐙") || !strings.Contains(text, "untitled session") ||
		!strings.Contains(text, "fork-worktree") {
		t.Fatalf("text = %q, err = %v", text, err)
	}

	text, err = runCollisionsCommand(t, false, answer(nil))
	if err != nil || !strings.HasPrefix(text, "No collisions") {
		t.Fatalf("empty text = %q, err = %v", text, err)
	}

	raw, err := runCollisionsCommand(t, true, answer(nil))
	var envelope struct {
		SchemaVersion int             `json:"schema_version"`
		Data          collisionReport `json:"data"`
	}
	if err != nil || json.Unmarshal([]byte(raw), &envelope) != nil || envelope.SchemaVersion != 1 ||
		envelope.Data.Collisions == nil || !strings.Contains(raw, `"collisions":[]`) {
		t.Fatalf("empty json = %q, err = %v", raw, err)
	}

	raw, err = runCollisionsCommand(t, true, func(protocol.Request) (protocol.Response, error) {
		return protocol.Response{}, errors.New("dial: no such file")
	})
	if err == nil || !strings.Contains(raw, `"code":"daemon_unavailable"`) {
		t.Fatalf("unavailable json = %q, err = %v", raw, err)
	}
}

func TestCollisionAge(t *testing.T) {
	now := time.Unix(10_000, 0)
	for at, want := range map[int64]string{9_990: "just now", 9_000: "16m ago", 2_000: "2h13m ago"} {
		if got := collisionAge(now, at); got != want {
			t.Errorf("age(%d) = %q, want %q", at, got, want)
		}
	}
}
