package commands

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/sglavoie/agentmux/internal/actions"
	"github.com/sglavoie/agentmux/internal/backend"
	"github.com/sglavoie/agentmux/internal/config"
	"github.com/sglavoie/agentmux/internal/conversation"
	"github.com/sglavoie/agentmux/internal/daemon/protocol"
	"github.com/sglavoie/agentmux/internal/runtimesession"
	"github.com/sglavoie/agentmux/internal/session"
)

// This file lets the TUI discover sessions on the private tmux server, read
// their screens, and show them by attaching this terminal.
//
// The TUI uses process-local integers for selection and previews. Daemon state
// is re-keyed onto those integers as it arrives; external requests use the
// backend reference or runtime session ID.

// PortableTerminals contains the tmux dependencies a surface uses.
type PortableTerminals struct {
	// Tmux is the private tmux server. Nil means tmux sessions are neither
	// listed nor launched.
	Tmux backend.TargetLauncher
	// Launch is the backend new agents start on.
	Launch runtimesession.BackendKind
	// LaunchSource explains the already-resolved destination.
	LaunchSource string
	// Registry records tmux launches. Nil means the default registry file.
	Registry *runtimesession.Store
	// Attach builds the command that attaches this terminal to a portable
	// session. It returns when the operator detaches.
	Attach func(session.RunningSession) (*exec.Cmd, error)
	// Desktop hands a view to the desktop workspace hosting this surface, by
	// way of the daemon. Nil for a surface in an ordinary terminal. When it
	// is set, showing a session, a pager, a shell, or an editor asks the
	// workspace for a view of its own, and only a refusal falls back to
	// taking over this terminal.
	Desktop func(protocol.WorkspaceViewRequest) error
	// Switch moves the terminal this surface is a popup over to a portable
	// session. Nil for a surface that owns its terminal. When it is set the
	// surface is the dashboard of that one terminal: showing a session
	// switches the terminal to it, and the surface then ends, which closes
	// the popup. Attaching from inside the popup would nest a second client
	// in it instead.
	Switch func(session.RunningSession) error
	// Send writes input to a portable session's agent with nothing attached,
	// under every rule `amx send` holds it to. Nil means sessions cannot be
	// sent to from this surface.
	Send func(session.RunningSession, SendRequest) (SendReport, error)
}

// Portable is the process's portable terminal set, installed once by the
// command that starts a surface, before its program runs.
var Portable PortableTerminals

// ErrNoTerminal reports an action that needs a terminal backend this surface
// was not started with.
var ErrNoTerminal = errors.New("no terminal backend is available for this action")

// errNoAttach reports a portable session with no way to show it here.
var errNoAttach = errors.New("this session cannot be attached from here")

// PortableIDBase is the first process-local ID given to a portable session.
// It sits above the daemon's own synthetic slots so the two can never be
// confused in a log.
const PortableIDBase = 1 << 41

var portableIDs = struct {
	sync.Mutex
	byKey map[string]int
	// listed is the last discovery, by process-local ID. It is what lets an
	// effect that was handed only a tab or window ID find the session behind
	// a portable one.
	listed map[int]session.RunningSession
	// order is the same discovery in the order it was listed, which is what
	// an outage keeps showing.
	order []int
	// lost marks the listed sessions whose server is gone. They stay listed
	// until the operator closes them or a server answers again.
	lost map[int]bool
}{byKey: map[string]int{}}

// PortableOutage says why the portable rows of a refresh are not a fresh
// listing: the backend could not be read (Err), or its server is gone and took
// Lost sessions with it. Either way the rows are the last ones listed, kept so
// that a failing backend degrades the list instead of emptying it.
type PortableOutage struct {
	Err  error
	Kept int
	Lost int
}

func (o *PortableOutage) Error() string {
	if o.Err != nil {
		return fmt.Sprintf("tmux is not answering; showing the last %s listed (%v)", countedSessions(o.Kept), o.Err)
	}
	return fmt.Sprintf("the tmux server is gone and %s with it; close a row to dismiss it", countedSessions(o.Lost))
}

func (o *PortableOutage) Unwrap() error { return o.Err }

func countedSessions(n int) string {
	if n == 1 {
		return "1 session"
	}
	return fmt.Sprintf("%d sessions", n)
}

// PortableLost reports a listed session whose server is gone.
func PortableLost(rs session.RunningSession) bool {
	if !IsPortable(rs) {
		return false
	}
	portableIDs.Lock()
	defer portableIDs.Unlock()
	return portableIDs.lost[rs.WindowID]
}

// dismissPortable drops a lost session from the list: there is nothing left
// to close, so closing it is taking the row away.
func dismissPortable(id int) {
	portableIDs.Lock()
	defer portableIDs.Unlock()
	delete(portableIDs.listed, id)
	delete(portableIDs.lost, id)
	portableIDs.order = slices.DeleteFunc(portableIDs.order, func(listed int) bool { return listed == id })
}

