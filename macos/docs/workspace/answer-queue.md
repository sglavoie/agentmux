# Workspace waiting header and answer queue

Part of the [workspace implementation](../workspace.md).

## Waiting header and answer queue

Session states use sentence case across the sidebar, inspector, peek, and header:
**Working**, **Idle**, **Running a subagent**, **Compacting**, **Warning**, and
**Error**, alongside **Turn complete**, **Needs permission**, and **Waiting for
your answer**. A live agent is a session; its saved history is a conversation.
Catch-up messages use **Briefing**. Flight Log keeps its themed vocabulary within
its own window, except for a newly earned milestone in the **All caught up**
receipt described below; its Briefing link opens a plain session/event filter.

Connection messages explain when sessions will reappear. They name the daemon
when a **Start Daemon** or **Restart Daemon** action is needed. Recovery messages
say whether a session is still running and name the next action. Setup controls
and Briefing actions use sentence case, while destination names retain their
names, including **Conversation History**, **Dashboard**, and **Flight Log**.

The session header stays 24 pt high across state changes. A waiting session shows
its state symbol and status in the attention color, a prominent **Answer…**
button, and **N more waiting** when other sessions need attention. Answer… opens
the same panel as the inspector, including from the inactive split pane.

The prompt panel shows the parsed question and full-width numbered option
buttons when a blocked look contains at least two options, all using digits
1–9. The highlighted option is prominent. The raw screen stays visible with a
140 pt minimum; **esc** remains available beside a collapsed **More keys**
disclosure containing the full key row. An empty question keeps the existing
caption. Without usable options, the original caption, 200 pt screen minimum,
and full key row remain. Typed digits, y/n, arrows, and Return use the same
guarded press flow in either layout, including ASL confirmation. Parsed
questions, summaries, and option labels stay in memory as `SecretText`, revealed
only for visible text and accessibility labels.

With `amxContinueToNextWaiting` on (the default, in Settings › Workspace), a
successful prompt submission or final ASL answer opens the next answerable, unsent
waiting row in sidebar order, wrapping after the last row. The pane follows the
panel without making its terminal first responder, including with the sidebar
collapsed or the next session already in the other split pane. Each prompt
requires its own completed look reporting a prompt before accepting keys. Old
submission callbacks retain their question identity and cannot move a newer
panel. An ASL run with multiple open questions stays in its panel through the
remaining questions. Its Waiting row is marked **Answer sent** and the queue
advances only after its last question is answered, even while the snapshot still
lists the earlier unanswered count. When the queue is empty the panel closes
and shows **All caught up**. That receipt triggers one background Flight Log
report read. `WorkspaceMilestoneWatch` remembers unlocked IDs and the tracking
period in UserDefaults, establishing a silent baseline on first use or reset.
Only ordinary milestones with explicit historical `celebration_eligible: true`
can add a half-size badge, title, and **Open Flight Log** link to the receipt;
mission patches and unknown or disabled-period unlocks never appear there.
Current tracking and celebration settings also gate the receipt. The milestone
restarts receipt expiry at ten seconds, fades in unless Reduce Motion is on,
and leaves terminal focus unchanged.
Waiting-question identity follows presentation time, icon and prompt kind, plus
the supervisor question ID and unanswered count. Routine activity refreshes of
the same Codex prompt do not invalidate an answer; a changed question still
prevents marking or advancing. Older snapshots without presentation time retain
the last-event fallback.

With the preference off, panels retain their single-session behavior. Direct
terminal input never advances; new waiting snapshots never start the queue.
⌘⇧A remains the explicit focus command. Queue, inspector, and the shortcut share
the configured sidebar sorting.
