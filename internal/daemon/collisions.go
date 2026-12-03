package daemon

// The collision radar. Every completed file-writing tool call records the
// files it changed on the window that made it. A file two live windows both
// changed within the collision window is a collision: each window lists the
// other as a peer, and the overlap raises one notification on the window whose
// change completed it. Records live on the window state, so a closed window's
// edits leave with it, and they are never persisted.

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/daemon/state"
	"github.com/sglavoie/agentmux/internal/hookevent"
)

// defaultCollisionWindow is how long a change keeps a file on the radar. It is
// long enough to span an agent's working stretch on a change and short enough
// that yesterday's edits do not flag today's work.
const defaultCollisionWindow = 2 * time.Hour

// maxWindowEdits bounds one window's edit record. The oldest records go first.
const maxWindowEdits = 512

// collisionNotifyAction is the notification action a new collision raises.
const collisionNotifyAction = "collision"

// isCompletedToolEvent reports a successful tool completion. A failed or
// denied call changed nothing, and a PreToolUse has not changed anything yet.
func isCompletedToolEvent(event string) bool {
	switch event {
	case "PostToolUse", "postToolUse":
		return true
	}
	return false
}

// collisionWindowOrDefault is the configured collision window, or the default.
func (h *Handler) collisionWindowOrDefault() time.Duration {
	if h.collisionWindow > 0 {
		return h.collisionWindow
	}
	return defaultCollisionWindow
}

// SetCollisionWindow sets how long a change keeps a file on the radar. Zero or
// less restores the default. Set once at startup.
func (h *Handler) SetCollisionWindow(d time.Duration) {
	h.collisionWindow = d
}

// recordHookEdits records the files a completed writing tool changed on
// windowID and announces any collision the change completes.
func (h *Handler) recordHookEdits(windowID int, event string, payload hookevent.HookPayload, now time.Time) {
	if windowID <= 0 || !isCompletedToolEvent(event) {
		return
	}
	paths := hookevent.EditedPaths(payload)
	if len(paths) == 0 {
		return
	}
	cwd := strings.TrimSpace(payload.CWD)
	if !filepath.IsAbs(cwd) {
		cwd = h.windowDirectory(windowID)
	}
	resolved := hookevent.ResolveEditedPaths(paths, cwd)
	for i, path := range resolved {
		resolved[i] = canonicalEditPath(path)
	}
	if len(resolved) == 0 {
		return
	}

	type announcement struct {
		title, account string
		pipeMode       bool
	}
	var announce *announcement
	h.stateMu.Lock()
	st, ok := h.store[windowID]
	if !ok {
		h.stateMu.Unlock()
		return
	}
	horizon := now.Add(-h.collisionWindowOrDefault())
	if st.Edits == nil {
		st.Edits = make(map[string]state.EditRecord, len(resolved))
	}
	pruneEditsLocked(st, horizon)
	for _, path := range resolved {
		record := st.Edits[path]
		record.At = now
		st.Edits[path] = record
	}
	trimEditsLocked(st)
	collided := false
	for _, path := range resolved {
		for peerID, peer := range h.store {
			if peerID == windowID {
				continue
			}
			peerRecord, edited := peer.Edits[path]
			if !edited || peerRecord.At.Before(horizon) {
				continue
			}
			collided = true
			record := st.Edits[path]
			if record.Notified {
				continue
			}
			record.Notified = true
			st.Edits[path] = record
			peerRecord.Notified = true
			peer.Edits[path] = peerRecord
			if announce == nil {
				announce = &announcement{
					title:    st.LastSessionTitle,
					account:  st.LastAccount,
					pipeMode: st.LastPipeMode,
				}
			}
		}
	}
	if collided {
		h.companionDirty()
	}
	h.stateMu.Unlock()
	if announce != nil {
		h.maybeNotify(windowID, announce.title, announce.account, collisionNotifyAction, announce.pipeMode)
	}
}