// lastPortableListing is the previous discovery, in its order.
func lastPortableListing() []session.RunningSession {
	portableIDs.Lock()
	defer portableIDs.Unlock()
	sessions := make([]session.RunningSession, 0, len(portableIDs.order))
	for _, id := range portableIDs.order {
		if rs, ok := portableIDs.listed[id]; ok {
			sessions = append(sessions, rs)
		}
	}
	return sessions
}

func recordPortableListing(sessions []session.RunningSession, lost bool) {
	listed := make(map[int]session.RunningSession, len(sessions))
	order := make([]int, 0, len(sessions))
	marks := map[int]bool{}
	for _, rs := range sessions {
		listed[rs.WindowID] = rs
		order = append(order, rs.WindowID)
		if lost {
			marks[rs.WindowID] = true
		}
	}
	portableIDs.Lock()
	portableIDs.listed, portableIDs.order, portableIDs.lost = listed, order, marks
	portableIDs.Unlock()
}

// lostPortableSessions answers an empty listing that follows a listing with
// sessions in it. A server exits with its last session, so an empty listing
// is the ordinary end of closing everything; it is an outage only for the
// sessions the registry does not say were ended or seen to exit. Those ran on
// a server that is gone, and they are returned to stay on the list, marked.
func lostPortableSessions() []session.RunningSession {
	previous := lastPortableListing()
	if len(previous) == 0 {
		return nil
	}
	store := Portable.Registry
	if store == nil {
		var err error
		if store, err = runtimesession.NewStore(runtimesession.DefaultRegistryPath()); err != nil {
			return nil
		}
	}
	registry, err := store.Load()
	if err != nil {
		return nil
	}
	var lost []session.RunningSession
	for _, rs := range previous {
		if rs.RuntimeSessionID == "" {
			continue
		}
		record, err := registry.Get(rs.RuntimeSessionID)
		if err != nil {
			continue
		}
		// Still live means nothing has reconciled the registry yet; the
		// server it names is gone all the same.
		if record.State != runtimesession.StateLive && record.Outcome() != runtimesession.OutcomeLost {
			continue
		}
		rs.State, rs.Looping, rs.AgentTurn, rs.ASLPhases, rs.Unseen, rs.Reason = "error", false, nil, nil, false, ""
		rs.Review.Accounted = false
		lost = append(lost, rs)
	}
	return lost
}

// PortableSession returns the portable session the last discovery listed
// under id.
func PortableSession(id int) (session.RunningSession, bool) {
	if id < PortableIDBase {
		return session.RunningSession{}, false
	}
	portableIDs.Lock()
	defer portableIDs.Unlock()
	rs, ok := portableIDs.listed[id]
	return rs, ok
}

// portableID returns the process-local ID of a portable session, stable for
// the life of the process. A registered session is keyed by its runtime
// session, which survives nothing but is never reused; an unregistered one by
// its backend and pane.
func portableID(rs session.RunningSession) int {
	key := string(rs.RuntimeSessionID)
	if key == "" {
		key = rs.PaneTarget().String()
	}
	portableIDs.Lock()
	defer portableIDs.Unlock()
	if id, ok := portableIDs.byKey[key]; ok {
		return id
	}
	id := PortableIDBase + len(portableIDs.byKey)
	portableIDs.byKey[key] = id
	return id
}

// PortableSelection is the ID a surface is started with to open on the
// portable session of runtime session id: the process-local ID that session
// is listed under once it is discovered.
func PortableSelection(id runtimesession.ID) int {
	if id == "" {
		return 0
	}
	return portableID(session.RunningSession{RuntimeSessionID: id})
}

// IsPortable reports a session hosted on tmux.
func IsPortable(rs session.RunningSession) bool {
	return rs.BackendKind() == runtimesession.BackendTmux
}

