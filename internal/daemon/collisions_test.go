package daemon

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/daemon/activity"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
)

// sendToolHook delivers one tool hook with a raw payload through the hook
// ingress, as the indicator does.
func sendToolHook(t *testing.T, h *Handler, windowID int, harnessName, event, payload string) {
	t.Helper()
	resp := h.Handle(protocol.Request{
		Type: protocol.TypeHookEvent, WindowID: windowID, Event: event,
		Harness: harnessName, SessionTitle: "W:api", PayloadJSON: payload,
	})
	if !resp.OK {
		t.Fatalf("hook %s rejected: %s", event, resp.Error)
	}
}

func claudeEdit(path string) string {
	input, _ := json.Marshal(map[string]string{"file_path": path, "old_string": "a", "new_string": "b"})
	return `{"hook_event_name":"PostToolUse","tool_name":"Edit","cwd":"/","tool_input":` + string(input) + `}`
}

func codexPatch(cwd string, files ...string) string {
	var patch strings.Builder
	patch.WriteString("*** Begin Patch\n")
	for _, file := range files {
		patch.WriteString("*** Update File: " + file + "\n@@\n-a\n+b\n")
	}
	patch.WriteString("*** End Patch\n")
	input, _ := json.Marshal(map[string]string{"command": patch.String()})
	return `{"hook_event_name":"PostToolUse","tool_name":"apply_patch","cwd":"` + cwd + `","tool_input":` + string(input) + `}`
}

func collisionsOf(h *Handler, windowID int) []protocol.EditCollision {
	return h.Handle(protocol.Request{Type: protocol.TypeStateQuery}).States[windowID].Collisions
}

func TestCollisionAcrossHarnessesListsEachPeerAndNotifiesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		notifier, rec := newTestNotifier(&config.NotificationConfig{})
		h := NewHandler(activity.NewStateGuard(time.Hour), notifier)
		repo := t.TempDir()
		file := filepath.Join(repo, "internal", "a.go")

		sendToolHook(t, h, 7, "claude", "PostToolUse", claudeEdit(file))
		if got := collisionsOf(h, 7); len(got) != 0 {
			t.Fatalf("a lone editor collides: %+v", got)
		}
		sendToolHook(t, h, 8, "codex", "PostToolUse", codexPatch(repo, "internal/a.go", "internal/b.go"))
		synctest.Wait()

		for _, tc := range []struct{ self, peer int }{{7, 8}, {8, 7}} {
			got := collisionsOf(h, tc.self)
			if len(got) != 1 || got[0].Path != canonicalEditPath(file) {
				t.Fatalf("window %d collisions = %+v", tc.self, got)
			}
			if len(got[0].Peers) != 1 || got[0].Peers[0].WindowID != tc.peer || got[0].Peers[0].Title != "W:api" {
				t.Fatalf("window %d peers = %+v", tc.self, got[0].Peers)
			}
		}
		calls := rec.snapshot()
		if len(calls) != 1 || calls[0].windowID != 8 || calls[0].subtitle != "Edit collision" {
			t.Fatalf("notifications = %+v, want one for the completing window", calls)
		}

		// Further edits of the same file by either side announce nothing new.
		time.Sleep(11 * time.Second)
		sendToolHook(t, h, 7, "claude", "PostToolUse", claudeEdit(file))
		sendToolHook(t, h, 8, "codex", "PostToolUse", codexPatch(repo, "internal/a.go"))
		synctest.Wait()
		if got := rec.len(); got != 1 {
			t.Fatalf("repeat edits notified again: %+v", rec.snapshot())
		}
	})
}

func TestCollisionIgnoresSeparateWorktreesReadsAndFailures(t *testing.T) {
	h := newTestHandler()
	main, worktree := t.TempDir(), t.TempDir()
	sendToolHook(t, h, 7, "claude", "PostToolUse", claudeEdit(filepath.Join(main, "a.go")))
	sendToolHook(t, h, 8, "claude", "PostToolUse", claudeEdit(filepath.Join(worktree, "a.go")))
	sendToolHook(t, h, 9, "claude", "PostToolUse",
		`{"tool_name":"Read","tool_input":{"file_path":"`+filepath.Join(main, "a.go")+`"}}`)
	sendToolHook(t, h, 10, "claude", "PostToolUseFailure", claudeEdit(filepath.Join(main, "a.go")))
	sendToolHook(t, h, 11, "claude", "PreToolUse", claudeEdit(filepath.Join(main, "a.go")))
	for _, id := range []int{7, 8, 9, 10, 11} {
		if got := collisionsOf(h, id); len(got) != 0 {
			t.Fatalf("window %d collides: %+v", id, got)
		}
	}
	wire, _ := json.Marshal(h.Handle(protocol.Request{Type: protocol.TypeStateQuery}).States[7])
	if strings.Contains(string(wire), "collisions") {
		t.Fatalf("collision-free window changed the response shape: %s", wire)
	}
}

