# Workspace sessions, terminals, and recovery

Part of the [workspace implementation](../workspace.md): first-project setup,
session identity, embedded terminals, closing, and recovery from a lost daemon
or ended agent.

- **First project.** **Set up first project…** opens `WorkspaceSetupPanel`, a
  native sheet backed by `WorkspaceSetupModel`. It uses the resolved `AMXCommand`
  (including the bundled CLI), without requiring a daemon, to read
  `amx config setup --detect --json`. Detected CLIs or existing homes appear as
  choices; multiple choices use a picker. Recent directories appear as a list,
  with **Choose another folder…** for a different project. The checked **Sync
  Agent Mux hooks into &lt;home&gt; (needed for live status)** checkbox makes the write
  destination explicit. **Set up** passes the chosen harness, home, directory,
  `--backend keep`, and optionally `--sync-hooks` to non-interactive setup.
  Successful save calls `workspaceSetupFinished()` to refresh the project catalog
  and backend readiness, then closes the sheet. The placeholder offers **Start
  Daemon** or **Launch project…**; each still requires the operator's click.
  Detection does not verify authentication. No detection results lists the CLIs
  searched. **Set up manually…** always remains available and opens the existing
  `.setup` utility wizard, whose completion still refreshes the workspace.
  Failures keep the sheet open with the command message. A saved configuration
  with failed hooks refreshes readiness but blocks repeat setup and shows the
  CLI's hook-sync retry instructions. Unknown save outcomes also block repeats;
  inspect Settings before further setup. Closing detection discards late results;
  manual fallback and dismissal are disabled while a save is running.
- **Which sessions.** The app subscribes with the `runtime_sessions` feature.
  The daemon sends v2 snapshots with each tmux session's runtime identity
  (`CompanionSession.runtime`). The runtime-session ID identifies a session in
  the sidebar and attention cycle.
- **Selecting and focusing.** Selecting a row (arrow keys, **Session ›
  Next/Previous Session or Terminal**) shows its tmux terminal in the app.
  Focusing a row (a click, status-menu row, next-attention shortcut, or banner)
  moves the keyboard into that embedded terminal.
- **Terminals.** Each embedded session has at most one `Ghostty.SurfaceView`,
  running `amx attach <runtime-session-id>`, made the first time the session
  is selected and kept, hidden, while another is shown. A terminal is let go
  when its `amx attach` ends (the session was attached somewhere else, or
  detached with **F12**; the pane then offers **Reattach**, its default
  button, instead of taking the session back by itself; a click on the
  session's line, Return on it, or choosing it in the Go to… list reattaches
  too), when a live snapshot no longer lists its session, or when the window
  closes. None of those ends the agent. A hidden terminal hears of a new
  size, and of a new backing scale, only once it is shown, so tmux is never
  sized for a grid nobody sees.
- **Empty workspace.** With a live feed and no sessions, the placeholder shows
  up to five **Projects** and three **Recent conversations**, followed by
  Conversation History and Open Dashboard. `workspaceQuickStarts` maps the
  existing launch-menu entries and newest conversations to the same `perform`
  actions. Appearing refreshes both catalogs; catalog callbacks re-render the
  groups. Missing directories and unavailable capabilities are excluded, and
  empty groups have no heading. Setup and daemon-down placeholders are unchanged.
- **Placeholder actions.** Return or keypad Enter activates the primary button
  in the selected pane, including **Reopen**, **Reattach**, and **Try again**.
  This works with the sidebar shown or hidden. Text fields, the Waiting reader,
  and live terminals keep their own Enter behavior, including in split panes.
- **Accessibility.** A terminal is a text area to VoiceOver
  (`SurfaceView+Accessibility.swift`, ported from upstream): its value is
  the screen's text, reread at most every half second, with the selection
  and ranges in UTF-16 units of that text (never Ghostty's grid-cell
  offsets, which `selectedRange()` keeps for the input method).
- **Keyboard with the sidebar hidden.** A hidden sidebar never takes the
  keyboard: when a terminal it would have gone to ends, the pane's terminal,
  the placeholder's button, or the window takes it instead, so the arrow keys
  never switch sessions in a list that cannot be seen.