// TerminalDependencies is the dependency set every terminal action starts from.
func TerminalDependencies(cfg *config.Config) actions.Dependencies {
	deps := actions.Dependencies{
		Config:   cfg,
		Backend:  Portable.Launch,
		Tmux:     Portable.Tmux,
		Runtimes: Portable.Registry,
	}
	if desktop := Portable.Desktop; desktop != nil {
		// Hosted by the workspace, a new agent opens in its native view, which
		// the workspace shows as soon as the daemon lists the session.
		deps.Launched = func(launched session.LaunchResult) {
			_ = desktop(protocol.WorkspaceViewRequest{
				Kind:             protocol.WorkspaceViewSession,
				RuntimeSessionID: string(launched.RuntimeSessionID),
				Await:            true,
			})
		}
	}
	if desktop := Portable.Desktop; desktop != nil {
		// The workspace's own utility view is the place for a shell or editor.
		deps.Utility = func(view actions.UtilityView) error {
			request := protocol.WorkspaceViewRequest{Kind: protocol.WorkspaceViewShell, Directory: view.Path, Title: filepath.Base(view.Path)}
			if view.Editor {
				request = protocol.WorkspaceViewRequest{Kind: protocol.WorkspaceViewEditor, Path: view.Path, Title: filepath.Base(view.Path)}
			}
			return desktop(request)
		}
	}
	if Portable.Tmux != nil {
		// A live-session probe counts only sessions whose backend answers.
		deps.LiveSessions = func(cfg *config.Config) ([]session.RunningSession, error) {
			// This answers "is it running", so rows an outage kept on the
			// list are not an answer: a backend that cannot be read is an
			// error, and a lost session is not running.
			portable, outage := portableSessions(cfg)
			if outage != nil {
				if outage.Err != nil {
					return nil, outage
				}
				portable = nil
			}
			return portable, nil
		}
	}
	return deps
}

// LaunchDestination names the backend the effect layer will actually use.
func LaunchDestination() string {
	if Portable.Desktop != nil {
		return "workspace (tmux)"
	}
	return "tmux"
}

// LaunchExplanation keeps destination and its source together at the point of use.
func LaunchExplanation() string {
	source := Portable.LaunchSource
	if source == "" {
		source = "default"
	}
	return LaunchDestination() + ": " + source
}

// portableSessions lists the sessions on the portable backends, each carrying
// its process-local ID as both tab and window ID.
//
// A backend that cannot be read, or whose server went away under sessions
// nobody ended, does not empty the list: the last sessions listed come back
// with a PortableOutage saying which of the two happened.
func portableSessions(cfg *config.Config) ([]session.RunningSession, *PortableOutage) {
	if Portable.Tmux == nil {
		return nil, nil
	}
	panes, err := Portable.Tmux.Discover()
	if err != nil {
		kept := lastPortableListing()
		return kept, &PortableOutage{Err: err, Kept: len(kept)}
	}
	if len(panes) == 0 {
		if lost := lostPortableSessions(); len(lost) > 0 {
			recordPortableListing(lost, true)
			return lost, &PortableOutage{Lost: len(lost)}
		}
	}
	sessions := session.RunningSessionsFromPanes(runtimesession.BackendTmux, panes, cfg)
	for i := range sessions {
		id := portableID(sessions[i])
		sessions[i].WindowID, sessions[i].TabID = id, id
	}
	recordPortableListing(sessions, false)
	return sessions, nil
}

// overlayPortableState copies the daemon's state for each portable session
// onto the ID this process gave it, and applies it to the rows. The daemon
// keys that state by a slot only it can name; RuntimeSlots is what ties a slot
// to a runtime session, and a runtime session is globally unique, so this
// A session the daemon has not heard from yet simply has no state.
func overlayPortableState(sessions []session.RunningSession, resp *protocol.Response, into *daemonState) {
	if resp == nil || len(sessions) == 0 {
		return
	}
	slots := make(map[string]int, len(resp.RuntimeSlots))
	for slot, bound := range resp.RuntimeSlots {
		slots[bound.RuntimeSessionID] = slot
	}
	states := make(map[int]protocol.WindowStateSnapshot, len(sessions))
	conversations := make(map[conversation.Identity]int)
	defer func() {
		portableConversations.Lock()
		portableConversations.byIdentity = conversations
		portableConversations.Unlock()
	}()
	for _, rs := range sessions {
		slot, ok := slots[string(rs.RuntimeSessionID)]
		if !ok || rs.RuntimeSessionID == "" {
			continue
		}
		if state, ok := resp.States[slot]; ok {
			states[rs.WindowID] = state
			if state.Conversation != nil {
				conversations[*state.Conversation] = rs.WindowID
			}
			if into.States == nil {
				into.States = map[int]protocol.WindowStateSnapshot{}
			}
			into.States[rs.WindowID] = state
		}
		if secs, ok := resp.Activity[slot]; ok {
			if into.Activity == nil {
				into.Activity = map[int]time.Time{}
			}
			into.Activity[rs.WindowID] = time.Unix(secs, 0)
		}
		if watchdog, ok := resp.Watchdog[slot]; ok {
			if into.Watchdog == nil {
				into.Watchdog = map[int]protocol.WatchdogState{}
			}
			into.Watchdog[rs.WindowID] = watchdog
		}
	}
	ApplyDaemonStates(sessions, states)
	// The ASL run comes from the daemon state entry.
	for i := range sessions {
		if runs := states[sessions[i].WindowID].ASLRunIDs; len(runs) > 0 {
			sessions[i].ASLRunID = runs[0]
		}
	}
}
