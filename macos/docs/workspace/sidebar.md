# Workspace sidebar

Part of the [workspace implementation](../workspace.md): group scope, sidebar
layout, ordering, pinning, colors, icons, and naming.

- **Group scope.** The group pills at the top of the left sidebar offer
  **All**, then every group declared by configured projects, alphabetically,
  including groups with no live sessions. Pills wrap to fit the sidebar.
  Click a group to show only its projects' sessions and their attached
  terminals. Projects can belong to
  several groups and appear under each of their tags. Click the selected pill
  again, or **All**, to clear the filter. Counts and session shortcuts follow
  the filtered list. Each group remembers its active session or view, both
  split panes, their active side, and divider position. Switching groups
  restores that context, reusing hidden terminals. The first visit selects
  the first session in the group's sidebar order, or an empty pane.
  `UI/WorkspaceWindow+GroupContext.swift` coordinates the switch;
  `amxWorkspaceGroupContexts` stores layouts and active conversation identities
  by group, with a distinct key for All. Window reopening and app restart use
  the same restoration and ownership checks. Ended agents and shells are never
  restarted. The former global layout migrates into its selected group's context.
  Sessions launched with a different profile inherit their project's tags
  unless that project/profile pair has its own explicit config entry.
  Config edits refresh the choices automatically; removing the selected group
  returns to **All**. Revealing a session outside the scope (for example with
  ⌘J or the global attention shortcut) returns to **All** to show its row.
- **Sidebar.** `Model/WorkspaceSidebar.swift` builds it as data: one group per
  project, sorted by name, and under it one row per session labeled with its
  profile, sorted by profile. A row uses a 13-point semibold title and small,
  regular secondary detail: state phrase, branch, and age. Waiting prompt rows
  add a one-line parsed question summary; completed turns add the cleaned first
  non-empty line of the last assistant message (at most 140 characters). Stories
  are read on demand once per state/source revision and kept only in memory as
  `SecretText`; they never enter daemon state, notifications, or menus. A reason
  or source change clears the old line immediately, including prompt-kind changes
  with unchanged icons and timestamps. Unparsed prompts, failed reads, ASL
  questions, and compact rows show no story. Disconnected feeds start no reads.
  `WorkspaceStories` guards obsolete completions; its callback refreshes only
  the affected row and its height (16 extra points). Story height changes apply
  without animation when Reduce Motion is on. Working rows instead
  show the current tool name (or **Working**), elapsed busy time, and branch,
  for example `Bash · 1:35 · main`. The time measures the uninterrupted busy
  stretch, not the individual tool call. It uses `M:SS` below one hour, `hMM`
  below 100 hours, `dHH` below 100 days, then `99d+`; an unknown anchor is `—`.
  A one-second timer runs only while the window is visible and a working row
  is listed, updating existing detail labels without reloading the table.
  Closing, hiding, minimizing, collapsing, or filtering out all working rows
  stops it; the independent 30-second age refresh remains.
  For other states, a harness icon replaces the harness word in the detail;
  clearing the icon restores it.
  Any row whose session shares a changed file with another live session
  (`CompanionSession.collisions`, the collision radar) ends its detail with
  `⚠ 1 shared file` or `⚠ N shared files`; its tooltip adds one
  `⚠ …/dir/file · also <peer>` line per file, and the Session inspector shows a
  **Collisions** section whose fields copy the full path.
  Full project, harness, profile, state, branch (including dirty status), and age
  metadata remain in the tooltip. Sidebar zoom scales this hierarchy together.
  A project's line counts its sessions that wait on you. Sessions needing attention temporarily move into **Needs attention**,
  below the **Pinned** group and above every project, even when their project
  is collapsed.
  Like Overview, this includes permission requests, errors, questions, and
  unread completed turns. When the daemon marks a completion seen or resolves
  the waiting status, the session returns to its saved position. Its terminal,
  selection, pin, and dragged order are preserved. The temporary section
  always stays expanded, names each session's project, and cannot be dragged.
  Small sidebar changes animate sessions into their new sections, retaining
  selection, keyboard focus, and scroll position. The same update refreshes
  command digits and inherited session names and profile markers, including
  on lines that stay in place. Hover, menu, and drag holds
  still keep physical targets steady until reordering is released. Large changes
  (more than 12 row operations), forced refreshes, detached tables, and Reduce
  Motion use an immediate reload.
  A session's line flashes with its displayed section's color when its state
  changes, after any move finishes. ⌘J uses the same section color to reveal a
  session; state changes use one 350 ms opacity highlight and explicit reveal
  uses one 320 ms highlight. With Reduce Motion these are brief static highlights.
  These flashes leave focus, scrolling, and collapsed groups alone; first
  sightings and updates to names or ages do not flash.
  Preferences › Appearance › Group sessions by selects **State → Project**
  (the default), **Project → State**, **Projects**, **Compact list**, or
  **Projects → Branches**. Pinned sessions lead every layout. Project-first
  keeps unpinned sessions, including those needing attention, inside their
  project, with collapsible Waiting, Done, Working, and Idle sections underneath. Changes
  apply immediately and persist across launches; each project's state sections
  collapse independently. Headings use small semibold secondary text in sentence
  case, a state-colored dot, and the count beside the title, without a tinted
  background. **Needs attention** keeps orange text. These two state layouts
  omit the state count chips; heading clicks still collapse or expand sections.
  **Projects** omits state headings and keeps sessions in their saved positions
  as states change. **Projects → Branches** adds collapsible branch headings
  only for projects with multiple branches; sessions without a reported branch
  appear under **No branch**. Both list pins above projects and keep unpinned
  waiting sessions in their project, counting them on project headings.
  **Compact list** uses one flat list with project names on every row and its
  own saved drag order across projects below the pinned sessions. New sessions
  take their default alphabetical project/profile positions while previously
  arranged sessions keep their saved relative order. The state
  chips above these lists still jump to sessions without moving them out of
  their project.
  **Sort sessions by** is independent of grouping: **Manual order** uses saved
  drag positions, while **Recently visited** sorts within each group by when
  you opened a session or one of its attached terminals. Agent output does not
  change visit order. Returning to Manual order restores the saved arrangement.
  **Waiting only** below the group pills filters the sidebar to sessions waiting
  on you, including completed turns awaiting review. It combines with group
  scope and every grouping/sort option, without closing hidden terminals or
  changing the active pane. Reveal (⌘J) clears the filter if needed to show the
  selected session. The filter is temporary and starts off in a new window.
  Preferences › Appearance › Show Overview in sidebar restores the optional
  Overview entry beside Dashboard. It is hidden by default, applies immediately,
  and is saved for the next launch. Overview remains available from the View menu
  and its shortcut.
  Preferences › Appearance › Compact sidebar places attached terminals as
  tabs beside their session, saving a row for each terminal. The setting is
  kept for the next launch; the regular layout remains the default. Each tab
  has a × that closes only its terminal.
