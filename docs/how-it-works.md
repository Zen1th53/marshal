# How a Run Works

Marshal coordinates multiple AI coding agents to complete software engineering goals reliably. Instead of relying on one model to plan, code, review, and test everything, Marshal divides responsibility into a five-stage lifecycle:

```text
[Goal] ──> [1. Plan] ──> [2. Workers] ──> [3. Cross-Review] ──> [4. Final Check] ──> [5. Delivery to Your Branch]
```

Each project runs in one of two work modes, chosen once before the first goal.
**Auto** drives these stages for you and keeps every check. In **Manual**
nothing starts on its own and, in the default edition, nothing is forced: each
stage waits for your command or your order in the Marshal chat, and the chat
does plain orders itself (see [Manual planning](#manual-planning); a
step-by-step start is in [Working in Manual](getting-started.md#working-in-manual)).

> [!WARNING]
> **Host Execution Notice**: In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement. A worker has its own copy of the code (a Git worktree), but it runs as you and can read and change other files on this computer. In Auto, the Marshal plans and approves the work itself; accepting the architecture is your one gate, so review it before you accept, and stop the workers at any time with `Ctrl+X` on the Board (press it twice).

---

## Host mode

By default, plain `marshal` runs everything inside the Board's own process, and the Board always runs in a tmux session. Closing the terminal window does not stop the run: it is a detach. The Marshal, its chat and the workers keep running, and `marshal` returns to them. Only stopping everything (`q`, `s`, then `Enter`, or `/quit`) ends the work in progress; what was done so far is kept.

`marshal serve` starts a host that runs the project by itself, with no Board open. `marshal tui --serve-host` attaches a Board to that host; closing that Board leaves the host, the runs and the Web Board running, and Board decisions continue.

Board buttons and one-use Board links under `marshal serve` need a local secret. Marshal creates it by itself, in a private file in your home folder; you do nothing. In the governed edition they also stay off until Marshal has tested at start that workers cannot reach its control sockets. If that test fails, you can still watch the run, but buttons and links are refused, with the reason.

---

## 1. Plan (Drafting Phase)

A run begins when you provide a goal—either by pressing `s` on the Board or typing into the docked chat pane. The Marshal fills a requirements card; confirm all on the Web Board, or press `y` on the Board and then `Enter` a moment later (`y` asks first). Press `e` and a line's letter to edit an answer.

1. **Clarification**: The model acting as the **Marshal** analyzes your repository structure, asks clarifying questions if requirements are ambiguous, and aligns on technical constraints.
2. **Architecture Contract**: The Marshal drafts an architectural proposal and project contract. The **Accept architecture** card waits on the Board (`YOUR TURN`); no browser tab opens by itself. Press `a` to open the architecture in your browser and accept it there, or press `o`, then `Enter`, and `Enter` again a moment later, to accept it on the Board (the same Accept). The card always shows the review's link as text. The Marshal is never asked to decide the architecture: your Accept applies it. This is the owner gate.
3. **Task Decomposition**: The Marshal breaks the architecture down into small, discrete tasks. Each task specifies:
   - Target files or directories.
   - Assigned worker provider.
   - Objective acceptance criteria.
   - Executable verification checks (e.g., unit test commands, linter runs).
4. **Plan Approval**: In Auto, the Marshal checks and approves its own plan; there is no plan approval popup. You can read the plan on view `7` after a run starts and stop workers at any time with `Ctrl+X` on the Board (it asks; a second `Ctrl+X` stops them).

Marshal reserves the task IDs `integration` and `r<number>-integration` (for
example `r2-integration`) for its integration worktrees, regardless of
capitalization. Names such as `payment-integration` are allowed. If plan validation
or binding reports a reserved ID, rename the task and update any dependencies
that refer to it.

### Manual planning

Choose Manual on Home (on a new project, `Shift+M` on the terminal Board; **Manual** on the Web Board) or set `/marshal settings work-mode manual` before beginning a goal. Marshal stops after each action and waits for your next command.

| Owner action | Terminal Board | Web Board |
| --- | --- | --- |
| Save the goal and wait | `/goal create <outcome>` or `/goal <outcome>` | **Save goal** |
| Save requirements and design | `/marshal plan [<goal>]` | **Draft requirements and design** |
| Open an architecture review | `/marshal architecture [<goal>]` | **Open architecture review** |
| Create the task graph | `/marshal tasks` | **Generate tasks** |
| Import a published task graph | `/marshal tasks import` | **Import published tasks** |
| Record plan approval or bind an existing approved plan | `/marshal approve` or `/marshal use-plan` | **Approve plan** or **Bind approved plan** |
| Build and collect a hand-in | `/marshal build <task>` | **Build** |
| Review a hand-in | `/marshal review <task>` | **Review** |
| Integrate an accepted task | `/marshal merge <task>` | **Integrate** |
| Check the integrated result | `/marshal check` | **Final check** |
| Deliver the integrated result | `/marshal close` | **Deliver run** |

For each Manual build, review or integrate attempt, the Web Board's task
details and the terminal Run page's **Activity** show its phase, start time,
deadline and outcome. To cancel a running attempt, click **Stop** in the task
details or press `Shift+X` on the terminal Board. A stop is recorded as
**stopped by owner**. An attempt that hits its deadline is recorded as
**timed out**, and work left running when Marshal restarts is marked
**interrupted**. The chat can reply before the attempt ends.

The attempt deadline defaults to 15 minutes, using the existing role-turn
timeout. A shorter remaining build wall-time budget takes precedence. After a
stop or timeout, you can give the stage command again. A stopped build's
commits and partial edits stay in its worktree. The next build uses a fresh
worktree for that task. If a hand-in or merge already landed, Marshal keeps it.

Requirements, design and architecture are optional in Manual. To order work
directly, save the goal (`/goal create <what to do>`), then run `/marshal tasks`,
`/marshal approve` and `/marshal build <task>`. Nothing starts between commands.
When the project has an accepted architecture, Manual work is still checked
against it, but only to record: drift never returns a task, never stops a merge
or delivery, and is never added to the chat. Manual review turns carry no
architecture verdict, so a review never sends a task back for drift either. It
shows on the Web Board's
Architecture view as finding rows and a **DRIFTED** badge until you close
those findings.

In the default edition you can also simply tell the Marshal chat what to do: it
does plain orders itself, like the provider's own CLI. When you ask it for a
worker, the order is its own run with one task, and its build starts at once; no
architecture or project contract is needed. An order may be plain language:
only what to do is required. A missing title, acceptance criterion, file list
or check is filled in (an order without files may change any top-level file or
folder the project tracks, except governance, CI and agent instruction files
and tool configuration the next session loads (`.mcp.json`, `opencode.json`,
`.vscode`, `.husky`, `.githooks`, `.envrc` and the like), which an order must name; a
new top-level file must be named; an order without
a check builds without running one). Orders never wait for each other: you can
give the next order while earlier ones build or wait, their builds run side
by side, and a review or merge of one order does not wait for another. No provider check runs first: a worker provider MARSHAL never checked
builds in reduced mode, as its own CLI would, and the Activity says so with
each such build, naming the provider and how to check it (Providers, `v`). When a build cannot start, the
chat's answer and the Board's **From you** line say why and what fixes it.

Manual build results include the worker's final explanation when available,
even if it stopped without making a change. The terminal and chat build
activity and the Web Board receipt show that explanation with secrets
redacted, along with the exit codes Marshal observed for the approved checks
it ran on the recorded commit.

`/marshal merge <task>` (or "merge order-1" in the chat) puts the order's work
on your branch: it accepts a hand-in nobody reviewed (recorded as an acceptance
without review) and delivers the run at once, onto your branch as it is now,
even when it moved since the order started or has uncommitted changes Git can
keep. A branch that changed the same files stops the delivery, says so and
changes nothing; once that is sorted out, merge the task again to retry the
delivery. A build asked for after your branch moved (your own commit, or
another order delivered) starts as well; only a branch rewritten so it no
longer holds the commit the order started from is refused, with that reason.
Edits to instruction, CI, policy or agent-settings files (`CLAUDE.md`,
`AGENTS.md`, `.github/`, `.claude/` and the like), committed or not, never stop
an order's build, merge or close in Manual. Review and `/marshal close` are optional. A function asked for on an
order whose build, review or merge still runs answers at once that the step is
still running instead of waiting. While a run waits for you, the Board shows YOUR TURN and
names the next step; `y` on Home, then `Enter` a moment later, does it (build, merge).

A task the review sends back is your turn too: **From you** offers to build it
again, and the Board never calls it a stopped run. A task built again (sent
back by a review, refused by its merge because another task changed the same
file, or moved to another worker) starts from the work already merged in its
run, so its new change never undoes that work. A merge that sends a task back
says why in plain words. Asking for tasks only plans them: nothing is built
until you ask for a build. Accepting an architecture in Manual mode starts
nothing by itself. If a build waits because Git has no `user.name` or
`user.email`, set both; the next build order (in the chat, `/marshal build`, or
one `y`, then `Enter`, on the Board) then starts the build without a separate resume.

**Orders in the Marshal chat (default edition).** In Manual the Marshal chat
is as free as the provider's own CLI (claude, codex, agy, opencode). Give it
orders in plain language, in any language, one after another, and it carries
out each one:

| You say in the chat | What the Marshal does |
| --- | --- |
| A plain order, for example "add a div function to calc.py", "run the tests", "commit this", "push" | Does it itself in the project directory when the provider's tools are available and permitted. The provider's permission prompts are yours to answer in its terminal or in the Board inbox for the docked chat. If a required tool is unavailable or denied, the chat tells you which tool was blocked. A worker starts only when you ask for one. |
| A worker order, for example "have a worker add a div function to calc.py" | Writes one task (instructions; acceptance criteria, files and a check when it knows them). Marshal saves a goal if none is active, starts the order as its own run, records your approval of that one task and starts a worker on it. |
| Another worker order while earlier ones build or wait | Starts it as another run at once. Earlier orders keep their state; nothing has to be reviewed, accepted or merged first. |
| "make the architecture", "make tasks", "requirements and design" | Runs that one function. With no goal yet, your request becomes the goal. No earlier stage is needed. |
| "build / review / merge order-1", "final check", "deliver" | Runs that one function on the named task's run. A merge puts the work on the branch your checkout was on when you gave the order, and the reply names it. |

Your chat message is the authorization. Only the live Marshal chat bound to
this workspace can do this, and Auto mode refuses it. The Marshal never starts
the next stage on its own; long functions run in the background and their result
appears in the Activity and on the Board.

A new chat opens empty and waits for your first message (0.4.12 sent a
`Hello.` turn of its own; fixed in 0.4.13). In Manual (default edition)
MARSHAL types nothing into the chat
on its own: no plan-only guard watches your or the chat's edits and commits, no
decision request or JSON is sent to the chat (requests the runtime does not
settle itself wait in the Board inbox), a reopened run with a hand-in waits for
your review command, a closed run is only shown as done on the
Board, and a setting or execution-preference change is noted in the Activity
and the Marshal's inbox, not typed as a chat turn. On a review built from the
project summary, submitting a request sends it to the open Marshal chat. In
Manual, the provider's own terminal receives your words and a reference to the
exact selection saved in the Marshal's inbox. Accepting the architecture is
shown as a note in the docked chat or left in the inbox for the provider's own
terminal.
In the docked chat a notice that arrives while your turn is running
waits for that turn to end.
The architecture review page shows replies and clarification questions. The
provider's own terminal in Manual gets one turn per submission. In the docked
chat and in Auto, Marshal sends one reminder if the first turn ends without a
reply. The owner can retry or withdraw an open request from the review or the terminal
architecture card. In Manual, you can accept the current revision while a
request is still open, including after a restart. The review keeps the request
history and a late reply cannot change the accepted revision.

Two guards stay in Manual, and only these. Marshal's own private state: the
chat is kept off Marshal's database, knowledge, backups and architecture
folders and off `sqlite3` and `tmux` (the Board runs in a tmux pane), and a
worker order that named no files leaves agent and tool configuration
(`CLAUDE.md`, `AGENTS.md`, `.mcp.json`, hook and CI folders) alone unless the
order names such a file. And the Board's destructive keys: stops, quits,
accepts and a card's own action ask first and take a deliberate `Enter`, so
typed text never runs them. Neither refuses a plain order you give. Switching the work mode restarts an open chat
(also one that is starting, restarting or lost its MCP connection);
Manual inherits the provider's permissions. If the provider's saved conversation
used Marshal's read-only settings or its launch settings are unknown, Manual
opens a fresh conversation and carries recent messages into it as context.
Auto starts the chat confined again. A chat that cannot be stopped on the way to Auto gets no more
messages until it starts again. The governed edition keeps the read-only Marshal chat and
has no chat functions; the Marshal tells you which command to type.

In the default edition, use `/marshal build <task> --skip-tests` to omit task
checks, `/marshal accept-unreviewed <task>` to accept a hand-in without merging
it, or `/marshal merge <task>` to accept and deliver it in one step. Merging the
last task of a run delivers the run; no final check or close is required. The
governed edition keeps each order in the goal's open run until earlier tasks
are reviewed or merged, and requires task review and a passing final check on
the integration commit before delivery.

Codex task review uses your selected model when the active account offers it.
If the catalog no longer offers that model, Marshal selects one the account
lists. In the default edition, Marshal tries another eligible provider when
an independent reviewer rejects a model or is otherwise unavailable. In
Manual, a review that cannot finish reports that it was skipped and leaves
the hand-in available to merge. For an older run paused on a failed review,
use **Accept without review** for the named task on the Web Board or type
`/marshal accept-unreviewed <task>` on the Terminal Board. This clears that
review pause and leaves the task ready to merge.

If you supply a goal to plan or architecture before saving one, the typed
command saves the goal and stops. Run the planning action again to start that
stage. The same function called from the Marshal chat saves the goal and runs.
A Terminal Board attached to `marshal serve` submits Manual goal intake,
planning, architecture and task commands to the authenticated host.
`/goal cancel <reason>` followed by `/goal cancel confirm` cancels the exact
active goal revision, including a goal saved in a different terminal session.
Task generation and import require a saved goal. When the active goal revision
has a ready or approved plan, the Web Board hides generation and import and
offers **Bind approved plan** when the approved plan has routes.

Each action stops after its result is saved. Planning notes and architecture
belong to the exact goal revision. Accepting that architecture records its
revision, and reopening it shows the saved review in read-only mode. Opening
a pending project contract from its approval card reviews that contract.
Accepting it sends the bound contract instruction to the Marshal. Tasks
can be made without an accepted architecture when the work does not depend
on one. Work that needs an approved plan still uses that plan and the
evidence it requires. Approving a plan, or binding an approved one, starts
no task: the tasks stay queued.

An explicitly imported task draft uses the usual task JSON inside a
`draft` field, with `goal_id` and `goal_revision` alongside it. The
publication uses the existing plan draft file and ready marker under the
project runtime directory. Reopening Marshal chat leaves the published draft
and ready marker available for explicit import. A draft for a prior revision
is refused. Manual drafts use the explicit approval command or the Web
Board’s Manual approval control.

---

## 2. Workers (Dispatching Phase)

Once approved, tasks are dispatched to assigned worker agents (such as Claude Code, OpenAI Codex, OpenCode, or Antigravity):

- **Git Worktree Isolation**: Each task executes in its own dedicated Git worktree on a unique task branch. This ensures agents never conflict or overwrite each other's work while running in parallel.
- **Scope Enforcement**: Workers are assigned specific files or directories and tasked with fulfilling the acceptance criteria.
- **Hand-in**: When the worker completes its code edits, it submits a hand-in containing commit digests, modified files, and initial check results.

---

## 3. Independent Review (Reviewing Phase)

In Auto, by default, every hand-in is reviewed by **another agent with a fresh context**. In Manual (default edition) a review runs only when you ask for one.

- **No Self-Grading**: The reviewer runs in a session of its own, started clean: it shares no conversation with the worker and never resumes the worker's session. A provider other than the worker's is preferred (if Codex implemented a task, Claude Code or Antigravity reviews it). When no other provider is available, the worker's own provider reviews in a new session, and the review records that fallback and its session.
- **Criteria Verification**: The reviewer inspects the Git diff against the plan's acceptance criteria, checking code quality, missing edge cases, and adherence to project invariants.
- **Rework Loop**: If the reviewer finds defects or unmet criteria, the task is marked `returned` (`r`) and sent back to the worker with specific review comments. If criteria are met, the task is marked `accepted`.

---

## 4. Final Independent Check

After the tasks finish, Marshal prepares for integration:

- **Final check**: An independent check evaluates the integrated solution and reruns its checks.
- **A fresh session, not necessarily another provider**: The checker runs in a new agent session with no shared conversation and no worker's session resumed. Marshal prefers a provider that did none of the run's tasks; when none can take the role, a provider that did tasks checks them in a fresh session, and the evidence records that session and the fallback. A checker that reuses a worker's session is refused.
- **Which provider checks**: Any provider can check when it is switched on, installed, can reach its tools and has room in its limit. Marshal prefers a provider other than the one that built the work. To choose the provider yourself for upcoming runs, use `/marshal settings final-provider <any|codex|claude|opencode|agy>`. The check always runs in a fresh session, separate from the workers and reviewers.
- **What is recorded**: Marshal records which provider and model ran the check, and for which commit. It takes the model's name from the provider's own records of the session, never from what was asked for or from what the model says about itself. If those records are missing or disagree, the check is not recorded.
- **Objective Proof**: Completion is based on real execution status, process exit codes, and test outputs, not on model self-assertions.

---

## 5. Delivery to Your Branch

When the final check confirms that all tests and criteria pass:

1. **Merge**: Marshal merges the task branches into your project's branch. That is the branch the project was on when Marshal set it up (the setup screen names it), often `main`.
2. **Records**: The run's figures, the record of the final check and the task history are saved in `.marshal/state.db`.
3. **Close**: The run closes, and the chat receives `[Marshal] The run closed: …`, which names the branch.

Task changes follow an enforced transition table: invalid moves are refused,
including attempts to skip review or reopen terminal work without an authorized
plan amendment. Interrupted merges and closes recover from durable evidence;
a changed target or incomplete checkout is checked before recovery continues,
and a merge not yet published is not published once the accepted architecture
changed: the run pauses like any interrupted merge, and every later merge is
checked against the current architecture. A recovered merge is also checked
again before it is published. Outside recovery, a merge whose architecture
changed between its check and its publish publishes nothing and is checked
again on the next try.

## Architecture lifecycle

The project has one living architecture. For its baseline, the Marshal maps the whole project into top-level areas or planes, with nested sub-blocks for components that have internal structure. All baseline parts appear as new. Each later goal proposes the next revision, keeps existing component IDs, records removals, and ties requirements to components.

The Marshal drafts each active dependency with what flows, the transport or call mechanism, and the source's read, write, or execute access to the target. When the code or confirmed design specifies a lifecycle, the Marshal drafts its steps or states and transitions. Select the owning component in the browser review to inspect the declaration and its source. After acceptance, those declarations populate the [Architecture workspace](architecture-workspace.md) Logic and Hybrid views.

Standalone browser drafts also show nested parts, connection details, and sourced lifecycles. The governed edition uses these drafts and browser review without an accepted-project-contract store.

In the default edition, the Marshal reads the accepted architecture with its own tool (`marshal_project_contract_read`) before it drafts the next revision. It reads a large architecture in several pieces. You do nothing for this.

Press **`a`** on the Board, or use **`/marshal architecture`**, to open the current architecture at any time. **`o`** opens the card of a proposal waiting for your acceptance. The browser header shows `rev N → N+1 · proposed` while waiting and `rev N · current` after acceptance.

Thin grey borders and edges show current parts. Bold blue solid borders and edges show additions, with a “new” tag on parts. Changed parts have a solid amber outline and a “changed” tag; changed connections have an amber highlight. Open a part or connection to see its before and after fields. Removed parts are faded and struck through. Use **Only this goal’s changes** to focus on the proposal while keeping connected existing parts as context.

The wheel scrolls the drawing, Shift+wheel scrolls it sideways, and Ctrl or ⌘+wheel (or a pinch) zooms about the pointer between 25% and 400%; **Fit** may go lower so that a large drawing fits. Drag to pan. The −, +, **Fit** and **100%** buttons do the same, and so do the keys: arrows pan, `+` and `-` zoom, `0` fits, `1` is 100%. Click a part that has something inside (it shows "N parts inside", or, with **Advanced view** on, any part, whose inside is then derived from its code) to open it: the drawing zooms into it, the breadcrumb and the page address follow, and that part's panel (description, covers, incoming and outgoing links) stays open beside its inside. The pointer turns into a zoom-in cursor and the tooltip says "Click to open" on such parts. Click a part with nothing inside to focus it: it and its neighbours stay bright and its panel opens. With the keyboard, `Enter` opens a part and `Space` focuses it; `Backspace`, the breadcrumb or the browser's Back button return. A drag that pans never opens a part, and **Select area** and the pencil work as before.

To ask the Marshal about something, use the pencil, Shift-click (or Alt-click) a part or connection, or **Select area**. This works on every level, including the levels derived from code in Advanced view: packages, files, and the connections between them. For one file you can also name a declaration (`Runtime.Open`). The request then carries the exact place, by breadcrumb, kind and repository path, and is marked "derived from code, not reviewed". The server checks that every path is one drawn on that level, inside the project and not a symbolic link. A request about derived code never changes the architecture and never affects **Accept**: the Marshal only answers it. Open requests show as a dot on the element, and **History** lists every request with its path.

Comment on the drawing, choose builders if available, and select **Accept architecture** when ready. In Auto, the Marshal then plans the work and continues the run; in Manual, accepting records the architecture and nothing starts before your next order. **History** lists revisions with their date, goal, run, and who accepted them. Select a revision to inspect its drawing and changes against the preceding revision; return to the latest architecture to comment or accept.

After a run, components whose paths were changed can show **built**. A failed conformance check marks them **differs from the architecture**, so you can see where the implementation needs attention. These marks appear when the run supplies conformance results.

In the default edition, each worker is given the parts of the accepted architecture its task belongs to: what each part is for, its files, what it depends on and what uses it, with a map of the other parts. A large slice leaves out whole descriptive sections and names them; it is never cut, and an Auto task whose rules alone do not fit is refused so it can be split (see [Architecture workspace](architecture-workspace.md)). In Auto, every hand-in is checked against that architecture. Both the Marshal and the independent reviewer must say whether the hand-in fits it, naming each file that does not fit and the part it should belong to. A review that leaves this out cannot accept the task, and a file that does not fit sends the task back to its worker. A new source file that belongs to no part also sends the task back. A change to an existing file that belongs to no part, to documentation or to tests is only pointed out. A task that names no part may write only files no part owns, and a change that leaves a part with no file returns the task. Code that uses another part without a declared dependency returns the task. When an architecture accepted before explicit dependency lists declares no dependency at all, only uses the task adds return it; uses already in the code stay recorded findings. Set `architecture-conformance` to `warn` to only record new uses too while the architecture is revised. The check fails closed: when the accepted architecture or the handed-in code cannot be read, or a handed-in file's imports cannot be read, the hand-in is returned instead of passing. A project with no accepted architecture yet has nothing to check.

In Auto mode the same check runs again on every staged merge and before delivery, over the whole run from its approved base. It reports only what the run introduced, so drift already in the code does not stop unrelated work, and it catches two tasks that only together use a part they may not (for example one adds `go.mod`, the other an import that only then names the project's own package). A merge that fails returns the task; a delivery that fails stops before the target branch moves and says why. A check that cannot run publishes nothing. Each merge records the digest of the architecture it was checked against, and a journaled merge is not finished under a different one. The final architecture review cites source lines; every `file:line` cite must name an existing line of the reviewed source, or the review is refused. Every architecture revision, not only the first, must still cover all the project's source files. The governed edition does not save the accepted architecture in this form.

A file that several parts name belongs to each of them: a link to any one of them allows the use. A return names the file, the use and the missing link. 0.4.12 read such a file as belonging to one part only and could return a finished task for its test; that is fixed in 0.4.13 (see [Troubleshooting](troubleshooting.md#known-issues-in-0412)).
