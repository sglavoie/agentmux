# Collision radar

Two agents working in one checkout can quietly overwrite each other: each reads
a file, one writes it, and the other later writes its own version over the top.
The collision radar flags that overlap. When the agents of two or more live
sessions change the same file, every session involved shows it.

## What you see

- **Terminal dashboard:** the Session inspector shows a warning-colored
  **Collision** line for each shared file, newest first, for example
  `⚠ internal/api/handler.go · also api 🐙`. The path is shortened to the
  session's directory when it is inside it. After three files, the inspector
  summarizes the rest as `+N more`.
- **macOS workspace:** the sidebar detail of each session involved ends with
  `⚠ 1 shared file` (or `⚠ N shared files`), and the row's tooltip lists each
  file and the other sessions. The Session inspector shows a **Collisions**
  section with one entry per file. The entry is labeled with the other sessions,
  and clicking its full path copies it.
- **Notification:** the change that completes a collision raises one **Edit
  collision** notification for the session that made it. Further edits of the
  same file by the same sessions do not raise another.
- **CLI:** `amx session collisions` lists each shared file, newest first, with
  the sessions involved and how long ago each changed it. `--json` returns
  `{collisions: [{path, at, sessions: [{runtime_session_id, title, at}]}]}`,
  with times in unix seconds.

```sh
amx session collisions
amx session collisions --json
```

To keep two agents apart, give one of them its own checkout:
`amx session fork-worktree`, or a managed worktree from the launcher. Sessions
in separate worktrees change separate files and never collide.

## What counts

The daemon reads the files an agent changed from its **completed** file-writing
tool calls:

| Harness | Tools | Where the path comes from |
| --- | --- | --- |
| Claude Code | Edit, Write, MultiEdit, NotebookEdit | `tool_input.file_path` or `notebook_path` |
| Codex | apply_patch | the patch's `Update File`, `Add File`, `Delete File`, and `Move to` headers |
| Copilot CLI | edit, create, str_replace_editor | `toolArgs.path`, as an object or a JSON string |

Only successful completions count (`PostToolUse` / `postToolUse`). A pre-tool
hook has not changed anything yet, and a denied or failed call changed nothing.
Shell commands are not counted, because a command line does not say which
files it writes. Reads never count.

A relative path is resolved against the hook's working directory, or against
the session's launch directory when the hook sends none. A relative path with
neither is dropped rather than guessed. Symbolic links in the file's directory
are resolved, so one checkout reached two ways is still one file.

A file stays on the radar for the **collision window** after its last change:
two hours unless configured. A session's record is removed when the session
ends, and the radar is not kept across a daemon restart.

## Configuration

```toml
[defaults]
# How long, in seconds, a changed file stays on the radar. Default: 7200.
collision_window = 7200

[defaults.notifications]
# The one-shot "Edit collision" notification. Default: true.
collision = true
```

Turning off the notification does not hide collisions from the dashboard, the
workspace, or the CLI. Changing `collision_window` takes effect when the daemon
restarts; `amx config daemon-status` and `amx doctor` report it as a changed
setting until then.

## Privacy

Only file paths are kept. The daemon reads a writing tool's input to find the
paths it names and discards the rest. File contents, patch bodies, old and new
strings, and shell commands are never stored or published. When a hook payload
is too large to forward whole, the hook client extracts the paths first and
forwards only those, at most 32 per tool call.