func TestCollisionAgesOutAndLeavesWithTheWindow(t *testing.T) {
	h := newTestHandler()
	h.SetCollisionWindow(time.Hour)
	repo := t.TempDir()
	file := filepath.Join(repo, "a.go")
	sendToolHook(t, h, 7, "claude", "PostToolUse", claudeEdit(file))
	sendToolHook(t, h, 8, "claude", "PostToolUse", claudeEdit(file))
	if len(collisionsOf(h, 7)) != 1 {
		t.Fatal("collision not reported")
	}

	path := canonicalEditPath(file)
	h.stateMu.Lock()
	record := h.store[7].Edits[path]
	record.At = record.At.Add(-2 * time.Hour)
	h.store[7].Edits[path] = record
	h.stateMu.Unlock()
	if got := collisionsOf(h, 8); len(got) != 0 {
		t.Fatalf("aged-out edit still collides: %+v", got)
	}

	sendToolHook(t, h, 7, "claude", "PostToolUse", claudeEdit(file))
	if len(collisionsOf(h, 8)) != 1 {
		t.Fatal("fresh edit did not collide again")
	}
	h.stateMu.Lock()
	h.dropClosedWindowsLocked(time.Now(), map[int]struct{}{7: {}})
	h.stateMu.Unlock()
	if got := collisionsOf(h, 8); len(got) != 0 {
		t.Fatalf("closed window still collides: %+v", got)
	}
}

func TestCollisionRelativePathsNeedAnAbsoluteDirectory(t *testing.T) {
	h := newTestHandler()
	repo := t.TempDir()
	sendToolHook(t, h, 7, "codex", "PostToolUse", codexPatch("", "a.go"))
	sendToolHook(t, h, 8, "codex", "PostToolUse", codexPatch("", "a.go"))
	if got := collisionsOf(h, 7); len(got) != 0 {
		t.Fatalf("relative paths without a directory collided: %+v", got)
	}
	sendToolHook(t, h, 7, "codex", "PostToolUse", codexPatch(repo, "a.go"))
	sendToolHook(t, h, 8, "claude", "PostToolUse", claudeEdit(filepath.Join(repo, "a.go")))
	if got := collisionsOf(h, 7); len(got) != 1 {
		t.Fatalf("relative and absolute spellings of one file did not collide: %+v", got)
	}
}

func TestCollisionNotificationRespectsConfig(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		off := false
		notifier, rec := newTestNotifier(&config.NotificationConfig{Collision: &off})
		h := NewHandler(activity.NewStateGuard(time.Hour), notifier)
		file := filepath.Join(t.TempDir(), "a.go")
		sendToolHook(t, h, 7, "claude", "PostToolUse", claudeEdit(file))
		sendToolHook(t, h, 8, "claude", "PostToolUse", claudeEdit(file))
		synctest.Wait()
		if rec.len() != 0 {
			t.Fatalf("disabled collision notification fired: %+v", rec.snapshot())
		}
		if len(collisionsOf(h, 8)) != 1 {
			t.Fatal("disabling the notification hid the collision")
		}
	})
}

func TestTrimEditsKeepsNewest(t *testing.T) {
	h := newTestHandler()
	dir := t.TempDir()
	for i := range maxWindowEdits + 5 {
		sendToolHook(t, h, 7, "claude", "PostToolUse", claudeEdit(filepath.Join(dir, strings.Repeat("f", i%40+1)+string(rune('a'+i/40))+".go")))
	}
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	if got := len(h.store[7].Edits); got != maxWindowEdits {
		t.Fatalf("edits = %d, want %d", got, maxWindowEdits)
	}
}
