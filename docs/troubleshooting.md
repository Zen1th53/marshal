# Troubleshooting

This guide addresses common questions, error messages, and operational situations encountered while using Marshal.

---

## Board startup denied inside a worker sandbox

An outer sandbox can deny Marshal its local socket or prevent macOS
from applying another sandbox profile (`sandbox_apply: Operation not permitted`).
If this happens when starting Marshal inside a worker, open a regular terminal
outside the worker sandbox and start Marshal in the same project. Leave the
worker isolation settings in place.

## A worker was not allowed to do something

When a worker stops without changes, open the task details to see what its provider refused. Check the folder or command before copying a suggested setting. It applies to the project’s workers.

* **A file outside the project** — “agy was not allowed to read ~/work/acme-specs/rules.txt (read_file), so it stopped without changes.” If the folder is safe to share, run `/marshal settings worker-read-dirs ~/work/acme-specs`, then `/marshal build order-12`. For a protected folder, copy only the relevant non-sensitive text into the order.
* **A command** — “Claude was not allowed to run php bin/check (Bash), so it stopped without changes.” If the project already allows node, the complete setting is `/marshal settings worker-allow-commands node, php`. Keep the existing entries and rebuild the order. In the governed edition, Marshal runs the checks at hand-in and workers cannot run commands.
* **A tool Marshal cannot allow** — “Claude was not allowed to fetch https://example.org/spec (WebFetch).” Review the provider’s permissions or put the relevant text into the order. For a denied write, keep the change inside the worker’s checkout.

If the worker handed in changes, the note identifies any check it was denied. Marshal’s own check result determines whether the check passed.

## 1. Uninitialized Project Message

### The Error

Opening `marshal` in a Git project that is not set up yet shows what setup will do and asks "Set up Marshal here? [y/N]". After `y` it sets the project up, as `marshal init` would, and says which files it committed. Other commands, such as `marshal status`, may instead print:

```text
Marshal isn't set up in this project yet. Run `marshal` here and it sets the project up.
```

or, when some of Marshal's files exist but are broken:

```text
Some of Marshal's files in this project are damaged. Run `marshal doctor` to see which.
```

### Why it Happens

Marshal requires an initialized, valid Git project before launching the runtime or opening the Board. This ensures your repository has a valid Git root, tracking baseline, and state storage.

### How to Fix It

1. **Ensure you are in the correct directory**: Check that your current working directory is the intended project root.
2. **Ensure Git is initialized**:
   ```bash
   git status
   ```
   If Git is not initialized or the repository has no commits yet:
   ```bash
   git init
   git commit --allow-empty -m "Initial commit"
   ```
3. **Open Marshal**. In a Git repository, first open asks before it sets up the project, then reports the files it committed:
   ```bash
   marshal
   ```
   This creates missing project metadata (`CAPABILITIES.yaml`, `PACK-VERSION.yaml`, `RUNTIME-VERSION.yaml`) and commits those files as `Initialize MARSHAL project`. You can also run `marshal init` yourself as an optional explicit setup command.
4. **Verify project readiness**:
   ```bash
   marshal doctor
   ```
   Run it after the first open. In a project that is not set up yet it prints `Verdict: NOT SET UP` (exit code 2, as for every verdict other than PASS) and "Marshal isn't set up in this project yet. Run marshal here and it sets the project up."; that is expected.

---

## 2. Provider Limits, Rate Limits, and Quotas

### Symptoms

- A worker lane hangs or marks a task as `failed` / `returned`.
- The provider reports HTTP 429, token quota exhaustion, or authentication expiration.
- The provider lane shows as `limited` in the **Providers** view under **Ctrl+K**.

### How to Fix It

1. **Verify native CLI authentication**:
   Make sure you are logged into the relevant provider CLI on your host machine:
   - For Claude Code: run `claude` and sign in (`/login`)
   - For Codex: run `codex login`
   - For OpenCode: run `opencode auth login`
   - For Antigravity: run `agy` once and sign in
