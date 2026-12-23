# How a Run Works

Marshal coordinates multiple AI coding agents to complete software engineering goals reliably. Instead of relying on one model to plan, code, review, and test everything, Marshal divides responsibility into a five-stage lifecycle:

```text
[Goal] ──> [1. Plan] ──> [2. Workers] ──> [3. Cross-Review] ──> [4. Final Check] ──> [5. Delivery to Your Branch]
```

Each project runs in one of two work modes, chosen once before the first goal.
Auto is locked in 1.1.0 and comes back soon; what this page says about Auto
describes it when it is open.
**Auto** drives these stages and runs the checks required by the approved plan. In **Manual**
nothing starts on its own and, in the default edition, nothing is forced: each
stage waits for your command or your order in the Marshal chat, and the chat
does plain orders itself (see [Manual planning](#manual-planning); a
step-by-step start is in [Working in Manual](getting-started.md#working-in-manual)).

> [!WARNING]
> **Host Execution Notice**: In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement. A worker has its own copy of the code (a Git worktree), but it runs as you and can read and change other files on this computer. In default Auto, Marshal approves the imported plan and starts work. If the plan reduces guarantees, Marshal asks you to confirm first. Delivery requires your architecture acceptance and a passing final check. Use **Stop** on the Board (`Ctrl+X` or `Shift+X` twice in the terminal) to stop running work.

---

## Host mode

`marshal` starts the project's Marshal in the background and opens in your terminal. Closing the terminal window stops nothing: the Marshal, its chat and the workers keep running. Running `marshal` again returns to them. Press `q` or type `/quit` to open the leave confirmation. **Stop** stops work and keeps its worktrees, branches and hand-ins. **Continue** resumes work stopped this way.

The background Marshal ends by itself about five minutes after its work is done, nothing waits for your answer, and every window and browser tab of the project is closed. `marshal serve` starts one that stays until you stop it, with no Board open. Run `marshal` in another terminal to open a Board on that host; closing that Board leaves the host, the runs and the Web Board running, and Board decisions continue. On a hot computer the host starts fewer workers for Auto runs (half, never below 2) until it cools, also with no terminal open.

Board buttons and one-use Board links under `marshal serve` need a local secret. Marshal creates it by itself, in a private file in your home folder; you do nothing. In the governed edition they also stay off until Marshal has tested at start that workers cannot reach its control sockets. If that test fails, you can still watch the run, but buttons and links are refused, with the reason.

---

## 1. Plan (Drafting Phase)

A run begins when you provide a goal—either by pressing `s` on the Board or typing into the Marshal chat. The Marshal fills a requirements card; press **Confirm all** on the Web Board, or `y` on the Board (one press confirms them all; on the open card, `Enter` does the same). To change an answer, type a correction: **Type a correction** on the Web Board, or `s` on the Board.

1. **Clarification**: The model acting as the **Marshal** analyzes your repository structure, asks clarifying questions if requirements are ambiguous, and aligns on technical constraints.
2. **Architecture Contract**: The Marshal drafts an architectural proposal and project contract. The **Accept architecture** card waits on the Board (`YOUR TURN`). Press **Ctrl+K**, then `decide`, for the card, then Enter to open the Web Board's **Architecture** page, where you can review, comment and accept. Use `/marshal web copy` to copy the private review link. In default Auto, planning and integration can proceed during review. Delivery requires your acceptance. When you accept, Activity says "Architecture accepted · continuing" and the run goes on by itself.
3. **Task Decomposition**: Each task names a concrete code change. Checks of behavior that already exists belong in the plan acceptance criteria or the final check. Each task specifies:
   - Target files or directories.
   - Assigned worker provider.
   - Objective acceptance criteria.
   - Executable verification checks (e.g., unit test commands, linter runs).
4. **Plan Approval**: In default Auto, Marshal approves the imported plan and starts workers. If the plan reduces guarantees, Marshal asks you once before approving. In the governed edition, you approve the plan. You can choose **Plan** from **Ctrl+K** after a run starts and use **Stop** with `Ctrl+X` or `Shift+X` twice on the Board.

Marshal reserves the task IDs `integration` and `r<number>-integration` (for
example `r2-integration`) for its integration worktrees, regardless of
capitalization. Names such as `payment-integration` are allowed. If plan validation
or binding reports a reserved ID, rename the task and update any dependencies
that refer to it.

### Docs and tests for changes in the same run

When a separate task documents or tests a change planned in the same run, the
draft names the implementing task in `documents_or_tests`. Marshal adds it to
the task's dependencies, so the docs or tests build after the implementation
is merged, even when the tasks edit different files.

A rebuild after a return uses the current run integration head, including
work merged since the previous attempt. The reviewers see the hand-in
applied to that head in a detached checkout. The original attempt and its
check results remain available as evidence.

If the only reason to return a hand-in is a change supplied by another task
in the run, the return uses none of the worker's rework allowance. The terminal
Run view and the Web Work page name the supplying task. An open supplier must
merge before the dependent task can rebuild. In a serial run, Marshal moves
the supplier and its prerequisites ahead of the waiting task. If the supplier
has already merged, the dependent task is ready to rebuild on that change.

### Manual planning

Choose Manual on Home (on a new project, `m` or `M` on the terminal Board; **Manual** on the Web Board) or set `/marshal settings work-mode manual` before beginning a goal. Marshal stops after each action and waits for your next command.

Use **Tell the Marshal** on Web Home to give Manual steps. The Manual button
row is available on other Web pages. Home has a separate **Save goal** form for
the first goal.

| Owner action | Terminal Board | Web Board buttons |
| --- | --- | --- |
| Save the goal, or change the saved one | `/goal <sentence>` | **Save goal** for the first goal; to change a saved one, type `/goal <sentence>` in **Tell the Marshal** |
| Save requirements and design | `/marshal plan [<goal>]` | **Draft requirements and design** |
| Open a review in the Web Board's Architecture section | `/marshal architecture [<goal>]` | **Open architecture review** |
| Create the task graph | `/marshal tasks` | **Prepare tasks** |
| Import a published task graph | `/marshal tasks import` | **Import published tasks** |
| Record plan approval or bind an existing approved plan | `/marshal approve` or `/marshal use-plan` | **Approve plan** or **Bind approved plan** |
| Build and collect a hand-in | `/marshal build <task>` | **Build** |
| Build again with the prior hand-in | `/marshal build <task>` | **Rebuild** |
| Explicitly start fresh | `/marshal build <task> --from-scratch` | **Build <task> from scratch** |
| Review a hand-in | `/marshal review <task>` | **Review** |
| Merge a checked hand-in | `/marshal merge <task>` | **Integrate** |
| Check the integrated result | `/marshal check` | **Final check** |
| Send a hand-in back with a reason | `/marshal return <task> <reason>` | **Return <task> for rework** in the terminal action palette |
| Deliver the integrated result | `/marshal close` | **Deliver run** |

Manual planning selects an enabled, signed-in provider when no planner has
been chosen. The planning receipt and Board Activity name the provider used.
When preparing tasks, Marshal gives the planner the worker model names reported
by the installed provider CLIs and the configured defaults it can resolve.
Leaving the model blank lets Marshal apply the worker default. If the draft
names an unsupported model, Marshal uses a matching name (for example, Claude
Code's `sonnet` alias) or the worker's default before saving. Activity records
the correction.

When `/marshal use-plan` starts a new parallel run of the same approved plan,
each task opens its next execution lane from the new run’s admitted integration
base. Earlier branches, worktrees and lane evidence stay available. If lane
admission finds a mismatch, the paused card shows the field or path and the
expected and found values. The complete diagnostic stays with the Activity
notice. On the terminal Board, open **Run**, select the lane admission notice
and press Enter. On the Web Board, expand the notice in **Activity**.

**Say it in the chat.** In Manual, **Tell the Marshal** on Web Home and the
terminal chat take short sentences for these steps, including when you reopen
a compatible saved Manual run after upgrading. Give several steps in one sentence, such as
“Review order-12, then merge it, then build order-13 and order-14.” In this
order, “merge it” refers to the one task named in the preceding clause.
An order with a line break goes to the Marshal as an ordinary message.
Marshal binds the named tasks before the first step and applies the usual
merge checks and build admission. Activity shows each outcome. If Marshal
refuses a step, it reports the task and reason, skips dependent steps and
continues with independent ones.

| Say | Does | Button |
| --- | --- | --- |
| `save the goal: <words>` | `/goal <words>` | **Save goal** |
| `plan it` · `make the plan` | `/marshal plan` | **Draft requirements and design** |
| `draw the architecture` · `review the architecture` | `/marshal architecture` | **Open architecture review** |
| `make the tasks` · `import the published tasks` | `/marshal tasks` · `/marshal tasks import` | **Prepare tasks** · **Import published tasks** |
| `approve the plan` · `use the approved plan` | `/marshal approve` · `/marshal use-plan` | **Approve plan** · **Bind approved plan** |
| `build order-12` · `build it` · `build order-12 without tests` | `/marshal build <task> [--skip-tests]` | **Build** · **Build without tests** |
| `rebuild order-12` · `build order-12 from scratch` | `/marshal build <task> [--from-scratch]` | **Rebuild** · **Build <task> from scratch** |
| `review order-12` · `review it` | `/marshal review <task>` | **Review** |
| `accept order-12 without review` · `merge order-12` · `drop order-12` | `/marshal accept-unreviewed` · `merge` · `drop` `<task>` | **Accept without review** · **Integrate** · **Drop** |
| `run the final check` · `deliver the run` | `/marshal check` · `/marshal close` | **Final check** · **Deliver run** |

`build … without tests`, `accept … without review` and `drop …` are available
in default Manual. Both editions offer the owner's merge for a hand-in whose
task check passed. An owner typing `merge order-12` in chat gives the merge
command directly. A sentence runs the same action the button offers. On the Web
Board it uses the button's goal and run binding, request record and receipt,
and checks that the step is still offered when it starts. Requests run one at
a time (a second `build order-12` while the first waits is refused). An owner
command naming the task under review can wait for that review as described in
[Manual planning controls](board-and-keys.md#manual-planning-controls).
The final check and the delivery follow the run, also when no button offers
them.
The architecture sentence opens the review in the Architecture section when
the draft is ready, as the button does. In the
terminal the step is checked against what the buttons offer now, then runs as
the typed command. When you name a task, `merge order-12` and
`/marshal merge order-12` decide the same way: by that task alone, also while
another task builds or is under review, and a refusal gives the command's own
reason. Any other step the buttons do not offer (the plan not approved, no goal
yet) is refused in words and nothing starts. `it` means the one task the buttons
offer for that step; if there are several, the reply lists them. Integrating, dropping, accepting without review
and delivering are never done for `it`: name the task or the run.

You can put orders behind the goal: “Save the goal: a tide command. Make one
task for it and build it.” saves only the goal, says so, and passes your message
on to the Marshal for the rest. If Marshal cannot tell the goal from the orders,
it saves nothing and the Marshal gets your message as you wrote it. If the
project already has another goal, the message is refused with that reason and
the orders are not sent.

Otherwise Marshal takes whole short sentences only, and only in Manual: anything
else, such as “tell claude: why did this fail?”, goes to the Marshal as before. In the default edition's Manual
chat, the Marshal can still invoke steps such as `build` and `review`.
Merge requires your own command. `/say`, `/msg` and `/handoff` are typed the
same way in the Web chat box as in the terminal.

#### Review, merge and build in one chat order

In Manual mode, say “Review X and Y, then merge both, then build Z.” Use
task IDs or a unique task name such as “the README task.” “Both” refers to
exactly the two tasks in the review clause, in the order you named them.
“The remaining task” resolves to a build target when exactly one other
unfinished task is in the current run.
To start another named build in the same order, add “then build W.”

MARSHAL saves the bound order, waits for the reviews to finish, then checks
and integrates each accepted named hand-in in order. It starts the named
build through the usual worker admission. If a reviewer cannot start yet,
the order stays on that review and checks availability again. If a review
returns a hand-in, Activity reports the reviewer's reasons and explains each
dependent step that was skipped. Independent steps continue through their usual checks.
The order resumes from its recorded progress after restart. The integrated
work is on the run branch. Delivery is a separate owner command.
After the requested builds are admitted, one reply lists the result of each
step. Work tracks the builds after they start.

### Resuming with an amended plan

When an Auto run pauses for a plan change, approve the amendment for the
same goal and choose **Resume with amended plan** on the Board or type
`/marshal use-plan`. The run keeps its ID and integration branch. Unchanged
merged tasks stay merged. Changed and new tasks get fresh task branches.
Removing an unmerged task from the approved plan takes it out of the run
and leaves its branch and recorded work available. Draft amendments leave
the run's task list intact while the owner reviews the proposed scope. New
governed tasks need a route and an eligible worker assignment in the plan.

A change you make while the finished work waits for **Deliver** takes the
same path. The delivery card goes away, the changed plan waits for your
approval, and one approval continues the same run on its merged work. A
merged task the change touches is built again on top of what is merged. A
changed plan that leaves out a merged task is refused, and the delivery card
stays. While a worker, review or merge is in progress, the changed plan
waits and Activity says so. A plan for a different goal starts its own run
once nothing drives the earlier one, which is then closed without delivery;
Activity names the branch with its merged work.

The reason you give with a return stays visible on the task and carries into the
rework. A task that was accepted must be returned before it can be built again.

`/marshal close` delivers the integrated result. On a run that is paused, it
closes the run without delivering instead: your branch is not changed, and the
merged work stays on the run's integration branch, which the reply names (merge
it yourself with `git merge <branch>` later, or start a new goal that builds on
it). If nothing was merged, the reply says so and names the branch or folder
that holds the unfinished work, if there is any. In the terminal action palette this is **close the
paused run without delivering**.

In the default edition's Manual mode the final check is your choice, so it
never holds a delivery back. If the check did not accept the result, or
stopped before a verdict, you can run it again, or deliver the run as it is:
say "deliver the run", choose **Deliver run** on the Web Board, or type
`/marshal close`. The reply, both Boards and the run's history then say that
the final check did not accept the result (or did not finish), and why. The
delivery is never shown as checked. A run paused for any other reason is not
delivered this way. The governed edition still requires a passing final check.
The final check judges the tasks that are in the run: a task you dropped is
left out of it.

`/marshal close` always answers in one line:

- Nothing to close: "Nothing to close: the last run is already closed.", or,
  while a new goal is still settled or planned, "Nothing to close yet: no
  work has started for this goal." (in Auto, where the Marshal approves its
  own plan); where you approve the plan, the line adds "When the plan is
  ready, approve it with y on the Board."
- An earlier Auto run is still open behind a closed one: the first
  `/marshal close` names it, the second closes it without delivering.
- A changed plan of a run waits for your approval: the run closes without
  delivering and its merged work stays on the integration branch.
- The run waits for you, for example for your Accept of the architecture:
  the first `/marshal close` says what it waits for. Choose **Decide the
  waiting card** from **Ctrl+K** to open the terminal card. Typing `/marshal close`
  again within ten minutes closes the run without delivering, as above.
  The architecture revision the run waited for is withdrawn (it stays in
  the proposal history, not accepted), so its Accept leaves the Board, the
  Inbox and the Web Board; the next goal drafts its own revision. A run
  closed this way opens no "what next?" card: nothing was delivered.
- A worker is building: "A worker is building task T1. To close the run now:
  use Stop, then /marshal close. The run closes without delivering."
- You used **Stop** before delivery: it closes without
  delivering.

A wait for you is never reported as "a Marshal operation is already running".
After the close a new goal starts as usual.

For each Manual build, review, integration, final check or delivery attempt,
the Boards show its phase, start time, deadline and outcome. In the terminal,
look in **Activity** on the Run page. In the Web Board, open the task details
for a task attempt or **Activity** for a run attempt. Use **Stop** on the
terminal Board or on the Web Board toolbar to stop running work.
A stop is recorded as **stopped by owner**. An attempt that hits its deadline is recorded as
**timed out**, and work left running when Marshal restarts is marked
**interrupted**. The chat can reply before the attempt ends.

A build may take 60 minutes; change it with
`/marshal settings manual-build-minutes <minutes>` (without that setting,
`MARSHAL_ROLE_TURN_TIMEOUT` applies when it is set). While a build runs, its
line shows the time so far and the limit, for example `12m of 1h00m`. Reviews,
merges and checks keep the role-turn limit (15 minutes,
`MARSHAL_ROLE_TURN_TIMEOUT`). When a
build reaches its limit, Marshal says so in one sentence that names the task,
the limit and the folder where its unfinished work is kept; building the task
again continues in that same worktree, and the worker is told to continue that
work rather than start over; if another task merged changes meanwhile, Marshal
first brings them into that work (a conflict is left for the worker to
resolve). In the governed edition the work stays in that folder for you to look
at, and partial edits stay there for inspection. After a stop, you can give the stage
command again. A stopped build's partial edits stay in its worktree, and a
new build carries forward any previously recorded hand-in. If a hand-in or
merge already landed, Marshal keeps it.

Requirements, design and architecture are optional in Manual. To order work
directly, save the goal, then run `/marshal tasks`,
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
worker, the order becomes a task in the goal's open run (the first order opens
it), and its build starts at once; no architecture or project contract is
needed. Follow-up orders and earlier hand-ins for the same goal stay in that one
run. An order may be plain language:
only what to do is required. A missing title, acceptance criterion, file list
or check is filled in (an order without files may change any top-level file or
folder the project tracks, except governance, CI and agent instruction files
and tool configuration the next session loads (`.mcp.json`, `opencode.json`,
`.vscode`, `.husky`, `.githooks`, `.envrc` and the like), which an order must name; a
new top-level file must be named; an order without
a check builds without running one). Orders do not wait for each other to start:
you can give the next order while earlier ones build or wait, their builds run
side by side, and a review or merge of one order does not wait for another. No provider check runs first: a worker provider MARSHAL never checked
builds in reduced mode, as its own CLI would, and the Activity says so with
each such build, naming the provider and how to check it (Providers, `v`). When a build cannot start, the
chat's answer and the Board's **From you** line say why and what fixes it.

Manual build results include the worker's final explanation when available,
even if it stopped without making a change. The terminal and chat build
activity and the Web Board receipt show that explanation with secrets
redacted, along with the exit codes Marshal observed for the approved checks
it ran on the recorded commit.

`/marshal merge <task>` (or "merge order-1" in the chat) accepts a hand-in
nobody reviewed (recorded as an acceptance without review) and merges it. While
other tasks of the run are still open, the work lands on the run's integration
branch and the reply says so. When the last task merges, the run is delivered at
once onto your branch as it is now, even when it moved since the order started
or has uncommitted changes Git can keep. A branch that changed the same files stops the delivery, says so and
changes nothing; once that is sorted out, merge the task again to retry the
delivery. You can build after a commit, rebase or reset. After a rewrite, the worker
starts from the order’s saved commit and the merge applies the order’s changes
to the current branch.
Edits to instruction, CI, policy or agent-settings files (`CLAUDE.md`,
`AGENTS.md`, `.github/`, `.claude/` and the like), committed or not, never stop
an order's build, merge or close in Manual. Review and `/marshal close` are optional.
A Manual task review lets you merge, retry, build or review other tasks on either
Board. When a merge lands during a review, Marshal reviews that hand-in again on
the merged work, so the review takes longer and its verdict is never about an
older state. A typed command for the task under review is saved against that run and
task. Both Boards show “waits for the review of order-N”. The saved command
survives a restart and applies with the usual checks after the review. Only the
owner's explicit command can authorize a saved merge. If Marshal stopped after
starting a saved command, Activity reports the interruption so you can verify
its effects before giving it again.

During a running step, including a worker's
hand-in check, a review, a merge or the final check, Marshal immediately saves
notes, rebuilds, send-backs and new tasks from the terminal and Web chats. The
reply names the step, for example "saved; applies when the hand-in check
finishes." Marshal keeps waiting orders through a restart and applies them in
the order you gave them when the step reaches its safe point. A note for a task under review applies to
its next build. These chat orders save changes to the work you ask for. The
Marshal does not have to ask again. While a run waits for you, the Board shows YOUR TURN and
names the next step; `y` on Home, then `Enter` a moment later, does it (build, merge).

#### Merging a checked hand-in

In Manual, type `merge order-12` in chat, use `/marshal merge <task>` in the
terminal, or use the merge action on the Web Board if the hand-in passed its
task check. If a review returns the hand-in for changes, both Boards still
offer your merge and show the review's first reason as a warning for ordinary
findings. A return for a missing change from another task follows the
dependency wait described above. You can rebuild to address either kind of
return once its prerequisites are ready. Only your merge command starts the merge.
In a conversation, Marshal can run the merge stage only when your current
message explicitly orders the merge and names the same task. In an ordered
sentence you can refer to a task just named in the same sentence. Marshal
checks the staged result before integrating it.

#### Rebuilding a task

When you build a task again after a note, review, or merge conflict, Marshal
creates a new worktree at the run's current integration head and rebases the
changes from the last hand-in onto it. The earlier commit and evidence stay
available. If Git finds conflicts, the brief lists the files and tells the
worker to resolve them and run `git add` on each resolution. At hand-in,
Marshal checks unmerged files for conflict markers and stages the resolutions
when the files are clear. If markers remain, the hand-in message names the
files. In a Manual build with a retained checkout, finish resolving the listed
files there and retry the hand-in. Marshal stages the resolutions on retry.
When you send a task back with a note in Auto mode, the scheduler uses the same
replay when it next dispatches the task.
Select **Build <task> from scratch** on the Web Board's Work page or use
`/marshal build <task> --from-scratch` to start at the integration head without
the prior work. In the governed
edition, send the task back first. A completed serial Process 05 task still
requires fresh authorization before a worker can build it again.

A merge that sends a task back says why in plain words. Asking for tasks only plans them: nothing is built
until you ask for a build. Accepting an architecture in Manual mode starts
nothing by itself. If a build waits because Git has no `user.name` or
`user.email`, set both; the next build order (in the chat, `/marshal build`, or
one `y`, then `Enter`, on the Board) then starts the build without a separate resume.

**Orders in the Marshal chat (default edition).** In Manual the Marshal chat
keeps the provider's own tools. Give it
orders in plain language, in any language, one after another, and it carries
out each one:

| You say in the chat | What the Marshal does |
| --- | --- |
| A plain order, for example "add a div function to calc.py", "run the tests", "commit this", "push" | Does it itself in the project directory when the provider's tools are available and permitted. A permission question from Claude Code is yours to answer under **From you** on either Board. If a required tool is unavailable or denied, the chat tells you which tool was blocked. A worker starts only when you ask for one. |
| A worker order, for example "have a worker add a div function to calc.py" | Writes one task (instructions; acceptance criteria, files and a check when it knows them). Marshal saves a goal if none is active, adds the order as a task to the goal's run (the first order opens it), records your approval of that one task and starts a worker on it. |
| Another worker order while earlier ones build or wait | Adds it to the same run and starts it at once. Earlier orders keep their state; nothing has to be reviewed, accepted or merged first. |
| "make the architecture", "make tasks", "requirements and design" | Runs that one function. With no goal yet, your request becomes the goal. No earlier stage is needed. |
| "build / review / merge order-1", "final check", "deliver" | Runs that one function on the named task's run. A merge lands on the run's integration branch while other tasks are open; the last task's merge delivers to the branch your checkout was on when you gave the order, and the reply names it. |

Your chat message is the authorization. Only the live Marshal chat bound to
this workspace can do this, and Auto mode refuses it. The Marshal never starts
the next stage on its own; long functions run in the background and their result
appears in the Activity and on the Board.

A new chat opens empty and waits for your first message. Internal memory
requests stay out of the conversation, and ordinary chat is excluded from
memory suggestions. In Manual (default edition)
MARSHAL types nothing into the chat
on its own: no plan-only guard watches your or the chat's edits and commits, no
decision request or JSON is sent to the chat (requests the runtime does not
settle itself wait in the Board inbox), a reopened run with a hand-in waits for
your review command, a closed run is only shown as done on the
Board, and a setting or execution-preference change is noted in the Activity
and the Marshal's inbox, not typed as a chat turn. On a review built from the
project summary, submitting a request sends it to the open Marshal chat, with a
reference to the exact selection saved in the Marshal's inbox. Accepting the
architecture is shown as a note in the chat. A notice that arrives while your
turn is running waits for that turn to end.
The review in the Web Board's **Architecture** section shows replies and
clarification questions. Marshal sends one reminder if the first turn ends
without a reply. The owner can retry or withdraw an open request from the review in the Web
Board; the terminal architecture card has no key for it. In Manual, you can accept the current revision while a
request is still open, including after a restart. The review keeps the request
history and a late reply cannot change the accepted revision.

Two guards stay in Manual, and only these. Marshal's own private state: the
chat is kept off Marshal's database, knowledge, backups and architecture
folders and off `sqlite3` and `tmux` (your own tmux sessions stay out
of its reach), and a worker order that named no files leaves agent and tool configuration
(`CLAUDE.md`, `AGENTS.md`, `.mcp.json`, hook and CI folders) alone unless the
order names such a file. And the Board's destructive keys: stops, quits,
accepts and a card's own action ask first and take a deliberate `Enter`, so
typed text never runs them. Neither refuses a plain order you give. Switching the work mode restarts an open chat
(also one that is starting, restarting or lost its MCP connection);
Manual inherits the provider's permissions. If the provider's saved conversation
used Marshal's read-only settings or its launch settings are unknown, Manual
opens a new conversation and gives it the earlier turns as information; the chat
says how many.
Auto starts the chat confined again. A chat that cannot be stopped on the way to Auto gets no more
messages until it starts again. The governed edition keeps the Marshal chat confined and
has no chat functions; the Marshal tells you which command to type. A sentence typed on the Board (`s`) that names a waiting task, such as `Build make-greeting.`, starts that build as `/marshal build make-greeting` does. A Claude Marshal there asks you before each tool it uses, and changes a project file when you allow it.

In the default edition, use `/marshal build <task> --skip-tests` to omit task
checks, `/marshal accept-unreviewed <task>` to accept a hand-in without merging
it, or `/marshal merge <task>` to accept and deliver it in one step. Merging the
last task of a run delivers the run; no final check or close is required. The
governed edition keeps each order in the goal's open run until earlier tasks
are reviewed or merged. There, every hand-in needs a review that accepts it
before you can merge it. Delivery still requires a passing final check on the
integration commit and your delivery command.

Codex task review uses your selected model when the active account offers it.
If the catalog no longer offers that model, Marshal selects one the account
lists. In the default edition's Auto mode, Marshal can try another eligible
provider when an independent reviewer rejects a model or is otherwise
unavailable. In the default edition's Manual mode a hand-in without a check
result, because it has no check or was built with `--skip-tests`, can still be
reviewed. The reviewer is told that no check was run. Manual reviews on one run share its configured concurrency.
Additional requests queue and start when a slot opens. Both Boards include
queued requests in the reviewing count. A Manual review request that cannot
start leaves the hand-in
and its reason on both Boards. The task card offers a switch to an enabled
review provider with room and, when eligible, a merge on your own checks.
A review that was running when Marshal closed is not a provider problem: after
the restart the task says "review stopped: Marshal was closed while it ran" and
offers the review again. Before that, the question on leaving the terminal names
what still runs, for example the review of order-1.
The chat receipt reports the blocker once known. For an older run paused on a failed review,
use **Accept without review** for the named task on the Web Board or type
`/marshal accept-unreviewed <task>` on the Terminal Board. This clears that
review pause and leaves the task ready to merge.

If you supply a goal to plan or architecture before saving one, the typed
command saves the goal and stops. Run the planning action again to start that
stage. The same function called from the Marshal chat saves the goal and runs.
A Terminal Board attached to `marshal serve` submits Manual goal intake,
planning, architecture and task commands to the authenticated host.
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

Once approved, eligible tasks run in parallel within the global and per-provider worker
[limits](configuration.md#concurrency). Dependencies and overlapping file scopes can make tasks wait. Tasks that edit the same file run one after another: Marshal holds the second task until the first has merged, then builds it on top of that work. In Manual you choose the order: the tasks of one run build at the same time, each in its own worktree and lane, up to your worker limits, even when their file lists overlap; no other task holds a merge back, not even one that is building. While a task builds, merging, dropping, reassigning or editing another task runs at once; a command that needs the building task itself says so and can be retried after the build finishes. A task merged later is merged three-way onto the current integration head: a file both changed is no reason to refuse while Git merges the two changes cleanly, and the merged result must then build in both editions (`go build ./...` and `go build -tags governed ./...`) before it merges, with one Activity line saying so. Only a real Git conflict, which names the conflicting files, or a merged result that fails a build sends it back for rework; a build that could not run (no Go tool, a module that could not be fetched, a timeout) also stops the merge, in its own words, and a head that does not build never lets a failing result through. A project without a `go.mod` has no edition build to run. In Auto, a worker slot is freed at hand-in, so an eligible queued task can start while the previous hand-in is being reviewed; worker caps still apply.

- **Git Worktree Isolation**: Each task executes in its own dedicated Git worktree on a unique task branch. This ensures agents never conflict or overwrite each other's work while running in parallel.
- **Scope Enforcement**: Workers are assigned specific files or directories and tasked with fulfilling the acceptance criteria.
- **Hand-in**: When the worker completes its code edits, it submits a hand-in containing commit digests, modified files, and initial check results.
- **Final hand-in claims**: The worker's final claims fit within **16 KiB (16,384 bytes) as JSON**, including pasted evidence such as terminal render rows. The worker brief asks for a trimmed report within this limit. Marshal returns an oversized submission for rework with the measured size and trim instruction. The terminal task card and Web Board evidence show the reason.
- **Task checks**: A task's check is one runnable shell command line, for example `python3 -B app.py | grep -qx 5`; when you describe a check in plain words, the Marshal writes the command form and keeps your words as the task's goal. Marshal itself runs the check when the task is handed in and again when you merge it, and says how it ended on the task card, in the built line and in the chat: **your check passed**; **check failed: `<first line>`**, which is never offered for merge (fix it with `/marshal build`, change the check with `/marshal edit <task> check ...`, or drop the task; a merge you still type runs the check again and is refused while it fails); or **check not run: `<reason>`**, such as no check set, checks skipped (`--skip-tests`), a check that timed out or printed too much, or a command in it that was not found. A check that did not run is not a pass, and the merge runs it again. In the default edition's Manual mode the card also says when such a hand-in can be merged as it is; with no check set, the merge has none to run. A merge refused for a failed check leaves the task as it was: a hand-in nobody reviewed is not marked as accepted, and `/marshal build` works on it.

---

## 3. Independent Review (Reviewing Phase)

In Auto, by default, every hand-in is reviewed by **another agent with a fresh context**. In Manual (default edition) a review runs only when you ask for one.

- **Review sessions**. Each review starts in a fresh session and never resumes the worker's session. With `review-provider any`, Marshal prefers a provider other than the one that built the task. The worker's provider can review in its own fresh session when every other eligible provider is unavailable, and Marshal records that fallback and its session.
- **Provider choice**. Set **Review provider** in Web Settings or run `/marshal settings review-provider <any|codex|claude|opencode|agy>`. A pin applies to the primary review and any required cross-review. Both select strong models on enabled, signed-in providers with room. When only one engine is available, both reviews can come from the same engine and model. Marshal says so with the review; each review still runs in a new session.
- **When the reviewer cannot run**. With `any`, Marshal skips providers with known availability problems when choosing the first reviewer. In default Auto mode, Marshal can move a failed turn to another eligible provider and records the move in Activity. If a required Auto cross-review cannot run, the pause explains how to continue. A requested Manual review records its wait on both Boards and leaves the provider switch to you. See [Hand-in review provider](configuration.md#hand-in-review-provider) and [Handling provider limits](providers.md#handling-provider-limits-and-failover).
- **Concurrency**. Hand-ins for different tasks can be reviewed at the same time, up to the run's worker cap. Marshal saves each verdict against its original hand-in and serializes merges. In Manual, request a review for each task you want reviewed. Owner notes, rebuild requests and new orders can still be saved while reviews run and applied at a safe point.
- **Criteria Verification**: The reviewer inspects the Git diff against the plan's acceptance criteria, checking code quality, missing edge cases, and adherence to project invariants.
- **Worker evidence**: The reviewer gets the final hand-in text and any pasted rows inline when they fit. A large hand-in has numbered, read-only pages attached to the review brief for the same attempt, which the reviewer can open with local file reads. The pages also make older hand-ins available and carry worker-reported command records that exceed the inline budget. Task and artifact MCP permissions are independent of these pages.
- **Rework Loop**: If the reviewer finds defects or unmet criteria, the task is marked `returned` (`r`) and sent back to the worker with specific review comments. If criteria are met, the task is marked `accepted`.
- **Return notice**. The return decision records one `review_returned` notice with the reviewer who called for changes and their reasons. Owner returns carry the owner's reason. Default-edition Manual advice also posts the notice and leaves the hand-in awaiting the owner's decision.

---

### When a task needs no changes

If the worker finds that the existing code meets the task's criteria, it hands
in the current result and explains why. Review checks that explanation against
the source at the recorded commit, each criterion, and any required checks.
If review accepts it, the task counts as integrated with an unchanged tree.
Auto can then proceed to the final check and ask for the owner's delivery decision.
An unchanged hand-in with no worker explanation is sent back automatically.

### When a plan check needs a fix

Before publishing a plan or amendment, Marshal runs each proposed check with
`sh` in a clean checkout of the base commit. A plain assertion failure is
expected when the task's change is missing. Shell parse and runtime errors,
unavailable commands (including exit 126 or 127), and Python syntax, name
or import errors require a correction before publication. This includes
shell errors inside command substitutions even when the outer assertion
exits with status 1. Reviewers can flag a wrong expected result when they
review the hand-in against the approved check.

During an automatic run, either reviewer can flag a defective approved check
in a return or escalation. Both Boards show **Plan check fix** and the
reviewers' reasons. The planner revises the check while keeping the worker's
hand-in and rework count. Review and approve the revised plan, then continue
with that plan. Marshal re-runs the approved checks on the same submitted
commit before reviewing it again.

### When a task reaches its rework limit

The paused card offers **Drop task** on the Web Board. In the terminal Board,
open the paused card and press `k`, then confirm with Enter. You can also use
`/marshal cancel <task>`. Dropping keeps the task's branch and holds the run
for review. Approve a revised plan that removes or replaces the task and
updates its dependencies before continuing. The card still offers the
existing recovery choices for that pause.

## 4. Final Independent Check

After the tasks are integrated, Marshal checks the integrated commit:

- **Final check**. By default, a fresh model session evaluates the integrated result and reruns its checks. An approved checks-only plan in the default edition reruns the approved checks on the integrated commit.
- **A fresh session, not necessarily another provider**: The checker runs in a new agent session with no shared conversation and no worker's session resumed. Marshal prefers a provider that did none of the run's tasks; when none can take the role, a provider that did tasks checks them in a fresh session, and the evidence records that session and the fallback. A checker that reuses a worker's session is refused.
- **Worker effort**. When you name one effort for the run's workers, the final check compares it with the startup settings recorded in integrated tasks' hand-ins. The model verifier can cite these settings for both native and governed workers. A recorded mismatch blocks the final check. Missing settings, such as a provider's implicit default or an older hand-in, remain unknown. Open task details in either Board to see **Worker start effort** when it was recorded.
- **Which provider checks**: Any provider can check when it is switched on, installed, can reach its tools and has room in its limit. Marshal prefers a provider other than the one that built the work. To choose the provider yourself for upcoming runs, use `/marshal settings final-provider <any|codex|claude|opencode|agy>`. When the final check uses a model, it runs in a fresh session.
- **When the checker cannot run**: If the final checker is out of credits, over its limit or refused by its CLI, Marshal moves the check to another qualified provider and records the move in Activity. If none is left, the run pauses with your merged work on the integration branch. Sign in to or enable another provider, or name one with `/marshal settings final-provider`, then press `y`; or end the run without delivering with `/marshal close`.
- **Continuing a paused final check**. The check uses the Goal revision in the approved plan. Later edits to the Marshal's Goal text and Git identity settings in `.git/config` do not count as source changes. If the integrated checkout changes, the paused card on Web Home and the terminal Board names the changed files or the Git HEAD that moved.
- **What is recorded**: For a model check, Marshal records the provider and model that checked the commit. It takes the model's name from the provider's own records of the session, never from what was asked for or from what the model says about itself. If those records are missing or disagree, the check is not recorded.
- **Objective Proof**: Completion is based on real execution status, process exit codes, and test outputs, not on model self-assertions.

---

## 5. Delivery to Your Branch

While the final check runs, both Boards show **FINAL CHECK** and keep the
Deliver card hidden. When the final check confirms that all tests and criteria
pass, default Auto shows **READY TO DELIVER** and waits on a
`Deliver to <branch>` card under **From you** on Home. Select
**Deliver** on the Web or press `Enter` in the terminal (`y` asks first, then `Enter`). To set the
card aside while the verified work waits, choose **Not now** or press `n`.
Once the other cards are cleared, **Show delivery actions** brings it back.

On delivery:

1. **Delivery**: Marshal moves the project's target branch to the checked integration commit. The setup screen names the target branch.
2. **Records**: The run's figures, the record of the final check and the task history are saved in `.marshal/state.db`.
3. **Close**: The run closes, and the chat receives `[Marshal] The run closed: …`, which names the branch.

Task changes follow an enforced transition table: invalid moves are refused,
including attempts to skip review or reopen terminal work without an authorized
plan amendment. Interrupted merges and closes recover from durable evidence;
a changed target or incomplete checkout is checked before recovery continues.
In default Auto, delivery requires your architecture acceptance, a passing
final check and your Deliver. The Web Board shows architecture findings from staged merges,
and delivery checks conformance on the integrated change.

## Architecture lifecycle

The project has one living architecture. For its baseline, the Marshal maps the whole project into top-level areas or planes, with nested sub-blocks for components that have internal structure. All baseline parts appear as new. Each later goal proposes the next revision, keeps existing component IDs, records removals, and ties requirements to components.

The Marshal drafts each active dependency with what flows, the transport or call mechanism, and the source's read, write, or execute access to the target. When the code or confirmed design specifies a lifecycle, the Marshal drafts its steps or states and transitions. Select the owning component in the browser review to inspect the declaration and its source. After acceptance, those declarations populate the [Architecture workspace](architecture-workspace.md) Logic and Hybrid views.

Drafts opened from the Web Board's **Architecture** page also show nested parts, connection details, and sourced lifecycles. The governed edition uses the same review page.

In the default edition, the Marshal reads the accepted architecture with its own tool (`marshal_project_contract_read`) before it drafts the next revision. It reads a large architecture in several pieces. You do nothing for this.

From the terminal Board, search **Ctrl+K** for **open the architecture summary or browser review**, or type `/marshal architecture` to open the Web Board's **Architecture** page. Choose **Decide the waiting card** from **Ctrl+K** to show a waiting card. Inside the terminal Architecture view, `o` opens the review. If a goal is finished, `/marshal architecture` opens the accepted map. The review header shows `rev N → N+1 · proposed` while waiting and `rev N · current` after acceptance.

Thin grey borders and edges show current parts. Bold blue solid borders and edges show additions, with a “new” tag on parts. Changed parts have a solid amber outline and a “changed” tag; changed connections have an amber highlight. Open a part or connection to see its before and after fields. Removed parts are faded and struck through. Use **Only this goal’s changes** to focus on the proposal while keeping connected existing parts as context.

The wheel scrolls the drawing, Shift+wheel scrolls it sideways, and Ctrl or ⌘+wheel (or a pinch) zooms about the pointer between 25% and 400%; **Fit** may go lower so that a large drawing fits. Drag to pan. The −, +, **Fit** and **100%** buttons do the same, and so do the keys: arrows pan, `+` and `-` zoom, `0` fits, `1` is 100%. Click a part that has something inside (it shows "N parts inside", or, with **Advanced view** on, any part, whose inside is then derived from its code) to open it: the drawing zooms into it, the breadcrumb and the page address follow, and that part's panel (description, covers, incoming and outgoing links) stays open beside its inside. The pointer turns into a zoom-in cursor and the tooltip says "Click to open" on such parts. Click a part with nothing inside to focus it: it and its neighbours stay bright and its panel opens. With the keyboard, `Enter` opens a part and `Space` focuses it; `Backspace`, the breadcrumb or the browser's Back button return. A drag that pans never opens a part, and **Select area** and the pencil work as before.

To ask the Marshal about something, use the pencil, Shift-click (or Alt-click) a part or connection, or **Select area**. This works on every level, including the levels derived from code in Advanced view: packages, files, and the connections between them. For one file you can also name a declaration (`Runtime.Open`). The request then carries the exact place, by breadcrumb, kind and repository path, and is marked "derived from code, not reviewed". The server checks that every path is one drawn on that level, inside the project and not a symbolic link. A request about derived code never changes the architecture and never affects **Accept**: the Marshal only answers it. Open requests show as a dot on the element, and **History** lists every request with its path.

Comment on the drawing, choose builders if available, and select **Accept architecture** when ready. In default Auto, retry delivery after accepting an architecture revision that resolves a delivery stop. In Manual, accepting records the architecture for your next order. **History** lists revisions with their date, goal, run, and who accepted them. Select a revision to inspect its drawing and changes against the preceding revision; return to the latest architecture to comment or accept. A revision waiting for your Accept is listed as "rev N · proposed, waiting for your Accept"; "No revisions recorded yet." appears only when nothing is proposed or accepted. **Full screen** (or the `f` key) makes the map, its toolbar, the part panel and **Accept architecture** fill the whole browser window, over the Web Board's sidebar and header (and its bottom bar on a phone); a small drawing is scaled up to a readable size and centred. Your zoom, selection, open panel and unsent comment are kept. In the Web Board, **Exit full screen** stays above the review toolbar even when it wraps. Press `f` again or press `Esc` with no part focused to leave full screen. **Full screen** also works when the review is opened on its own.

After a run, components whose paths were changed can show **built**. A failed conformance check marks them **differs from the architecture**, so you can see where the implementation needs attention. These marks appear when the run supplies conformance results.

In default Auto, a worker gets applicable accepted architecture context when it exists. A task can start from the confirmed goal while the first architecture is pending. The runtime checks hand-ins and staged merges, and reviewers record architecture discrepancies as findings. Task checks and review still decide whether the task meets the approved plan.

The Web Board’s **Architecture** page shows findings for the integrated code. A generated revision can add missing owners and let you review newly used dependencies. **Accept architecture** applies the exact revision you reviewed. Retry delivery from Home after acceptance. Delivery checks the change from the approved base to the integrated commit against the current accepted architecture, and stops before moving the target branch if enforced conformance fails. The governed edition does not store an accepted project contract in this form.

A file that several parts name belongs to each of them: a link to any one of them allows the use. A return names the file, the use and the missing link. 0.4.12 read such a file as belonging to one part only and could return a finished task for its test; that is fixed in 0.4.13 (see [Troubleshooting](troubleshooting.md#known-issues-in-0412)).
