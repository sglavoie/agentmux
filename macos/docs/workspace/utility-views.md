# Workspace dashboard and utility views

Part of the [workspace implementation](../workspace.md).

## Dashboard and utility views

The sidebar's first section, **Workspace**, lists utility views
(`Model/WorkspaceViews.swift`): Dashboard, Overview when enabled in Preferences,
and a shell, editor, or pager while one is open. A utility view is a
`Ghostty.SurfaceView` running `amx workspace-view <kind> [target]`
(`cmd/dashboard/workspace_view.go`); the app passes a kind and a target and
never a command line, and amx decides the program and removes every session
  variables from its environment before running it.

- **Not sessions.** A `WorkspaceUtilityView` has no `AttentionCycler.Key` and
  nothing about it comes from a snapshot, so it cannot be counted as waiting,
  appear in the status menu, or be reached by the attention shortcut. The
  window keeps `viewSelection` beside `WorkspaceState.selection`; only one of
  the two is ever set.
- **Routing.** The app subscribes with the `workspace_views` feature. The
  embedded dashboard and overview send the daemon a `workspace_view` request
  when they launch or focus a session or want a utility view; the daemon
  validates it and forwards it as a `workspace_view` frame
  (`StreamFrame.workspaceView`), and `WorkspaceWindowController.open(_:)` acts
  on it: a session request focuses that session's own `amx attach` terminal,
  a just-launched one (`await`) is held until a snapshot lists it or
  `awaitLimit` passes, and a utility request opens its view. A request that
  arrives while the window is closed is dropped. If no workspace is connected
  the daemon refuses and the surface shows the view in its own terminal.
- **Lifetime.** A utility terminal is made when its view is first shown. A
  shell, editor, or pager that exits unlists its view and the pane goes back
  to where it was; Dashboard and Overview remain available after exiting and
  offer **Reopen**, with sidebar visibility controlled by Preferences. Closing the window hides utility terminals without ending
  them, unlike attachments.
- **Terminals beside a session.** ⌘↩ (`openTerminalBesideSession`) opens a
  `.terminal` view: `amx workspace-view session-shell <runtime-session-id>`,
  a login shell in the directory of that session's pane, which amx reads only
  while the private server holds the pane for that session. The sidebar lists
  it under the session's row, or beside it in compact mode (`reloadSidebar`),
  rather than in **Workspace**,
  and closes it when the session ends, including when a live snapshot stops
  listing the session. A disconnected feed keeps the terminals intact. It is a
  utility view in every other respect: `WorkspaceState.rows` never holds it,
  so the digit shortcuts cannot land on it; `selectNeighbor` walks the
  sidebar's sessions and the terminals under them, so ⌘] and ⌘[ do, and
  with `raising` (⌘⇧] and ⌘⇧[) it walks the sessions alone.
- **The dashboard shortcut.** It shows the workspace's Dashboard.
  **Launch Project** runs `amx project launch --backend tmux` and shows the
  session in the workspace.