// windowDirectory is the directory a runtime session was launched in, the
// fallback base for a payload that names no working directory.
func (h *Handler) windowDirectory(windowID int) string {
	h.stateMu.Lock()
	defer h.stateMu.Unlock()
	binding, ok := h.runtimeRoutes.binding(windowID)
	if !ok {
		return ""
	}
	return h.runtimeLabels[binding.runtime].directory
}

// canonicalEditPath resolves symbolic links in the file's directory, so two
// sessions that reach one checkout by different spellings (macOS /var and
// /private/var, a symlinked home) see one file. The file itself may not exist
// yet or any more, so only its directory is resolved.
func canonicalEditPath(path string) string {
	dir, base := filepath.Split(path)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return path
	}
	return filepath.Join(real, base)
}

// pruneEditsLocked forgets records older than horizon. Callers hold stateMu.
func pruneEditsLocked(st *state.WindowState, horizon time.Time) {
	for path, record := range st.Edits {
		if record.At.Before(horizon) {
			delete(st.Edits, path)
		}
	}
}

// trimEditsLocked drops the oldest records past maxWindowEdits. Callers hold
// stateMu.
func trimEditsLocked(st *state.WindowState) {
	excess := len(st.Edits) - maxWindowEdits
	if excess <= 0 {
		return
	}
	paths := make([]string, 0, len(st.Edits))
	for path := range st.Edits {
		paths = append(paths, path)
	}
	slices.SortFunc(paths, func(a, b string) int {
		return st.Edits[a].At.Compare(st.Edits[b].At)
	})
	for _, path := range paths[:excess] {
		delete(st.Edits, path)
	}
}

// collisionsLocked projects every window's collisions: for each file a window
// changed within the collision window, the other windows that changed it too.
// Collisions are ordered newest first and peers by window. Callers hold
// stateMu.
func (h *Handler) collisionsLocked(now time.Time) map[int][]protocol.EditCollision {
	horizon := now.Add(-h.collisionWindowOrDefault())
	editors := map[string][]int{}
	for id, st := range h.store {
		for path, record := range st.Edits {
			if !record.At.Before(horizon) {
				editors[path] = append(editors[path], id)
			}
		}
	}
	out := map[int][]protocol.EditCollision{}
	for path, ids := range editors {
		if len(ids) < 2 {
			continue
		}
		slices.Sort(ids)
		latest := int64(0)
		for _, id := range ids {
			latest = max(latest, h.store[id].Edits[path].At.Unix())
		}
		for _, id := range ids {
			collision := protocol.EditCollision{Path: path, At: latest}
			for _, peerID := range ids {
				if peerID == id {
					continue
				}
				collision.Peers = append(collision.Peers, protocol.EditPeer{
					WindowID:         peerID,
					RuntimeSessionID: h.runtimeSessionIDLocked(peerID),
					Title:            h.peerTitleLocked(peerID),
					At:               h.store[peerID].Edits[path].At.Unix(),
				})
			}
			out[id] = append(out[id], collision)
		}
	}
	for id := range out {
		slices.SortFunc(out[id], func(a, b protocol.EditCollision) int {
			if a.At != b.At {
				return int(b.At - a.At)
			}
			return strings.Compare(a.Path, b.Path)
		})
	}
	return out
}

// runtimeSessionIDLocked is the runtime session holding slot, or empty.
// Callers hold stateMu.
func (h *Handler) runtimeSessionIDLocked(slot int) string {
	binding, ok := h.runtimeRoutes.binding(slot)
	if !ok {
		return ""
	}
	return binding.runtime
}

// peerTitleLocked names a peer the way the operator knows it: the session's
// given name, its group title, its project, or the last title a hook reported.
// Callers hold stateMu.
func (h *Handler) peerTitleLocked(slot int) string {
	if binding, ok := h.runtimeRoutes.binding(slot); ok {
		label := h.runtimeLabels[binding.runtime]
		for _, candidate := range []string{label.name, label.title, label.project} {
			if strings.TrimSpace(candidate) != "" {
				return candidate
			}
		}
	}
	if st, ok := h.store[slot]; ok {
		return st.LastSessionTitle
	}
	return ""
}
