# Getting Started

This guide walks you through your first project with Marshal: from a fresh Git repository to merged code. Sections 1 to 3 are the same for everyone. Then you choose a work mode: sections 4 to 9 follow an **Auto** run, and [Working in Manual](#working-in-manual) follows **Manual** from zero.

> [!WARNING]
> **Host Execution Notice**: In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement. A worker has its own copy of the code (a Git worktree), but it runs as you and can read and change other files on this computer. In default Auto, Marshal approves the imported plan and starts work. If the plan reduces guarantees, Marshal asks you to confirm first. Delivery requires your architecture acceptance and a passing final check. Press `Ctrl+X` or `Shift+X` twice on the Board to use **Stop**.

---

## 1. Prepare your Project

Before the first run, install and sign in to at least one coding CLI that can be the Marshal: Claude Code (`claude`), Codex (`codex`) or Antigravity (`agy`). OpenCode can do worker tasks. Marshal does not install them. With none installed, a project you have just set up opens in the Console: [one card](console.md#first-use-a-missing-program) names each missing CLI with its install command or link (for example `npm i -g @openai/codex` for Codex). Install one, then press `Tab` and `1` to check again. On later starts, and always in the governed edition, a screen lists them and waits: press `r` to check again, Enter to go on without one, or `q` to quit. You also need Git (see [Installation](installation.md)).

Marshal works inside any standard Git repository. Navigate to an existing project or create a fresh one:

```bash
mkdir my-project
cd my-project
git init
git commit --allow-empty -m "Initial commit"
```

A Git repository must have at least one commit so Marshal can establish a clean baseline for worker branches and merges.

Opening `marshal` in a Git repository that is not set up first shows what setup will do and asks "Set up Marshal here? [y/N]". It shows: the files it commits as `Initialize MARSHAL project` and on which branch, the commit workers start from, how many uncommitted files they will not see, that workers run as you using their provider's sandbox settings, and your telemetry options. After you accept project setup, Marshal asks "Enable anonymous telemetry? [y/N]" if telemetry is available. Only an affirmative answer registers the installation. No or an unanswered prompt leaves it off. Answer `n` to the first question and nothing is changed; run `marshal` again or `marshal init` when you are ready. With no terminal to ask on, opening stops with that explanation; run `marshal init` or set `MARSHAL_ACCEPT_SETUP=1` to accept. Marshal always opens. In a folder that is not a Git project, the Board opens with a notice and nothing in the folder is read, created or committed; chat and `/marshal` commands answer that they need a Git project. Run `git init` and make a first commit, or run `marshal init`, which creates a project repository for that folder and leaves files that look like secrets untracked. In a Git project whose size check does not finish at launch, the Board opens with a notice and the check runs again when Marshal needs the project files. Marshal will not use your home folder or `/` itself as a project.

---

## 2. Open the Board and set up the project

From your project root, open Marshal:

```bash
marshal
```

On first open, Marshal asks before it sets up the project (see above). You can also run `marshal init` yourself as an optional explicit setup command. Setup:
- Creates the local state directory at `.marshal/`, where runtime databases and task logs reside.
- Writes initial project configuration files: `CAPABILITIES.yaml`, `PACK-VERSION.yaml`, and `RUNTIME-VERSION.yaml`.
- Configures Git to ignore the `.marshal/` runtime state using `.git/info/exclude`, leaving your personal `.gitignore` clean and untouched.
- Commits initial configuration defaults to Git.

Keep `.marshal/` and the former `.marshal-extreme/` directory local. Marshal refuses to open or initialize a project if Git tracks any files in either runtime directory in the index or the current commit. If runtime files were committed, remove them from Git and open a clean checkout of the corrected commit. Marshal also requires a real `.git` directory or a regular Git metadata pointer file, as used by linked worktrees.

`marshal doctor` checks a project that is already set up. Run it after this first open. Before it, it prints `Verdict: NOT SET UP` (exit code 2, as for every verdict other than PASS) with "Marshal isn't set up in this project yet. Run marshal here and it sets the project up."; that is expected, not a fault.

---

Opening Marshal does not read, hash or index your project's files, however large the folder is. The project index and the file digests are built only when a function needs them: drafting or checking the architecture, the planner's project-context read for a goal, a knowledge or search query, and delivery verification. While the index is built, the Board shows its progress (for example `Indexing this project: 1,240 of 5,800 files`) and stays usable. Marshal never sizes or reads a Git project at launch, and a folder that is not a Git project opens a folder Board with no scan.

Marshal opens in your terminal. After the first-run screen it shows [the Console](console.md): the conversation with the Marshal, one card for what waits on you, and a status line. The cursor is in the line to the Marshal (**TYPE**), so you can write at once. Where this guide names a single key, such as `w` or `y`, press `Tab` first to go to **KEYS**. `/view board` shows **the Board**, whose screens this guide also shows, and `/view console` returns. The **Web Board** (the full interface) starts with it, but no browser tab opens by itself: press `w` to open it. On a computer with no display, `w` or `/marshal web` offers to copy a private link. To open the Board in another browser, `/marshal web copy` copies a fresh one-use link to the clipboard (with `pbcopy` on macOS).

## 3. The first-run screen and readiness

The first time a project opens, one screen holds everything Marshal needs from you, on the terminal Board and on the Web Board alike. It has only two parts:

- **Each provider's sign-in state**, and how to sign in or install when it needs that:

  ```text
   claude      signed in
   codex       not signed in · run codex login in a terminal
   agy         not installed · see its own install page
  ```

- **Auto or Manual**, asked once per project, at project start; Auto is locked in 1.1.0 (see [Choose Auto or Manual](#choose-auto-or-manual)).

**Who is your Marshal.** An engine is ready when it is installed, switched on in the project's settings, signed in and not out of limit. When several are ready, the terminal Console asks which one is your Marshal; press its number, then `Enter`. When exactly one is ready, Marshal takes it, says so in one sentence and names the engines it left out and why. While none is known to be ready, the Console asks too. The engine you chose earlier stays while it can work. When it cannot and another one is ready, the Console says why and asks who goes on; Marshal does not switch by itself. Claude Code plans on `opus` and Codex on `gpt-6.2-sol` when your installed CLI offers them, unless you chose a model. If no provider can plan, the screen shows only the provider rows: sign in or install, press `r` to check again, `Enter` to go on to the Board without a Marshal chat, or `q` to quit.

**Changing the Marshal later.** Claude Code, Codex or Antigravity can be the Marshal; in the governed edition Antigravity's chat does not start yet ([details](providers.md#choosing-the-marshal)). The first-run screen does not show this; it is always available afterwards.

- Provider: choose **Change the Marshal** from **Ctrl+K**, move to a row, and press `Enter` a moment later (`Esc` keeps the current one). `/marshal model <provider>` does the same. When you switch back to a provider, its chat continues its earlier conversation.
- Model: `/model select claude <model>`, `/model select codex <model>` or `/model select opencode <provider/model>`. `/model show` shows the choices and `/opencode models` lists what your OpenCode offers. The Marshal chat runs the chosen model from its next start. Details: [Providers](providers.md#model-selection-and-configuration).

The Board shows `CHECKING` until the first probe finishes. It shows `READY` only
when readiness checks pass; otherwise it names the blocker. The Board's home screen, when ready, looks like this
(in Auto, when it is open; in Manual the first line says `Manual`):

```text
 MARSHAL · my-project · Auto                                    ○ READY · inbox 0 · 5h 80% · weekly 60% · 18:22
 ──────────────────────────────────────────────────────────────────────────────────────────────────────────

 Now        waiting for a goal

 From you   nothing

                         ⏎ chat   w web   s say   q quit                                              ^K more
```

Press `w` to open the Web Board in your browser. Once you
give a goal, *From you* also names what you will be asked next, for example
`nothing · next ask: architecture review`. `Ctrl+K` opens the palette with everything
else (the Run, Inbox and Readiness pages, the views, the architecture).

The readiness checklist (the Marshal's provider, the workers, the platform, the repository, the browser) is on the Readiness page (**Ctrl+K**, then `readiness`) and on the Web Board. If something needs you there:

- **A provider that is not signed in**: *From you* names it, and `g` runs its own sign-in program in this terminal; the Board comes back when it ends. Or run `marshal claude login` (or `codex`, `agy`, `opencode`) in another terminal.
- **A provider that is not checked yet**: nothing to do. MARSHAL checks a provider by itself, with one model call, the first time a plan routes work to it, and writes one line in Activity with the result. If the check fails, only the task that needed that provider stops, with a *From you* card that names the cause; sign in to the provider and retry the task, and it is checked again. To check one now, type `/provider check <name>`.
- **Repo** with changes: workers start from the last commit, so commit what they should see.

Anonymous usage counts (telemetry) are off unless you turn them on: by answering `y` to "Enable anonymous telemetry? [y/N]" during setup, or with `marshal telemetry enable`. If they are on and Marshal has not told you yet, *From you* says so: press `y`, then `Enter` a moment later, to keep them on, or `t` to turn them off. `marshal telemetry disable` turns them off at any time. [Exactly what is sent →](telemetry.md)

At least one provider has to be ready. Reviews prefer another available provider;
otherwise they use a fresh session of the same provider. Unknown capacity or tool
access does not count as ready.

### Choose Auto or Manual

A new project asks once how Marshal runs your goals. Home shows a
`[m/M] Manual · ⊘ Auto · Soon` prompt, and the header says
"choose mode" until you pick. Press `m` or `M` for Manual, or use the
Manual button on the Web Board's Home. Auto is locked in 1.1.0: choosing it changes
nothing and answers with one sentence. The first press of `m` sets the mode, even while the first-run sign-in
screen is open. The header then shows `Manual`, and the Marshal chat
starts by itself, briefed for that mode.

- **Auto** runs every stage for you: requirements, architecture, tasks, build,
  review, merge, final check and close. You accept the architecture and, in the
  default edition, confirm the plan if prompted about reduced guarantees.
  Sections 4 to 9 below follow an Auto run.
  **Auto is locked in 1.1.0 and comes back soon**: until then these sections
  describe what it will do, and you start with
  [Working in Manual](#working-in-manual).
- **Manual**: nothing starts on its own and nothing is forced. In the default
  edition the Marshal chat is as free as plain Claude Code or Codex. See
  [Working in Manual](#working-in-manual).

A project that already has saved settings, goals or runs is not asked. One that
was in Auto opens in Manual; see
[Upgrading to 1.1.0](upgrading.md#upgrading-to-110).

In the Console, press `Tab` before `m`: the line above the prompt says so.

**Keys on the Board are single presses.** Every letter on the Board is a key. If
you type a sentence while the Board has the keyboard, nothing stops, quits or
switches: the text is dropped and the footer says "Typing does nothing on the
Board, and nothing was done: s opens the line to the Marshal, then type." To
write to the Marshal, press `s` first, or work in the chat (`Enter` or `F11`).

---

## 4. Say the goal

To start work, describe what you want built:

- **In the Console**: type it in the message line and press `Enter`.
- **From the Board**: press `s`. The composer opens at the bottom of the Board (`to the Marshal › …`). Type your goal and press `Enter`.
- **In the chat**: press `Enter` (or `F11`) to open the Marshal chat beside the Board. Type your goal there. Marshal draws the chat itself: your messages and the Marshal's replies, on the left of the Board. `F11`, `Alt+→` or a click on the Board brings the keyboard back to it.

The chat opens empty and waits for your first message. Internal memory requests stay out of the conversation, and ordinary chat is excluded from memory suggestions.

Example goal:
> "Add a health check HTTP endpoint at /healthz that returns JSON with status ok and current server uptime. Include unit tests."

The top line changes to `PLANNING` and *Now* says what the Marshal is doing. The Web Board shows the plan stages, the **Marshal steps** read from its tool calls, the requests the Board sent the Marshal, and the state of the Marshal chat. When the Marshal asks you something in its chat, *From you* says so: `Enter` opens the chat.

---

## 5. Confirm the requirements and accept the architecture

The Marshal reads your repository, asks questions only where the answer changes the plan, and fills a **requirements card** on the Web Board. Confirm all answers there (**Confirm all**), or press `y` on the Board: one press confirms them all (on the open card, `Enter` does the same). To change an answer, type a correction: **Type a correction** on the Web Board, or `s` on the Board. The *From you* line shows both keys: `requirements … — y confirms all · s types a correction`. Typing `confirm all` in the Marshal chat confirms the same card: the Board closes it and does not ask again.

Then it drafts the architecture. The Board shows **Accept architecture** when the proposal is ready. You choose when to open the Web Board.

In the default edition, you can also choose `architecture` from **Ctrl+K** with the Marshal chat
running to draft the structure of a project that already has source,
when no architecture is accepted or waiting. You can accept the
structure as shown or have the Marshal name and describe the parts.

1. Choose `architecture` from **Ctrl+K** on the terminal Board or choose **Open in browser** on the Web Board's architecture card. Both take you to **Architecture** in the Web Board.
2. Review the drawing, leave any comments and select **Accept architecture** there.

Only you can accept. **In default Auto, delivery requires your architecture acceptance and your Deliver.** The Marshal can draft the plan and start workers while you review the architecture. To ask for changes, comment in the browser, or tell the Marshal (`s`) what to change.

After the final check passes, the run waits on one `Deliver to <branch>` card. Select **Deliver** on Web Home, including when using `marshal serve` without a terminal Board, or press `Enter` on the terminal card (`y` asks first, and `Enter` a moment later delivers).

**No browser here (SSH, a server without a display):** Choose **Decide the waiting card** from **Ctrl+K**, then press Enter on the architecture card to open its one-use Web Board link. Use `/marshal web copy` to copy a private link. Over SSH, forward the Web Board port before opening the link, as described in [Troubleshooting](troubleshooting.md).

In default Auto, architecture findings appear on the Web Board as work is integrated. If delivery stops on a missing owner or dependency, open **Architecture**, review the generated revision for the integrated code, and accept it. Then retry delivery from Home. [Reviewing a generated revision](architecture-workspace.md#marshal-writes-the-next-revision-from-the-code)

---

## 6. The Marshal plans and approves the plan

Next, the Marshal decomposes the architecture into discrete, small tasks. Each task defines:
- Assigned worker model (e.g. Codex, Claude, OpenCode, Antigravity).
- Scope of files to create or modify.
- Concrete check criteria (e.g. `go test -v ./...` or `npm test`).

In default Auto, Marshal approves the imported plan and starts workers. If the plan reduces guarantees, it asks you once before approving. In the governed edition, you approve the plan. Choose **Plan** from **Ctrl+K** to read the plan once the run exists. Use **Stop** from the Board with `Ctrl+X` or `Shift+X` twice or from the Web Board toolbar.

---

## 7. Watch the lanes

Once the plan is approved the top line says `RUNNING`, *Now* counts the tasks running, queued and done, and the Web Board shows the run: the plan, one lane per worker from its heartbeats, every task with its writer, reviewer and state, the Marshal and each provider's limit, the inbox and the activity.

What happens on its own:

1. **Dispatch**: eligible tasks start in parallel within the global and per-provider worker caps. Each task runs in its own Git worktree.
2. **Execution**: the worker implements the changes and hands them in.
3. **Review**: for every plan, another agent with a fresh context (a different provider when one is available) checks the diff against the task's criteria. If it finds problems, the task goes back for rework.
4. **Final check**. The checks run again on the integrated commit. By default, a fresh model session evaluates the result. Any provider that is switched on, installed, can reach its tools and has room in its limit can do it, and Marshal records which model checked which commit. To choose the provider yourself, use `/marshal settings final-provider <any|codex|claude|opencode|agy>`. If no provider can do the check, the run pauses and says why until one becomes available.

To look closer, choose **Run** from **Ctrl+K** or open the Web Board (`w`). If a task gets stuck, *From you* names it: `y`, then `Enter` a moment later, retries it in a fresh session (the Web Board's **Retry** does the same). `/task-model T03` changes the model a task runs on. **Stop** pauses running work and keeps worktrees, branches and hand-ins. When you are ready to resume, choose **Ctrl+K**, then **Continue**, or click **Continue** on the Web Board.

In Auto, the architecture check can return a task to its worker. The reason names the file, the use and the link the architecture does not have.

---

## 8. When work pauses: the recovery card

If workers stop (a provider hits its limit, is not signed in, a lane was interrupted, an operation timed out), the top line says `PAUSED` and *From you* says what to do, with its key:

```text
 From you:  run paused: agy Gemini 5h limit — y move T06 and T09 to claude
```

- Press `y` and then `Enter` a moment later to take the recovery action shown on the paused card. The same keys work on Web Home, where you can also click the named button.
- When a Manual worker finished but MARSHAL could not record its work, fix the reported cause and choose **Retry the task** on the card. The retry tries to record the kept work for review.
- On the Web Board's paused card, **Wait until …** waits for the limit reset and **Raw error** shows the recorded error. The toolbar offers **Stop** and **Continue**.
- In the terminal, choose **Decide the waiting card** from **Ctrl+K** to open the paused card: `y`, then `Enter` a moment later, takes the recovery action on that card; `w`, then `Enter` a moment later, waits for the reset; `d` shows the raw error; and `x`, then `Enter` a moment later, confirms **Stop**.

---

## 9. The result on your branch

When all tasks pass review and the final check:
- Marshal merges the task branches into your project's branch: the one Marshal was set up on (the setup screen named it), often `main`.
- The top line says `DONE`.
- The chat receives a `[Marshal] The run closed: …` message that names the branch.
- You can review the completed commits with standard Git commands (`git log`, `git diff HEAD~1`).
- Press `q` or type `/quit` to leave the Board. Both ask for confirmation, `Enter` leaves, and work keeps running. Use **Stop** to stop work and **Continue** to resume it.

All keys and screens: [The Board and keys](board-and-keys.md).

## Working in Manual

In Manual, nothing starts on its own and nothing is forced: no architecture,
review, merge, push or close happens unless you ask for it. This section is for
the default edition and starts from zero. The governed edition is described at
the end.

### 1. Start and choose Manual

```bash
cd my-project
marshal
```

Answer the setup question (section 3; Marshal chooses who plans by itself), then press
`m` or `M`. The header shows `Manual`, and the Marshal chat starts, briefed for
Manual. Press `Enter` (or `F11`) to open it: it opens on the left
of the Board. `F11`, or a click, switches between the chat and the Board. The
chat opens empty and waits for your first message.

### 2. Give a plain order

Type in the chat, in plain words, in any language:

> add a div function to calc.py and run the tests

The Marshal uses the tools your provider allows in the project folder. If a
tool is unavailable or denied, the chat tells you which tool was blocked.
A permission question from Claude Code comes to the Board under **From you**,
in the terminal and on the Web Board. Codex works within its sandbox settings;
your own Codex approval setting decides whether it asks for what they do not
allow, and its questions come to the same places. A plain order leaves
you in the chat. Ask for a worker when you want one to take over.

When you submit a comment from the review in the Web Board's **Architecture**
section, Marshal sends your words to the Marshal chat.

### 3. Ask for a worker

When you want the work done in a separate copy of the project, by another
agent, ask for a worker:

> have a worker add a --json flag to the export command

The Marshal writes one task from your order. Only what to do is required; a
missing title, criterion, file list or check is filled in. The order becomes
a task named `order-1` in the run for your goal, and a worker starts on it at
once in its own Git worktree. Ask again and `order-2` joins the same run and
builds side by side: orders do not wait for each other.

An order may be long: up to 24,000 bytes of your text, with line breaks and
file:line details, reaches the task whole. A longer one is refused with the
limit named, and nothing is sent. On the Board, open **Ctrl+K** and search for
**Inspect task** and its ID. The card shows the instructions and acceptance
criteria the worker got, where its work is and the last review.

Press `F11` to go to the Board, then choose **Run** from **Ctrl+K** to see one
row per worker. No provider check runs before the build. If a build cannot
start, the chat's answer and the Board's *From you* line say why and what fixes it.

### 4. Merge the order

When the worker has handed in, the top line says `YOUR TURN`. *From you* says
"order-1 is built: merge it to put it on your branch (a review first is
optional)" and names the key: `y merge order-1`. While other tasks of the run
are open, it says "merge it into the run's integration branch" instead. The
Board cuts a long line with `…`.

Do one of these:

- In the chat, say `merge order-1`.
- On the Board, press `y`. The footer asks: "Wait a moment, then ⏎ to merge
  order-1". Nothing is merged until you press `Enter` a moment later.
- Type `/marshal merge order-1` on the Board.

A merge puts the order's work on your branch as it is now, even if you
committed in the meantime, when it is the last open task of the run. While other
orders of the run are still open, the merge lands on the run's integration
branch and the reply says so; the run is delivered to your branch when its last
task merges. If your branch changed the same files, the merge
stops, says so and changes nothing; sort that out and merge again. Nothing is
pushed. A review first is optional: say `review order-1`. If Marshal cannot
complete the review, it tells you it skipped the review and you can still
merge the hand-in. If the review advises changes, the hand-in stays ready to merge. Ask for
another build to apply the advice. If Marshal refuses the rebuild, the
previous hand-in stays ready to merge.

You can mix the chat and the Board freely. Every command you give on the
Board, with its answer, and every change of a task's state (built, accepted
or returned by review, merged, dropped, stopped) is written to a feed for the
chat: one line each. Nothing is typed into the chat for you; the Marshal
reads the feed when you ask it how things stand, through its `marshal_status`
tool, which also returns the current state of every task. A long backlog
arrives as its last 20 lines and a count of the earlier ones.

### 5. Ask for one function at a time

You can also ask for any single Marshal function, in the chat or as a command.
No earlier stage is needed.

| You say in the chat | Command on the Board |
|---|---|
| "requirements and design" | `/marshal plan` |
| "make the architecture" | `/marshal architecture` |
| "make tasks" | `/marshal tasks` |
| "build order-1" | `/marshal build <task>` |
| "review order-1" | `/marshal review <task>` |
| "merge order-1" | `/marshal merge <task>` |
| "drop order-1" | `/marshal drop <task>` |
| "let order-1 also change a_test.go" | `/marshal files <task> <file>...` |
| "order-1's criteria are: ..." | `/marshal criteria <task> <c1; c2>` |
| "note for order-1: ..." | `/marshal note <task> <text>` |
| "order-2 does not need order-1" | `/marshal after <task> <task>...\|none` |
| Stop running work | `/stop` |
| Continue stopped work | `continue` |
| "final check" | `/marshal check` |
| "deliver" | `/marshal close` |

A new task list (`/marshal tasks`, or "re-make the tasks" in the chat) never
drops a task by itself: tasks that were never built and are not in the new list
stay queued, and Marshal names them so you can remove one with
`/marshal drop <task>`.

In the default edition, you can drop a task in Auto or Manual. Type
"drop order-1" in chat, run `/marshal drop <task>` (or `/marshal cancel <task>`),
or use **Drop task** on the task card. Only your order drops a task, and an
unmerged task's work stays on its branch. Dropped tasks no longer hold up
dependent work, integration or delivery. Auto still waits for you to confirm
**Deliver** after the final check. In Manual, use `/marshal close` to deliver
after the remaining tasks are merged.

You can change a task's contract at any time before it is merged:
`/marshal files <task> <file>...` lets it change more files (`-file` removes
one), `/marshal criteria <task> <c1; c2>` replaces its acceptance criteria and
`/marshal note <task> <text>` adds to its instructions, and
`/marshal after <task> <task>...` sets the tasks it waits for (`none`: it waits
for no task, so you can build it now). The task's worker brief
and the check of its hand-in both read the changed task, so the next build is
told and checked against the same thing. A `/marshal return` whose reason names
project files (for example "you may edit pkg/a_test.go") lets the task change
those files too, and the reply names exactly which (`/marshal files <task> -file`
takes one back). A file named after "do not touch", "leave … alone", "without
changing" or "not" is not added, and neither are CI, agent-instruction or policy
files, `.git/`, `.marshal/` or anything outside the project. A hand-in that changed a file outside the
task is not kept: the reply and Activity say which file, where the worker's
commit is (its branch and worktree) and how to widen the task.

In the default edition a worker may run the task's checks and the project's
ordinary build and test commands itself (`go test`, `npm test`, `pytest`,
`cargo test`, `make` and the like). For compound checks the worker brief gives
one script command when available. Use `worker-allow-commands` for additional
command prefixes and `worker-read-dirs` for shared read-only folders in the
next Auto or Manual build. See [What workers may run and read](providers.md#what-workers-may-run-and-read).
A command its CLI refused appears at once in
Activity and on the task row, for example "worker could not run: go test ./...
(permission)". A hand-in with no changes, or whose check the worker never ran,
says so on the row.

Asking for tasks only plans them: nothing is built until you ask for a build.
An architecture you order in the chat gets an **Accept architecture** card on
the Board. Press **Ctrl+K**, then `architecture`, to open the Web Board at **Architecture** and accept the
proposal there. In Manual, accepting records the architecture for your next
order.

Manual build, review, merge, final check and delivery attempts show their
status and deadline in Run → Activity. Use **Stop** on the Board or on the Web
Board toolbar.

`/marshal return <task> <reason>` sends a hand-in back to its worker with your
reason (also in the action palette on the terminal Board); the reason carries
into the rework. On a paused run, `/marshal close` closes the run without
delivering: the merged work stays on the run's integration branch. If nothing
was merged, the reply says so and names where unfinished work is.

See [Manual planning](how-it-works.md#manual-planning) for Manual commands.

### 6. Quit and come back

Type `/quit`, or press `q` on the Board, then `Enter` a moment later. The question names the work that keeps running. It also warns when you typed a message and did not send it.

- `Enter` leaves: only this terminal closes. The Marshal, its chat and every
  worker keep running, and the terminal's last line says that nothing was
  stopped.
- `Esc` stays.

To come back, run `marshal` in the project folder again. You are back on the
same Board and chat. After a restart, Marshal opens the project
again: an order that was built still waits for your merge, and the chat
continues its saved conversation when the provider kept one.

### The governed edition

The governed edition (`-tags governed`) keeps the Marshal chat confined and
has no chat functions (a Claude Marshal asks you before each tool it uses, and
changes a project file when you allow it): the Marshal tells you which command to type
(`Build make-greeting.`, typed on the Board with `s`, starts that build
as the command does), each order
stays in the goal's open run, and review and a passing final check stay
required before delivery.

## Where checks run

Each check starts in a clean, temporary checkout of the hand-in. At merge,
Marshal checks the candidate with the work merged so far. The checkout is
removed after the command exits.

In the default edition, Marshal looks beside each tracked lockfile, including
those in subfolders. It can reuse `node_modules` for `package-lock.json`,
`npm-shrinkwrap.json`, `pnpm-lock.yaml`, `yarn.lock` or `bun.lockb`, and
`vendor` for `composer.lock`. The folder must be absent and ignored by Git
in the clean checkout. Marshal tries the task worktree first, then the main
checkout. The lockfile in the same location must match byte for byte.

A `[marshal] reused` line tells you which folder was cloned. Copy-on-write
keeps changes to the clone separate from the original. Remove or rename the
installed folder in each source to stop reuse. Governed checks keep their
sandbox.

For example, `cd frontend && npx vitest run` can use an existing installation.
Include an install step such as `cd frontend && npm ci && npx vitest run`
when the lockfile is new or changed, no matching installation exists, or the
filesystem cannot clone the folder. Marshal never installs dependencies for you.

## Running without a terminal attached

`marshal` starts the project's Marshal in the background and opens in your terminal. Closing the terminal window stops nothing, and running `marshal` again, in any terminal, returns to the same Board, chat and workers. Press `q` or type `/quit` to open the leave confirmation. **Stop** stops work and keeps its worktrees, branches and hand-ins. **Continue** resumes work stopped this way.

The background Marshal ends by itself about five minutes after its work is done, nothing waits for your answer, and every window and browser tab of the project is closed. `marshal serve` starts one that stays until you stop it, also on a computer where you open no Board at all. Run `marshal` in another terminal to open a Board on it; closing that Board leaves it running, and Board decisions continue. The Marshal's conversation belongs to the host: the terminal and the Web Board show the same one, it goes on when you close the terminal, and it is opened again when the host restarts. Commands and orders work in an attached terminal, and it shows every card the Web Board shows. If the host does not answer, the terminal says that it is not known whether the command was done. On a hot computer the host starts fewer workers for Auto runs (half, never below 2) until it cools, also with no terminal open. `marshal board` prints a private one-use link without opening a browser, and `marshal board --open` opens the Board. With `--json`, read the `URL` field. Keep this output out of logs. Stop the host with `Ctrl-C` in its terminal.

Board buttons and one-use Board links under `marshal serve` need a local secret. Marshal creates it by itself, in a private file in your home folder; you do nothing. In the governed edition they also stay off until Marshal has tested at start that workers cannot reach its control sockets. If that test fails, you can still watch the run, but buttons and links are refused, with the reason.

## Updating

`marshal update check` checks without installing. `marshal update install` shows
the current and target versions and asks for confirmation; unattended installation
requires `--yes`. On the Board, **Check for updates** in **Ctrl+K** or `/update` says in one
line whether a release is available; `/update install` gives the exact
confirmation command to type. A failed installation leaves the existing binary
in place. Restart to use the installed version.