2. **Probe providers**:
   ```bash
   marshal doctor --probe-providers
   ```
3. **Select a different model**:
   If a specific model is rate-limited, switch to another model using the Board command line (`/`):
   ```text
   /model select claude opus
   /model select codex gpt-6.2-sol
   /model select agy fast
   ```
4. **Reduce concurrency**:
   If you hit aggressive API rate limits, lower the limit of the provider that is rate-limited, or the total across providers ([concurrency](configuration.md#concurrency)):
   ```text
   /marshal settings claude-limit 1
   /marshal settings global-cap 4
   ```
   These limits are fixed in the governed edition. The Boards show how many workers are running.

---

## 3. Resuming a Stopped Run

### What Happens When a Run Stops

Closing the terminal window does not stop a run: Marshal keeps running in the background, and `marshal` returns to it. If Marshal really is interrupted (for example the machine rebooted, you used **Stop** on the Board), work is not lost:
- Tasks that already merged remain in their respective Git commits.
- Task outputs, events, and candidate memories are preserved in `.marshal/state.db`.
- Unfinished task branches remain in their temporary worktrees.

After a crash or kill, run `marshal` again in the project. The workers of the
crashed Marshal, and the tools they started, have stopped too. If a worker had
already finished, Marshal names its task and shows its last reply, marked as not
checked. When you resume an Auto run, Marshal uses that saved result if the
worker is known to have ended without an error; otherwise it builds the task
again. Recovery keeps the
uncommitted work of interrupted builds in their checkouts and pins committed
work. In Manual, the waiting card and the Board's Activity name the folder
(`its files are kept in …`); in Auto the Board does not list the path. The
interrupted task is queued to build again, and nothing starts by itself: in
Manual, confirm the build when Marshal offers it; in Auto, type `/continue` or
press `y` on the Board and confirm with `Enter`.

If the end came while Git was still making the task's copy of the project, the
half-made folder is moved aside, never deleted, when the task is built again. You
can remove it from the clean-up card.

A question of the Marshal that was open stays open. Answer it as usual: Marshal
opens the conversation again if it has to and delivers your answer once.

A major plan amendment redoes a merged or cancelled task only when it changes
that task's definition and assigns a newer artifact revision. The task then
starts from the run's merged work, not from the original base. Unchanged terminal
tasks keep their state. The store also requires a newer plan version before
accepting this reset to queued; increasing only the plan version or the run's
artifact revision cannot reopen terminal work. Prior branches, worktrees and
hand-in evidence remain available after replacement.

### A Build Was Interrupted

If the background Marshal ended while a worker was building, the order says that the build was interrupted. Nothing is built again by itself: press `y`, or tell the Marshal to build it. It starts afresh, and files the first worker left stay in the folder Marshal names. In Auto, the Board says that the run stopped because a build was interrupted; press `y` and confirm with `Enter` to continue it.

### How to Resume

For work you stopped on the Board, choose **Ctrl+K**, then **Continue**, or click **Continue** on the Web Board. After a restart, reopen the project to recover its saved run:

1. Return to the project root and start Marshal:
   ```bash
   cd /path/to/project
   marshal
   ```
2. Marshal automatically detects the latest unfinished run in `.marshal/state.db` and reloads the Board.
3. If the run was waiting for you, its card waits again (`YOUR TURN` on the Board's top line, and *From you* names it). Press **Ctrl+K**, then `decide`, to see the card. From the architecture card, press Enter to open the Web Board's **Architecture** page and select **Accept architecture** there.
4. If workers were stopped while dispatching, Marshal releases stale leases, reschedules incomplete tasks, and resumes execution.

---

## 4. Diagnostics and Health Checks

Use Marshal's built-in diagnostic tools to troubleshoot issues:

```bash
# Basic system checks (Git version, state database, directories)
marshal doctor

# Also check provider CLIs and versions (--deep is an alias; no model call)
marshal doctor --probe-providers

# Check raw task logs from outside the TUI (needs `marshal daemon`, see below)
marshal logs <TASK-ID>

# Check current project status and active tasks
marshal status
```

`marshal doctor` is for a project that is already set up (before the first `marshal` in a project it says `NOT SET UP` with "Marshal isn't set up in this project yet", which is expected). It prints one verdict for the project and, by default, only the rows that need you: failures (`FAIL`, `DEGRADED`) and warnings (`WARN`). A last line counts the rows it left out. `marshal doctor --verbose` (in the Board, `/doctor --verbose`) lists every check:

```text
MARSHAL Doctor Verdict: DEGRADED
========================================
[DEGRADED] execution.readiness No engine is your Marshal yet. Marshal takes one when it is the only one ready; `/marshal model <name>` chooses one yourself.
3 more checks are fine or optional; run with --verbose to list them.
```

With `--verbose` the same run also shows the rows that passed:

```text
[PASS]     git              Git is available
[DEGRADED] execution.readiness No engine is your Marshal yet. Marshal takes one when it is the only one ready; `/marshal model <name>` chooses one yourself.
[PASS]     permissions      runtime directory mode is 0700 and every entry in it is private to you
[NOT_RUN]  codex            optional provider probe not run
```

- `PASS`: the check is fine.
- `DEGRADED`: Marshal opens, but something is not set up yet (for example no
  Marshal chosen, or a provider not checked). The row says what to do.
- `NOT_INSTALLED`: an optional program is not on this machine; it changes nothing.
- `FAIL`: something is wrong. The row names the cause and what fixes it.
- `NOT_RUN`: a provider probe that only runs with `--probe-providers`.
- `OPTIONAL`: an add-on you do not need; it shows only with `marshal doctor --verbose`.
- `WARN`: advice (for example low memory). It is listed by default and never blocks.

The doctor reports what it saw and nothing more: a provider whose Marshal chat
has answered is not called "not checked", and the `permissions` row names every
entry it could not inspect instead of passing. It only reports; it changes
nothing. `marshal doctor`, `marshal status`, `marshal version` and `marshal help`
send no telemetry.

### State folder repair

Marshal keeps its state in `.marshal/` inside your project, private to your
account. If something opened it to other users (most often a recursive `chmod`
on the project), the doctor says so:

```text
[FAIL]     permissions      11 entries in Marshal's state folder are open to other users: .marshal, .marshal/artifacts, .marshal/project.json, .marshal/state.db, and 7 more. Opening Marshal (marshal, or marshal status) makes them owner-only again.
```

You do not repair this by hand. Run `marshal` (or `marshal status`) in the
project: Marshal makes its own state private again and says what it restored,
for example "Marshal's state folder was readable by others; restored 9 entries
to owner-only: …". Run `marshal doctor` again and the row passes. Never run a
recursive `chmod` on `.marshal`; if a launch is blocked on the folder itself,
`chmod 700 .marshal` is enough. The details, and what to do with a file another
account owns, are in
[The Provider Couldn't Reconnect to Marshal](#the-provider-couldnt-reconnect-to-marshal).

`marshal status` and `marshal tasks` read the project directly. `marshal logs`, `marshal events`, `marshal artifacts`, `marshal agents`, `marshal run`, `marshal verify`, `marshal reconcile`, `marshal cancel` and `marshal task show|claim|release|import` work only through Marshal's background service: start it with `marshal daemon` in another terminal in the project first. If Marshal is already open for the project in another window, use that window instead.

`marshal serve` starts a host that runs the project by itself, with no Board
open. Run `marshal` in another terminal to open a Board on it; closing that
Board leaves the host running. Board buttons and the links `marshal board`
makes need a local secret, which Marshal creates by itself; you do nothing. In
the governed edition they also stay off until Marshal has tested, when the host
starts, that workers cannot reach its control sockets. If that test fails, you
can still watch the run, and the refusal names the check that failed. On
governed Linux, `worker reached non-allowlisted socket` in that reason means
the test worker could connect to a local socket it must not reach, so buttons
stay off. A worker that starts, or a secret file a worker cannot read, does
not by itself show that Board buttons are safe: only the passed test turns
them on. A saved run is shown but not resumed by itself. Stop a host that
runs in a terminal with `Ctrl-C` there.

`marshal run` and `marshal task claim` need a registered agent; register one with `marshal agent register --name NAME --role developer` (also through the background service).

`marshal state backup --output PATH` copies the project's state database, `marshal state verify-backup PATH` checks a copy, and `marshal state restore PATH` restores one while Marshal is stopped.

`marshal egm status` reports whether the optional EGM design-review plugin is installed for each provider, and `marshal egm install --provider PROVIDER` prints its install steps; without it Marshal uses its built-in design review.

## A check fails at merge but passes in my folder

Read **What failed** and the full check output. A missing command or module
can mean the clean merge checkout lacks a dependency you have locally.
Look for a `[marshal] reused` line. Check that Git ignores the dependency
folder and that the installed copy has the same lockfile as the merge
candidate. If the output says `no copy-on-write`, or there is no matching
installation, add the install step to the check, for example
`/marshal edit order-1 check cd frontend && npm ci && npx vitest run`.
Retry the merge. See [Where checks run](getting-started.md#where-checks-run).

## The TUI Will Not Open

### Symptoms

`marshal` returns to the shell at once, the screen flashes and the shell is
back, or Marshal prints an error ending in a line like
`Error MR-ABCD2345. To report it: marshal report`.

### How to Fix It

1. Read the lines Marshal printed above the error id. They name the cause:
   - **cannot start; run `marshal doctor`**: run `marshal doctor` in the
     project and fix the `FAIL` rows it lists.
   - **open MARSHAL project … failed**: another Marshal may still hold the
     project, or `.marshal/` is damaged. Run `marshal doctor`, and see
     [State folder repair](#state-folder-repair).
2. If the background Marshal did not start or ended, its output is in
   `.marshal/serve.log` in the project. Its last lines usually name the cause.
3. If Marshal itself crashed, the next start asks once whether to send an
   anonymous crash report. See
   [Problem reports and crash reports](bug-reports.md#automatic-crash-reports).
4. If none of this helps, report it from the terminal:
   **the TUI does not start → `marshal report --send`**. It needs no
   Board, shows exactly what would be sent and asks before sending (below).

## How to Report a Problem

On the Web Board, open Settings → **Report a problem**: write what happened,
paste a log, press **Preview** to see exactly what would leave your computer,
then **Submit**. In the terminal Board, `/report`, Ctrl+K → **Report a
problem**, or `r` on a pause or error card opens that form. From a shell,
also when the TUI does not start:

```sh
marshal report --send --message "what happened"
```

It prints the same preview, asks `Send this report? [y/N]` and prints the
result with the report id. Offline, the report is saved and offered again at
the next start.

To build a report you share yourself instead, run this in a terminal, in the
project or any other folder:

```sh
marshal report
```

It needs no daemon, network or open Board, and works with telemetry
off. Marshal saves a scrubbed Markdown report, prints its exact bytes, and
asks what to do: `g` opens a prefilled GitHub issue in your browser, `c`
copies the report, `f` keeps the file, `e` checks your edits again. Marshal
sends nothing itself; you attach the file to the issue after reading it.

- To report a particular failure, pass its id: `marshal report --id MR-ABCD2345`.
- For a security problem, use `marshal report --security`. It never offers
  a public issue and points you to the private advisory form instead.
- In the terminal Board, `/report --terminal` does the same. On the Web
  Board, open Settings → **Report a problem** → **Or share it yourself**.

What a report contains, what it never contains and where it is saved:
[Problem reports and crash reports](bug-reports.md).

## OpenCode reports `Transport: EACCES` on governed Linux

OpenCode 2.4.1 reported this permission denial during a worker run in a nested
Linux container. Verification also exited with code 1 there, including on
Marshal 1.0.6. Exit code 1 alone does not identify the cause. The denied
operation and behavior on a bare Linux host remain unknown.

On the Board, use `/provider status` to check your options. To keep governed
isolation, verify another configured worker with `/harness verify codex` or
`/harness verify claude <model>`. Verification calls the model and leaves
worker selection unchanged. To recheck OpenCode, use
`/harness verify opencode <model>`.

## The Governed Edition on macOS

### Symptom

A governed build (`-tags governed`) runs no workers on a Mac. Where macOS's own sandbox works, it can open for planning and review; otherwise it does not open. The reason it gives is: **"This edition cannot run work on a Mac, because the sandbox it needs for its workers (bubblewrap) exists only on Linux; the default edition of Marshal works on this Mac."** `marshal doctor` says the same in its `isolation` row.

### Why

Governed workers run inside Marshal's Linux confinement: bubblewrap and a program that controls which sockets a worker may reach. It is built for Linux on amd64 and arm64. macOS does not have it.

### How to Fix It

On the Mac, use the default edition. To run governed workers, open the project on a Linux machine, amd64 or arm64 (a server, a cloud VM or a local VM).

If a run stops with **"This computer (…) cannot run … workers"** in any other case, the parentheses name the actual cause. Update Marshal, then continue the run.

## Marshal Was Updated but Still Behaves the Old Way

Marshal keeps running in the background after you close the terminal, and the background one stays on its version until it ends. It ends by itself about five minutes after its work is done, nothing waits for your answer, and every window and browser tab of the project is closed. The next `marshal` then uses the new version. To load an update sooner, let the work finish or use **Stop**, answer what waits for you, close every window and browser tab of the project, and start `marshal` again after five minutes. If you started `marshal serve` yourself, press `Ctrl-C` there and start it again.

Until then the new program opens the Board with the older background Marshal and names both versions. If it cannot show that project yet, it says so. Nothing is stopped or changed. If the background Marshal is the newer one, run `marshal update install`.

## Known Issues in 0.4.12

Both are fixed in 0.4.13. Update with `marshal update install`.

### In Auto, a task comes back from the architecture check because of a test file

In Auto, every hand-in is checked against the accepted architecture. The check
reads every file the task changed, test files included. When a file uses a
module (imports a package) that the architecture did not link to the task's
part, the task is returned to its worker. The worker then tries again, up to
the rework limit.

In 0.4.12 a file that several parts name was read as belonging to the first of
them only. A task that only added the test of a function in such a file was
returned again and again, and the run paused. From 0.4.13 the file belongs to
each part that names it, so a link to any one of them allows the use. A use
with no link to any of them is still returned: the reason names the file, the
use and the missing link, and says that rewriting cannot fix a link the
architecture does not have. Tell the Marshal what to change then: the task is
done without that use, or the Marshal revises the architecture and you accept
the revision.

The `architecture-conformance` setting does not switch this off for a plan
that requires the accepted architecture: such a plan always enforces the check.

### The Marshal chat opens with a greeting you did not type

In 0.4.12, when a new Marshal chat started, Marshal sent one opening message
(`Hello.`, or `Hello again.` when the project already had saved work), and the
Marshal answered with a short greeting. From 0.4.13 Marshal sends nothing: the
chat opens empty and waits for your first message.

## I Typed on the Board and Nothing Happened

Every letter and digit on the Board is a key. From 0.4.12, text typed while the
Board has the keyboard is dropped as a whole: it never stops, quits or switches
anything, and the footer says "Typing does nothing on the Board, and nothing
was done: s opens the line to the Marshal, then type."

- To write to the Marshal, press `s` first and then type, or open the chat
  (`Enter` or `F11`) and type there.
- A single key still works. It acts a moment after you press it; `Esc` or
  `Backspace` in that moment takes it back.

## A Stop or an Accept Did Not Happen

Terminal confirmations that use `Enter` expect the key to be
pressed on its own a moment later. If the footer says "That Enter came too
soon", start again: the key, a short wait, then `Enter`.

| You want to | Press |
|---|---|
| Stop | Type `/stop`, press `Ctrl+X` or `Shift+X` twice a moment apart, or click **Stop** in the Web Board toolbar |
| Continue | Choose **Ctrl+K**, then **Continue**, or click **Continue** in the Web Board toolbar |
| Leave the terminal | `q`, then `Enter` a moment later |
| Do the step *From you* names | `y`, then `Enter` a moment later |
| Review and accept the architecture | Type `/marshal architecture` to open the Web Board's **Architecture** page. Select **Accept architecture** there. |

The Board's [Stop and Continue controls](board-and-keys.md#stop-and-continue) preserve the run's worktrees, branches and hand-ins.

## No Browser Tab Opened

By default, Marshal opens the browser when you ask. Press `w` for the Web Board. Type `/marshal architecture` to open the architecture review. To have the Web Board open at start again, set
`/marshal settings web-auto-open on` or `MARSHAL_WEB_OPEN=1`.
If nothing opens when you ask, check that `MARSHAL_WEB_OPEN` is not `0`.

## The Marshal Chat Looks Different After the Update

From 1.1.0 Marshal always draws the Marshal chat itself, on the left of the Board, for every provider. The older view in the provider's own window no longer exists; a saved choice is ignored and Activity says so once. If an old chat window still holds the conversation, see [Upgrading](upgrading.md#upgrading-to-110).

## Antigravity Does Not Start as the Marshal

If the project has an `.agents/hooks.json` of its own, Antigravity cannot be the Marshal there: Marshal needs that file for its own rules and never changes yours. Choose Claude Code or Codex with **Ctrl+K → Change the Marshal**, or type `/marshal model claude` or `/marshal model codex`. Antigravity workers and reviews keep working. In the governed edition Antigravity can be chosen as the Marshal, but its chat does not start yet (Marshal says that Antigravity cannot be the Marshal in the governed edition yet), even after `/harness verify-native agy` says it is ready. Choose Claude Code there. For any other reason, the message in the chat says what is missing, such as the sign-in or a check.

## Claude Code or Codex "Did Not Start"

Marshal runs Claude Code and Codex over their [ACP adapters](providers.md#acp-adapters), and nothing else takes the place of an adapter that cannot start. The message gives the reason, and work that waits for it is kept:

- **The adapter needs Node.js 22 or newer.** See [Node.js for the ACP adapters](installation.md#nodejs-for-the-acp-adapters).
- **The adapter could not be downloaded.** Press **Try again** on the card once the network or npm works. Only the first use needs the network.
- **The adapter needs a newer Claude Code or Codex.** Update that program.
- **You are not signed in.** Sign in to the provider from the same screen, then send the message again.
- **Your own Claude Code or Codex settings have a mistake.** The line names the file or folder when the provider's message does. Correct it and press **Try again**.
- **Something cannot be used over the ACP adapter.** The line names the launch option or the setting. Take it out of your own configuration, or choose another Marshal.

In the governed edition the conversation runs on Marshal's own connection instead, and the line gives the same reasons. There Codex needs `approval_policy = "on-request"` and a `sandbox_mode` in your own Codex configuration for the adapter.

## "Did This Message Arrive?"

When the connection to the provider breaks while a message is on its way, Marshal cannot tell whether it got through. It never sends it again by itself, and later messages wait for your answer. Read the last replies first, then answer the card in the Console: **It arrived** or **Send again** (in the terminal, `Tab`, then `u`, then `y` or `a`).

On the Board, `/view chat pending` shows the text and `/view chat resolve <message-ID>` marks it as dealt with, which lets later messages go on without sending it again.

## Codex Fails as the Marshal on macOS with `sandbox_apply: Operation not permitted`

macOS refuses a sandbox inside a sandbox. Before 0.4.10, the default edition wrapped Codex in Marshal's own sandbox, so Codex failed at start. On the Board, open **Ctrl+K** and choose **Check for updates**. Install with `/update install`, `marshal update install`, or the installer. The current default edition leaves sandboxing to Codex itself.

## The Architecture Was Refused When the Marshal Sent It

`marshal_project_contract_submit` now refuses an architecture the browser could not draw, with the rule. The most common cause is a package path used as a component ID: IDs are short identifiers (letters, digits, `.`, `_`, `-`; no `/`); put the package path in the component's `paths` instead.

## A Decision Is Stuck as `[Pasted text #N]` in the Marshal Chat

### Symptom

The Board sent the Marshal a decision or request, but the Claude Code chat shows it collapsed as `[Pasted text #1]` in its input box and never acts on it. The request later expires and the run waits.

### Why

Claude Code draws its prompt with a no-break space, so earlier Boards did not recognise their own collapsed paste and never pressed `Enter`. This is fixed in **0.3.5**: the Board submits its paste within a second, and a restarted Board also submits the paste its predecessor left. Text you typed yourself in the chat is never submitted for you.

### How to Fix It

- **1.1.0 or newer**: this cannot happen. Marshal no longer pastes into the provider's window.
- **0.3.5 to 1.0.8**: nothing to do. If *From you* on the Board says `send or clear your unsent text in the Marshal chat`, the input holds text you typed: send it or clear it, and the Board delivers its next request.
- **Older versions**: press `F11` to go to the chat and press `Enter` to submit the pasted text. If the request already expired, clear the input and press `s` on the Board to ask the Marshal to read its inbox again. On the Board, choose **Check for updates** from **Ctrl+K**, then use `/update install` or the installer to get the fix.

## The Marshal Chat Restarted and Its Answers Are Refused

### Symptom

After the Marshal chat restarted (for example after it crashed or its session was resumed), the Marshal's answers or tool calls are refused with messages such as `proposal launch is inactive`, `proposal launch replaced or session differs` or `that question is no longer open: … it belongs to an earlier chat`. The MARSHAL CHAT strip says `not bound` or `restarting`.

### Why

Every Marshal chat is bound to the run it was started for. A restarted chat is a new launch, and an answer from a launch that is no longer bound authorizes nothing.

### How to Fix It

- **0.3.5 or newer**: a restarted or resumed Marshal chat is rebound to the run by itself, and open requests carry over. Activity says `Marshal chat restarted and rebound to this project: N open requests re-sent, …`, and the Run page shows the restarts. An answer the old chat gave but the Board had not applied yet is asked again under the same request.
- **If it stays `not bound`**, or on an older version: type `/view chat new`. Marshal starts a new chat bound to the run. The old conversation stays in the provider's own history.

## The Provider Couldn't Reconnect to Marshal

If the provider shows `Couldn't reconnect to marshal: CONNECTION_CLOSED` or
the chat has lost its Marshal tools, check the provider's MCP log for the
startup error. A recursive permission change such as `chmod a+rX` can make
the project's `.marshal` folder and database readable by other users.

When Marshal opens the project, opens local controls, or starts its MCP server,
it restores owner-only permissions on everything in `.marshal` that it owns, not
only the folder and the database: the knowledge index, the architecture review,
the chat briefings and the rest. Folders are set to `0700`; files lose their
group and other permissions (a read-only file stays read-only). The files in
`.marshal/worktrees`, `.marshal/branches` (task checkouts of your project) and
`.marshal/checkpoints` (snapshots that restore each file's mode) keep their
modes; those folders themselves become `0700`, so nobody else can reach them. A
socket becomes `0600`. Marshal never follows
a symbolic link, and never changes an entry owned by another account or a file
with a second hard link; it names those so you can fix them yourself: take an
entry another account owns (for example one an earlier `sudo` run created) back
with `sudo chown $(id -un) <path>` and then `chmod go-rwx <path>`, or remove it.
Type each path yourself after `ls -l .marshal`: the notice prints a name that
holds a space, a quote, a control character or bytes that are not UTF-8 as a
quoted string with escapes (and cuts a long one), so it is not a shell word to
paste.
It refuses a state folder or database owned by another account or reached
through a symbolic link.

Never run a recursive `chmod` on `.marshal` to fix this. The checkpoints'
integrity check covers each saved file's mode, so a recursive `chmod` makes
every saved checkpoint fail it and rollback is refused. If the launch is
blocked on permissions, `chmod 700 .marshal` is enough: reopening Marshal
restores the rest.

The Board's Activity says what was restored, for example `Marshal's state folder
was readable by others; restored 46 entries to owner-only: …`. `marshal doctor`
checks the whole folder too: when the folder lets other users in, or an entry
inside it is writable by others (as a recursive `chmod` leaves it), its
`permissions` row fails and names the entries that are open to others, and it
passes once they are private again. Marshal itself makes some folders inside
with the usual `0755`; while the state folder is `0700` nobody else can reach
them, so the row passes and names them, and Marshal tightens them quietly
when it opens. The row also fails when the folder's own mode is not exactly
`0700`. An entry Marshal does not change inside a private folder, when no other
user can write it, does not block the launch: the row is `DEGRADED` and names
it with the fix. So is a part of the folder Marshal could not inspect (a folder
it cannot open, or one past its depth or entry limit): the row names it rather
than saying every entry is private. If the MCP
server still can't start, its error appears in the provider's MCP log. After
resolving the error, reopen the Marshal chat.

## The Architecture Could Not Be Opened

The Board shows why opening the review failed. The full error is in
`.marshal/logs/tui-errors.log`. If Marshal can't restore permissions on its
own state folder, the error gives its path, mode, and the `chmod 700` command
the owner can run before opening the review again.

## The Architecture Opened but No Browser Appeared

### Symptom

You pressed Enter on the Accept architecture card and nothing opened, for example over SSH or on a server without a display. The readiness list says `Browser · no display: links are shown on the Board`.

### How to Fix It

Select the link on the architecture card or use `/marshal web copy` to copy a private Web Board link to **Architecture**. If you
connect over SSH, forward the port from the link and open it in your browser.
Review the drawing there and select **Accept architecture**.

If the Web Board says the link was already used, press Enter on the card again for a
fresh architecture link. Use `w` for a fresh link to the Web Board home.
If a Board link that was already used is refused and the page's actions pause,
press `w` in the terminal and open the fresh link to restore access; a link
from an earlier Board no longer works.

## Antigravity (`agy`) Is Not Signed In

### Symptom

The readiness list shows `Workers · agy is installed but not signed in` with the hint `run agy once in a terminal and sign in`, or a run pauses with **Paused · agy not signed in**.

### How to Fix It

1. When *From you* says agy is not signed in, press `g`: agy runs in this terminal. Sign in there and leave it; the Board comes back and checks again. (Or run `agy` once in any other terminal.)
2. Nothing else to check by hand: MARSHAL checks agy by itself (one model call, one Activity line) the next time a plan routes work to it. If that check fails, only the task that needed agy stops, with a *From you* card that says why; sign in again and retry that task. To check now, type `/provider check agy`.
3. If a run paused for it, press `y`, then `Enter` a moment later, to do what the paused card says (retry, or move the tasks to another provider), or use the Web Board's card.

The same applies to the other providers: press `g` when *From you* names one, or run `marshal claude login`, `marshal codex login` or `marshal opencode login` in a terminal.

## Marshal says this project was copied

Marshal keeps a project's tasks and history in its `.marshal` folder. If you
copy the repository with that folder inside it, both copies carry the same
project identity. `marshal doctor` reports when the original still holds it.

To keep the copy as a separate project beside the original, run
`marshal state adopt` in the copy. The original is not changed.

If you moved the whole project and the old location is gone, run `marshal` in
the new folder. It reopens the project with its existing tasks and history. To
confirm the move without opening the Board, run `marshal state adopt` there.

To continue in the copy instead of the original, close Marshal in the original
folder, including any background daemon. Move the original folder's `.marshal`
to a backup location outside both repositories. Then run `marshal` in the copy.
It adopts the new location and opens the existing project and tasks.
