# Workspace briefing, history, changes, and ASL runs

Part of the [workspace implementation](../workspace.md).

- **Briefing.** View › Briefing… and ⌘⇧U open `WorkspaceBriefingWindow` with
  **All projects** selected. `WorkspaceCatchUpModel` coordinates the existing
  `WorkspaceBriefingModel`, `WorkspaceActivityModel`, and `WorkspaceReturnSummary`.
  The sections are **Waiting now**, **Since you last looked**, then **Recent
  conversations** for a single project. Waiting uses the existing answer panels,
  queue, and pending-answer identities. Activity groups exact journal events by
  runtime session (conversation identity when runtime identity is absent), with
  cached outcomes, supporting output, retained-data errors, focus/conversation
  actions, and completed-session checkout review. Each session starts collapsed
  with event counts, latest event, relative age, unread count, and saved outcome.
  **Show events** reveals individual rows; **Diagnostics** in the detail pane
  holds original reducer reasons and event/run/trace identifiers. Explicit event
  links expand only their target group; ordinary refresh and read/undo preserve
  expansion choices. Reading and scope changes do
  not acknowledge events. Mark read writes only loaded visible IDs; Undo preserves
  other reader acknowledgements. Since journal records have no project field,
  project membership uses live runtime IDs plus all pages of the CLI's canonical
  project-filtered conversation list. Unknown membership stays in All projects;
  failed/partial membership reads are visible. Each project retains its recent
  conversation threads, saved recaps, Resume, Fork, and Continue with another
  agent actions. Opening/refreshing reads cached recaps only. Flight Log opens
  Briefing with the exact retained session/kind filter, unread-only off, and a
  90-day look-back; presentation must not reset it. The former Activity window
  and return-summary popover are removed. `WorkspaceActivityView` remains the
  event reader inside Briefing; `WorkspaceReturnSummary` supplies cached outcomes.
  The preference-controlled welcome-back inspector card refreshes after 120 s
  away, preserves keyboard focus, and links only to **Open Briefing**.
  View and the empty command palette start with Dashboard, Briefing, Conversation
  History, Checkout Changes; then Overview, ASL Runs, Flight Log; then pane and
  sidebar controls. Command search retains activity/since last looked/return
  summary aliases for Briefing.

## Decision inbox, conversation history, and changes

The inspector’s **Waiting** tab has category filters (permissions, questions,
errors, completed turns, other), optional oldest-first order, and **Next waiting**.
Filtering never changes the main sidebar order or the global attention cycle.
**Context** fetches the actual supervisor question or current screen output,
without attaching or sending keys. Context is memory-only and discarded when its
question changes, the feed disconnects, or the inspector closes. **Answer…** still
uses the existing independently authorized answer panels.

**View › Conversation History…** opens a native search and transcript view. Search
uses the same transcript backend as the CLI, with **All history**, **This project**,
and **This conversation** scopes captured from the workspace session when opened.
The automated-session toggle includes ASL and subagent conversations. Results show
matching excerpts; the preview initially loads 50 messages and **Load earlier
messages** adds 100. **Focus live session**, **Resume**, and **Fork** use exact
harness-qualified identities. Resumes and forks from this view open in the workspace.
An error remains visible, and an unknown launch outcome is never retried automatically.

**View › Checkout Changes…**, or **Changes…** in the Session inspector,
opens a checkout-wide review. An embedded session supplies its current directory;
otherwise a folder picker selects the checkout. The comparison base defaults to
HEAD and accepts another commit or reference. Files show additions/deletions,
binary status, and untracked status; selecting one loads its unified diff, bounded
to 2 MiB with an explicit truncation notice. **Open in editor** uses the configured
editor in a workspace utility view. Git external diff drivers and textconv do not
run. Changes belong to the checkout, which can be shared by multiple agents.
Large patches retain their source selection and reading position across wrapping,
resizing, and repeated file returns. The diff reuses unchanged text styling while
preparing new geometry off the main thread. Automatic spelling, grammar, completion
and Writing Tools are disabled in this read-only source view.

Managed checkouts additionally show their source branch, ahead/behind counts,
landing verdict, and warnings. **Compare with source** uses the recorded merge base.
**Land…** requires explicit confirmation and uses the existing CLI fast-forward
rules, which recheck clean/inactive status. It retains the worktree and branch.
The review requires the companion `amx session changes` command from this build.

## Native ASL Runs and plan launch

**View › ASL Runs…** uses the complete `asl_snapshot` projection rather than the
companion feed's waiting subset. Questionless pauses remain visible. The selected
run shows its phase, current session, timestamps, blockers, and ASL-provided action
availability. `WorkspaceRunsModel` fetches a fresh row before a control request and
binds confirmation to the original run identity. Unknown outcomes retain the exact
operation ID and parameters for **Retry Receipt**; polling never retries mutations.
Open questions continue to use `ASLQuestionFlow`.

`amx plans status PLAN --json` reads ASL's public status report for plan progress.
It projects recorded verification from the event path ASL reports, filtering to the
exact run and excluding arbitrary output and question prose. Reads are bounded to
the last 4 MiB and 200 verification records, with truncation and missing evidence
reported explicitly. The app rejects details belonging to a different run or plan.

**Run a Plan…** previews `amx plans run --check` with explicit optional project,
profile, worker, review, and commit choices. Only a successful matching readiness
check enables launch; the existing CLI rechecks before creating a tmux supervising
session. A pending, submitted, or uncertain launch cannot be repeated by the form.
The app must be rebuilt with its companion CLI for the progress endpoint.