- **Focus hint.** Each session group (a session and the terminals beside it)
  remembers which of its lines last had focus: the harness or one terminal.
  A thin accent bar sits left of that line (the session's text, a compact
  tab, or a terminal's own row in the regular layout), so switching to
  another session with a click or ⌘1–⌘9 still shows where each one was left.
  `groupFocus` keeps it for as long as the app runs; a closed terminal's
  hint goes back to the harness.
- **Dragging.** Press a session's row and drag it to move it among its
  project's sessions; the terminals beside it go with it. The order is a
  `WorkspaceOrder`, kept in the `amxWorkspaceSessionOrder` preference, and a
  session launched later follows the dragged ones. Dragging other sessions
  preserves the saved places of those temporarily needing attention. A terminal
  can move within its session or to another session, including an empty row.
  In compact mode, drag the tab to the left or right half of another tab
  to insert it on that side. In the regular layout, drop above or below a
  terminal, or onto a session to append it. The shell keeps running through
  the move. The compact tab menu also offers Move Left and Move Right.
  Terminal order lasts for as long as the app runs.
  Sessions stay within their current project, state, or branch group; Compact
  list permits ordering across projects. Filtered-out sessions keep their saved
  positions. Session dragging is available in Manual order; attached terminals
  can still be reordered in either sort. Headings never move.
- **Pinning.** **Pin to Top** in a session's right-click menu, or **Session ›
  Pin or Unpin Session** (⌘.) for the one the pane is on, moves the session out of
  its project into a **Pinned** group listed above every project in all layouts
  (Compact list keeps pins first without project headings)
  (`WorkspaceSidebar.groups(_:order:)`, `setPinned(_:_:)`); its line then
  names its project. A pinned session needing attention stays in **Pinned**,
  which already leads the list; in State → Project, while that group is collapsed,
  it appears in **Needs attention**, keeping its pin. Pinned sessions keep the order
  they were pinned in until they are dragged among themselves, and **Unpin**
  puts one back under its project. A pin is the session's own: the `★` in
  front of its title, written by `amx pin-session` and reported in the
  snapshot as `pinned`, so the dashboard lists the same pins above its Needs
  you. Only their order is the `WorkspaceOrder`'s, kept in the
  `amxWorkspacePinnedSessions` preference; the pins this app kept there before
  pins were shared are pinned once at the first live snapshot
  (`amxWorkspacePinsShared`). Everything that follows
  sidebar order (⌘1 to ⌘0, the next-attention shortcut, the inspector's
  waiting list) follows them. Any session can be pinned. The
  place of a session that ended is forgotten the next time a pin changes while
  the feed is live.
- **Session colors.** `WorkspaceRowView` draws neutral rows with a small
  profile-color marker on the right edge. Child terminals share that marker;
  selection always uses the system accent. Both sidebars use the same
  high-contrast project background behind session titles and custom names.
  The daemon's `tab_color` still supplies the profile or F6-picked color. Sidebar
  rows, inspector Waiting rows, and session peek use SF Symbols for state:
  orange for permissions and questions, blue for working states, green for completed
  turns, red for errors, and secondary text color for other states. Idle and unknown
  states have no symbol. State remains available in words for accessibility. Working
  symbols pulse on macOS 14 and later when Reduce Motion is off; tests disable
  motion. Menu-bar titles, menus, tmux titles, and the TUI retain their text glyphs.
  Duplicate display names gain a branch or short runtime suffix consistently
  across sidebar, switcher, Waiting, inspector, and dialogs. In the sidebar the
  qualifier appears only in the title (or custom name), using middle truncation
  to keep it visible; the secondary lines omit the repeat.

- **Harness icons.** An embedded session's line starts with its harness
  icon, ahead of the profile: the `[harness_emojis]` emoji its launch put in
  its title, with nothing to set up, until F5 picks another or clears it.
  The daemon reads the title on every reconciliation pass and publishes the
  configured emoji it starts with as the session's `harness_icon`, so a pick
  shows as soon as a color does.
- **Session names.** ⌘R and the sidebar's right-click menu
  (`menuNeedsUpdate`, `contextMenuItems(forRow:)`) ask for a name in a sheet
  and run `amx name-session --runtime-session <id> --json -- <name>`, which writes
  the pane's `cc_name`; an empty name removes it. The daemon reads it on
  every reconciliation pass and publishes it as the v2 snapshot's `name`, so
  the line changes with the next snapshot and not before. A named row is
  taller by one line (`WorkspaceRowCellView.nameLabel`, 13-point semibold in the
  native label color). Its project and profile line is regular weight, with
  branch and qualifier shown only in their existing detail/title positions.
  A session is called by its name, else "project — profile" (`WorkspaceRow.displayName`), in the
  window title, the inspector, and the end, name, and failure sheets.
- **Terminal names.** ⌘R and **Name Terminal…** in the sidebar’s right-click
  menu name terminals opened below sessions and standalone shells. The name
  appears in the sidebar, window and pane titles, Go to… search, and close
  prompts. Clearing it restores the original label. Naming keeps the same
  running process; saved pane layouts retain the name when restored.
- **Right-click menu.** A session's line offers **Name Session…**,
  **Color…**, **Icon…**, **Mute**/**Unmute**, and **Pin to Top**/**Unpin**,
  acting on the line under the pointer rather than the session the pane is on.
  An embedded session also offers **New Terminal Below**, **New Session Below…**,
  **Copy Runtime Session ID**, and **End
  Session…** (the same sheet as its ×), preceded by **Reattach** while its
  terminal has ended and is not remade until asked for. An
  opened view, or the Dashboard or Overview while its program runs, offers
  **Close**; shells and terminals also offer **Name Terminal…**. A line with nothing to offer, a heading among them, shows no
  menu (`WorkspaceSidebarView.hasMenu`).