- **Closing from the sidebar.** A session row's ×, **End Session…** (⌘⇧W)
  in the Session menu, and the row context menu end its agent through the same
  confirmation policy. They run `amx close <runtime-session-id> --yes` after
  confirmation by default. ⌘W detaches its terminal, leaving the agent running
  and listed; click the row or choose Reattach to return.
  Its conversation stays on disk; terminals opened beside it close with it.
  ⌘W's menu item says **Detach Terminal** on
  a session and **Close View** on a utility view. Closing a utility view ends
  its program, asking first when Ghostty reports it still needs confirmation.
  Settings → Workspace offers Follow config.toml and Always/Never app
  overrides. Native actions read `amx config confirmation --json` when inheriting.
  Embedded management views read an app-owned policy file at action time through
  `AMX_WORKSPACE_CONFIRMATION_FILE`; shells and attachments receive no override.
  Thus open native and embedded views follow changes without restarting. Failed
  reads confirm conservatively. Existing explicit Boolean choices migrate;
  app quit confirmation remains enabled.
  Dashboard and Overview have no sidebar ×.

- **Losing the daemon.** `WorkspaceState` replaces its rows only from a live
  snapshot. While the feed is down the last rows stay listed, dimmed, with the
  daemon line under them; the selection and every terminal stay as they are,
  since tmux holds the sessions and `amx attach` does not need the daemon.
  The first snapshot after the reconnect then decides what is still there.
  The daemon line is `WorkspaceSidebar.feedNotice` (`Connecting…`, `Daemon not running`, `Daemon too old — choose Restart Daemon`,
  `Reconnecting… (reason)`). Under it, whatever is listed, the sidebar offers
  **Start Daemon** when it is not running (`workspaceStartDaemon`, the menu's
  `amx daemon start`) and **Restart Daemon** when it is too old, or when it is
  reconnecting for a reason waiting will not cure: it stopped answering, or
  sends sessions the app cannot read (`WorkspaceSidebar.stuckReasons`; the
  menu bar offers the same) (`workspaceRestartDaemon`); a second start or restart is refused while one
  runs. With no rows to hold, the pane says the same instead of "No live
  sessions" (`feedExplanation`) and offers the same action. The inspector
  shows the daemon line above the lines it holds, and its Answer… and action
  buttons wait until the feed is live again.
  A wake from sleep keeps a healthy feed and redials one that was waiting to
  retry; the terminals are local processes and are not touched.
- **Coming back.** `WorkspaceRestoration` (`Model/WorkspaceRecovery.swift`)
  keeps two preferences: whether the window was open (`amxWorkspaceWindowOpen`)
  and where its pane was (`amxWorkspacePlace`: `session:<id>` or
  `view:dashboard|overview`). The controller
  reports every move (`workspacePlaceChanged`); quitting does not count as
  closing the window. At launch the app reopens the window if it was open and
  calls `restore(_:)`: a view is shown at once; a session is shown once a live
  snapshot lists it **and** `amx attach <id> --json` (which checks and never
  attaches) says no terminal is attached to it. A session that has one is
  restored **Detached**: coming back never takes a session from whoever
  attached meanwhile. The pane says `Restoring` until then.
- **Agents that stopped.** When a live snapshot no longer lists the session
  the pane was on, or the session being restored, the app asks amx what
  became of it (`WorkspaceSessionStatus`) and the pane says **Agent exited**
  (`runtime_session_exited`: its process ended, with the status) or **Agent
  lost** (`runtime_session_lost`: its pane or server is gone). A session whose
  conversation is known (`WorkspaceRow.conversation`, and for the session the
  pane was on at the last quit the `amxWorkspaceConversation` preference)
  offers **Resume Conversation…**, opening the native resume preview for that
  exact conversation. The preview reads its saved profile and checkout and shows
  the Workspace destination. Submission rechecks the source and focuses an already
  running conversation; changed details require review. An unknown launch outcome
  stays visible and cannot be retried automatically. Other ended sessions offer
  the Dashboard. Restoration itself never launches an agent.
