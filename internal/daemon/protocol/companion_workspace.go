package protocol

// TypeWorkspaceView asks the desktop workspace to show something: the native
// view of a session, its Dashboard or Overview, or a utility terminal. It is
// how a surface the workspace embeds (the dashboard, the overview) hands a
// launch or a focus to the workspace instead of taking over its own terminal.
// The daemon validates the request and forwards it as a FrameWorkspaceView to
// every subscriber that asked for CompanionFeatureWorkspaceViews; it shows
// nothing itself. Like the other companion requests it stays off the hook
// ingress queue.
const TypeWorkspaceView MessageType = "workspace_view"

// CompanionFeatureWorkspaceViews is the subscribe feature a client that hosts
// workspace views names. Only such a subscriber is sent workspace_view frames,
// and a workspace_view request is refused while none is connected.
const CompanionFeatureWorkspaceViews = "workspace_views"

// FrameWorkspaceView carries one WorkspaceViewRequest to a workspace.
const FrameWorkspaceView StreamFrameType = "workspace_view"

// Workspace view kinds. A session view shows a managed agent and is the only
// kind tied to a runtime session's identity. The others are utility views:
// terminals the workspace runs beside the agents, which are never sessions,
// never counted as waiting, and never carry a runtime session of their own.
// A pager names the session whose scrollback it reads, nothing more.
const (
	WorkspaceViewSession   = "session"
	WorkspaceViewDashboard = "dashboard"
	WorkspaceViewOverview  = "overview"
	WorkspaceViewShell     = "shell"
	WorkspaceViewEditor    = "editor"
	WorkspaceViewPager     = "pager"
)

// WorkspaceViewKinds lists every kind a workspace_view request may name.
var WorkspaceViewKinds = []string{
	WorkspaceViewSession,
	WorkspaceViewDashboard,
	WorkspaceViewOverview,
	WorkspaceViewShell,
	WorkspaceViewEditor,
	WorkspaceViewPager,
}

// Workspace view refusal codes, in Response.Error.
const (
	// WorkspaceViewErrorUnavailable: no workspace is connected to show it.
	WorkspaceViewErrorUnavailable = "workspace_unavailable"
	// WorkspaceViewErrorInvalid: the request names no known kind or lacks
	// what its kind needs.
	WorkspaceViewErrorInvalid = "invalid_view"
	// WorkspaceViewErrorSessionUnknown: the runtime session is not a live
	// session a workspace can embed.
	WorkspaceViewErrorSessionUnknown = "runtime_session_unknown"
	// WorkspaceViewErrorSessionNotListed: the session is live but the daemon
	// has not heard from it, so no workspace lists it yet.
	WorkspaceViewErrorSessionNotListed = "session_not_listed"
)

// WorkspaceViewRequest names one view. It never carries a command line: the
// workspace decides what each kind runs, so a request can open a shell or an
// editor where the operator already could and nothing else.
type WorkspaceViewRequest struct {
	Kind string `json:"kind"`
	// RuntimeSessionID is the session a session view shows or a pager reads.
	RuntimeSessionID string `json:"runtime_session_id,omitempty"`
	// Await marks a session that was just launched: a workspace that does not
	// list it yet shows it once it does, instead of the request being refused.
	Await bool `json:"await,omitempty"`
	// Directory is where a shell starts. Absolute.
	Directory string `json:"directory,omitempty"`
	// Path is what an editor opens. Absolute.
	Path string `json:"path,omitempty"`
	// Title labels a utility view in the workspace.
	Title string `json:"title,omitempty"`
	// Raise marks a session view the operator asked for from outside the
	// workspace, by a click on a notification or a menu: the workspace shows
	// it even when its window is closed. Only the daemon sets it, for a
	// focus_session request; it is cleared from a workspace_view request, so
	// a surface can never bring the app forward.
	Raise bool `json:"raise,omitempty"`
}

// WorkspaceViewResult answers TypeWorkspaceView: how many workspaces were
// handed the request.
type WorkspaceViewResult struct {
	Delivered int `json:"delivered"`
}

// TypeFocusSession asks the daemon to bring one runtime session in front of
// the operator, wherever it can be shown. It is the click of a notification
// or a menu row for a runtime session.
//
// A connected workspace is asked to show the session (a FrameWorkspaceView
// with Raise set). With none, the terminal the operator used last on the
// session's private tmux server is switched to it. That selects the session
// in the terminal; the daemon has no way to bring a terminal emulator's
// window forward, so raising it is left to the operator.
const TypeFocusSession MessageType = "focus_session"

// FocusSessionRequest names the runtime session to show.
type FocusSessionRequest struct {
	RuntimeSessionID string `json:"runtime_session_id"`
}

// Focus-session refusal codes, in Response.Error. A session that stopped
// answers FocusErrorStaleTarget.
const (
	// FocusSessionErrorInvalid: the request names no runtime session.
	FocusSessionErrorInvalid = "invalid_session"
	// FocusSessionErrorUnknown: the runtime session is not a live session on
	// a backend the daemon can show.
	FocusSessionErrorUnknown = "runtime_session_unknown"
	// FocusSessionErrorNoViewer: no workspace is connected and no terminal is
	// attached to the session's server, so there is nowhere to show it.
	FocusSessionErrorNoViewer = "no_viewer"
	// FocusSessionErrorFailed: the terminal could not be switched.
	FocusSessionErrorFailed = "focus_failed"
)

// FocusSessionResult reports who was asked to show the session: Workspaces
// counts the workspaces handed the view, and Client names the terminal that
// was switched when there was none.
type FocusSessionResult struct {
	RuntimeSessionID string `json:"runtime_session_id"`
	Workspaces       int    `json:"workspaces,omitempty"`
	Client           string `json:"client,omitempty"`
}

// CompanionCollisionsMax bounds the collisions one companion session carries.
const CompanionCollisionsMax = 20
