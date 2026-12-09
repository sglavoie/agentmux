# Workspace navigation

Part of the [workspace implementation](../workspace.md): the main menu, split
panes, the Go to… list, the inspector, and function keys.

- **Main menu.** The terminals offer every key equivalent to the main menu
  before encoding it for their program, so the menu is the list of shortcuts
  the workspace keeps: ⌘C/⌘V/⌘A, ⌘+/⌘-/⌘⇧-, ⌘⇧A (next needing attention),
  ⌘] and ⌘[ (next and previous session or terminal under one), ⌘D (Dashboard), ⌘O
  (Overview), ⌘1 to ⌘0 (the first ten sessions in sidebar order,
  `WorkspaceMenu.sessionKeys`), ⌘⇧] and ⌘⇧[ (next and previous session, skipping terminals), ⌘L (back to the place shown before, `toggleRecentPlace`), ⌘P (the Go to… list, `toggleSwitcher`), ⌘B (hide or show the sidebar), ⌘⇧B (hide or show the inspector on the right, `toggleInspector`), ⌘J (scroll the sidebar to what the pane is on and flash its line, expanding a collapsed project and showing a hidden sidebar; the keyboard stays put; every key that moves the pane to another session or terminal reveals where it went the same way, `AppDelegate.followingFocus`), ⌘T (one more shell in the home folder each time, Shell 2 and on, `openNewShell`), ⌘↩ (a terminal below the session shown), ⌘⇧↩ (a fresh session with a harness/profile picker and optional directory, opened automatically), ⌘R (name the session or terminal shown, `nameShownSession`), ⌘W (close what the pane is on, `closeShown`: a view or an embedded session attachment; the agent keeps running; another window that has the keyboard closes instead), ⌘⇧W (end the shown session, with confirmation enabled by default), ⌘M,
  ⌘, and ⌘Q.
- **Two panes.** View and the command palette can split with a session shell or
  native checkout review; the palette can also select another agent. Clicking a
  pane promotes its selection and moves the existing surface between the active
  and inactive containers without reattaching. Header controls show focus; View
  also offers focus-other, swap, and hide-other. Detached and failed surfaces stay
  explicit recovery states in either pane. Hiding a pane preserves its program;
  closing the workspace detaches agents and collapses the split. Review close and
  replacement are blocked during landing. `WorkspacePanesTests` covers these
  transitions and confirms terminal geometry and attachment counts.
- **Go to.** ⌘P shows `WorkspaceSwitcherView` above the pane: a field over
  the places `Model/WorkspaceSwitcher.swift` lists, which are the sidebar's
  sessions in its order and then the views, overlays left out, except that
  the place the pane was on before comes first, so ⌘P then Return goes back
  as ⌘L does. A query keeps the entries that hold every word of it, case and
  accents aside, those whose title starts with it first. Return or a click calls `activate(_:)` for a session and
  `showView(_:focus:)` for a view, what a click on the sidebar line calls, so
  ordinary navigation never launches an agent. A leading `>` switches to actions
  (also opened directly with **⌘⇧P**, **Session › Command Palette…**): launch
  a configured project, focus or resume a recent conversation, open a shell,
  review changes, search history, or use the workspace commands. Unavailable
  actions show their reason and cannot be invoked. The field has the keyboard while the list is
  up; Escape and ⌘P give it back to what had it, and a click elsewhere leaves
  it where the click put it. A terminal under the list claims a click only
  when the window's own hit test lands on it, so a click on a row is the
  list's. A snapshot that changes the places re-filters
  an open list. A query that keeps nothing says **No matches**; the selected
  row is drawn as a focused list's (`WorkspaceSwitcherRowView`), since it is
  what Return goes to; and the list shrinks to stay 16 points above the
  pane's bottom. A terminal, pager, or picker is listed with the name of the
  session it is about (`WorkspaceUtilityView.detail(session:)`), the one it
  was last listed under once that session is gone, and is found by it; the
  sidebar line and its tooltip say the same.
- **Inspector.** ⌘⇧B shows `WorkspaceInspectorView` on the pane's other
  side, built as data by `Model/WorkspaceInspector.swift`. A Waiting row
  carries a `WorkspaceWaitingAnswer` when it can be answered without going
  to its session: `.asl` when `MenuBuilder.waitingBySession` binds a waiting
  run to it, on either backend, else `.prompt` when the workspace embeds it
  and its state is `key` or `question`, else none. The row's **Answer…**
  button reports it through `workspaceAnswer(_:)`, and the app opens the
  panel the menu and the banners open (`answer(_:)`, `answerPrompt(_:)`).
  The inspector decides nothing about sending: the prompt panel runs
  `amx send --look` before it enables a key, and `amx send` refuses a session
  with a supervisor question open. The button refuses first responder, so
  the terminal keeps the keyboard.
  Revealing a session with ⌘J or Next Waiting Session (⌘⇧A) also scrolls to
  and flashes its Waiting row when the inspector is open and the row is
  listed under its current tab and filters.
- **Function keys.** F1 to F11 are the menu's too, with no modifier
  (`WorkspaceMenu.functionKeys`, listed under **Session › Function Keys**), acting on the
  session the pane is on (`shownSessionRow`). A surface declines an unbound
  function key, so AppKit offers it to the menu. F1, F5, and F6 open overlay
  views (`isOverlay`): `amx workspace-view keybindings`, `icon-picker
  <runtime-session-id>`, and `color-picker <runtime-session-id>`, which go
  back to where the pane was when their program ends and are never one of
  ⌘L's two places. F8 and F11 run `amx hook-indicator user_clear|user_active`
  and F10 `amx mute-toggle`, naming the session by `--runtime-session`.
  F3 has no target: it is
  `SurfaceView.toggleMarkers`, the eighth history request, disabled where
  there is no server to ask. The Go and app key lists are checked together by
  `TestWorkspaceFunctionKeysMatchTheApp`.

