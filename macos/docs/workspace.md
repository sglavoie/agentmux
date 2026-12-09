# Workspace implementation

The workspace title bar and pane headers match the terminal's configured
background by default. Both sidebars share that color, and title text and
controls use a light or dark appearance chosen from its luminance. Settings ›
Appearance › Terminal appearance › **Match the window to the terminal theme**
turns this off and restores stock window chrome. Theme preferences, Ghostty
config reloads, and system light/dark changes update the windows immediately;
program OSC 11 background changes do not. Conditional themes follow system
appearance even when the workspace's own appearance differs. Every other
Agent Mux window and workspace popover follows the same light or dark appearance,
including History, Briefing, Checkout Changes, ASL Runs, Flight Log, and answer,
launch, resume, setup, and handoff panels. These keep their standard background
colors. This also applies to windows opened from the menu bar before the workspace
has been shown. Settings keeps the system appearance. Turning matching off makes every
window follow the system. If Ghostty cannot supply a background, the workspace
uses stock chrome and the other windows follow the system.

[Back to the macOS development guide](../README.md)

## Workspace

**Open Workspace** in the status menu shows the workspace window
(`UI/WorkspaceWindow.swift`): a native sidebar of the live sessions beside the
terminal of the selected one. Opening the app again while it runs (Finder,
Spotlight, `open`) shows it too, and Preferences › Open the workspace at
launch (`amxOpenWorkspaceAtLaunch`) opens it at launch. While the window is open the app is a regular app, with a
Dock icon and a main menu (`UI/WorkspaceMenu.swift`); closing it returns the
app to the menu bar accessory. The status item, the global shortcuts, and the
ASL answer panel work the same either way.


The details are split by topic:

- [Sidebar](workspace/sidebar.md): group scope, layouts, ordering, pinning, colors, icons, and naming.
- [Sessions, terminals, and recovery](workspace/sessions-and-terminals.md): first-project setup, embedded terminals, closing, and recovery from a lost daemon or ended agent.
- [Navigation](workspace/navigation.md): main menu, split panes, Go to…, inspector, and function keys.
- [Briefing, history, changes, and ASL runs](workspace/briefing-and-runs.md)
- [Dashboard and utility views](workspace/utility-views.md)
- [Waiting header and answer queue](workspace/answer-queue.md)
