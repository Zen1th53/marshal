# Upgrading

## Upgrading to 1.1.0

These things work differently:

- **Marshal opens in the [Console](console.md)**, in the terminal and on the Web. To see the Board, type `/view board` in the terminal or choose **More → Back to Board** on the Web. The terminal opens the Console again at the next start.
- **Single keys** such as `w` or `y` need `Tab` first in the Console, because it starts in the line to the Marshal.
- **The Marshal chat is always drawn by Marshal**, on the left of the Board. The view in the provider's own window (`/view chat tmux`) no longer exists; a saved choice is ignored, and Activity says so once.
- **`/claude`, `/codex`, `/agy` and `/opencode` open no provider window.** Marshal draws the [conversation](providers.md#conversations-of-your-own). It does not get the briefing or Marshal's MCP tools. `/view side-by-side`, `/view follow` and `/view readonly` are gone.
- **Claude Code and Codex need Node.js 22 or newer with npm.** Marshal now runs them only over their [ACP adapters](providers.md#acp-adapters), which it downloads at the first use. Without Node.js they do not start, and a card shows [how to get it](installation.md#nodejs-for-the-acp-adapters). Earlier conversations go on, and Marshal tells the provider their text again.
- **Workers have no window of their own.** **Ctrl+K**, then **Open worker <name>**, shows what a running worker prints.
- **`q` only leaves the terminal.** The question names the work that keeps running, and nothing stops.
- **Codex accounts**: when the account in use runs out, Marshal asks whether to switch or wait. It no longer switches by itself.
- **Auto is locked in this version and comes back soon.** Every place that offered it shows it with a lock and **Soon**, and choosing it changes nothing. In Manual you order each step of the same work.
- **Requests nobody answers** are no longer granted by a timer. They wait for you under **From you**.
- **`sudo`, `doas`, `sudoedit`, `su`, `pkexec` and `run0`** are refused for every agent, and no approval can allow them. A build refuses a saved worker command that uses them.

**Marshal no longer uses tmux.** It keeps working in the background by itself and opens in your terminal. You can remove tmux if nothing else on your computer needs it. If you use tmux yourself, `marshal` runs inside it like any other program and leaves your sessions alone.

**If the older Marshal is still running** when you start the new one in the same project, Marshal asks you:

- **Finish there.** Nothing is stopped. Marshal prints the command that opens the older one, when it can tell. Run `marshal` again when you have finished.
- **Stop it and continue here.** Marshal asks once more, then ends the older Marshal. Its chat and any running work stop; what is saved is kept, and work that was cut off is not shown as done: it is shown as interrupted and waits to be built again.

Without a terminal to ask in, nothing is changed.

**If only its chat may still be open**, Marshal does not continue that conversation, because two programs in one conversation would damage it. Start a new conversation, or choose **Not now**, close the old chat and run `marshal` again. If you started a new one, `/sessions earlier` goes back to the old conversation once its window is closed. Marshal never types into an old window and never closes one.

**A project that was in Auto opens in Manual**, and Marshal says so once. Its conversation, tasks, results and branches are kept. An Auto run that had not finished is stopped: nothing of it is delivered or merged, and the notice and Activity name the branch and folder with its work. A plan you had not approved yet is set aside. Order what is left in Manual, for example by telling the Marshal which branch holds the work. If a worker of the run is still at work when you open the project, the run is stopped at a later start and nothing continues it until then. A stopped run stays stopped if you go back to 1.0.8, and the project stays in Manual there until you choose Auto again.

**Your conversation with the Marshal goes on.** When you open the project, Marshal continues the conversation you had in the earlier version, where the provider can continue it, and says so. The provider still has all of it; Marshal does not show the older text. If the conversation is not continued, Marshal says that it opened a new one and who still has the earlier one: type `/sessions earlier` to go on with that. Settings, runs and task results are shown as before.

**If you started `marshal serve` by hand**, stop it before you upgrade, or when the new window tells you that it has another version. It does not end by itself.

**If you go back to 1.0.8**, first let the new Marshal end: close every window and browser tab of the project and wait until it has ended by itself, about five minutes after its work is done and nothing waits for your answer. 1.0.8 does not notice that a newer one is still running, and both would then write in the same conversation. 1.0.8 also needs tmux, so install it again if you removed it.

Your status line arrangement, the Advanced switch and the backdrop choice are saved across projects. They change nothing on the Board.

## Upgrading to 1.0.8

Nothing to do. Your projects, settings and memory are kept. Closing Marshal now stops a check that is still running in the background.

## Upgrading to 1.0.7

Nothing to do. Your projects, settings and memory are kept. The installer now finishes on macOS.

## Upgrading to 1.0.6

OpenCode stays available for worker tasks. An old OpenCode Marshal chat cannot resume. Choose Claude Code, Codex or Antigravity with **Ctrl+K → Change the Marshal**. In the governed edition Antigravity's chat does not start yet, so choose another one there. You can still use `/provider use opencode` for ordinary sessions.

## Upgrading to 1.0.5

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 1.0.4

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 1.0.3

Nothing to do. Your projects, settings and memory are kept. The two new settings, `worker-read-dirs` and `worker-allow-commands`, start empty, so workers keep the permissions they had.

## Upgrading to 1.0.2

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 1.0.1

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 1.0.0

Nothing to do. 1.0.0 is the code of 0.9.16 under its stable number; your projects, settings and memory are kept.

## Upgrading to 0.9.16

Nothing to do. Your projects, settings and memory are kept; a run started in an older version continues, including one closed in 0.9.2 mid-build.

## Upgrading to 0.9.15

Nothing to do. Your projects, settings and memory are kept; a run started in an older version continues, including one closed in 0.9.2 mid-run.

## Upgrading to 0.9.14

Nothing to do. Your projects, settings and memory are kept; a run started in an older version continues.

## Upgrading to 0.9.13

Upgrade from 0.9.12 as soon as you can. If `claude` stopped working, point `~/.local/bin/claude` back to its version under `~/.local/share/claude/versions/` (or reinstall Claude Code) and remove any `claude/` folder left in your project.

## Upgrading to 0.9.12

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.11

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.10

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.9

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.8

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.7

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.6

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.5

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.4

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.9.3

Nothing to do. Your projects, settings and memory are kept. Marshal has no budget any more: `/budget` is gone and a stored budget limit is ignored.

## Upgrading to 0.9.2

Nothing to do. Your projects, settings and memory are kept.

- **Stop and Continue.** Press `Ctrl+X` twice on the terminal Board for **Stop**, or choose **Stop** in the Web Board toolbar. Type `continue` or choose **Continue** to pick up stopped work. Press `q` and confirm to leave the terminal. See [Stop and Continue](board-and-keys.md#stop-and-continue).
- **Accept the architecture in the Web Board.** The terminal card opens it with `o` or Enter.
- **Removed commands.** `/mode`, `/ultra` and `/optimization` are gone; old stored values of the removed settings still load.

## Upgrading to 0.9.1

Nothing to do. Your projects, settings and memory are kept. Telemetry is now opt-in: setup asks once, and nothing is sent before you answer Yes.

## Upgrading to 0.9.0

Nothing to do. Your projects, settings and memory are kept.

## Upgrading to 0.8.17

Nothing to do.

## Upgrading to 0.8.16

Nothing to do.

## Upgrading to 0.8.15

Nothing to do.

## Upgrading to 0.8.14

Nothing to do.

## Upgrading to 0.8.13

Nothing to do.

## Upgrading to 0.8.12

Nothing to do.

## Upgrading to 0.8.11

Nothing to do.

## Upgrading to 0.8.10

Nothing to do.

## Upgrading to 0.8.9

Nothing to do.

## Upgrading to 0.8.8

Nothing to do.

## Upgrading to 0.8.7

Nothing to do.

## Upgrading to 0.8.6

Nothing to do.

## Upgrading to 0.8.5

Nothing to do.

## Upgrading to 0.8.4

Nothing to do.

## Upgrading to 0.8.3

Nothing to do.

## Upgrading to 0.8.2

Nothing to do.

## Upgrading to 0.8.1

Nothing to do.

## Upgrading to 0.8.0

Nothing to do.

## Upgrading to 0.7.16

Nothing to do.

## Upgrading to 0.7.15

Nothing to do.

## Upgrading to 0.7.14

Nothing to do.

## Upgrading to 0.7.13

Nothing to do. This release carries everything of 0.7.12, whose files were never published; read its notes below.

## Upgrading to 0.7.12

Nothing to do. Marshal now uses the Codex home it is started with (`CODEX_HOME`); choose another with `/marshal settings codex-home <label>`. A task keeps the provider you reassign it to: when that provider cannot run, the build is refused with the reason instead of moving to another provider.

## Upgrading to 0.7.11

Nothing to do. Manual builds now have 60 minutes instead of 15; change it with `/marshal settings manual-build-minutes <minutes>`.

## Upgrading to 0.7.10

Nothing to do. In Manual, a new task list no longer removes older tasks that were never built: remove one with `/marshal drop <task>`.

## Upgrading to 0.7.9

Nothing to do.

## Upgrading to 0.7.8

Nothing to do.

## Upgrading to 0.7.7

Nothing to do.

## Upgrading to 0.7.6

Nothing to do.

## Upgrading to 0.7.5

- Nothing to do. An architecture revision waiting for Accept now survives
  quitting Marshal and is offered again after the next start.

## Upgrading to 0.7.4

- The project search index rebuilds once after the upgrade. Large repositories
  take longer for that first build, but queries no longer wait for it.
- `references` returns one line per name and file instead of one per
  occurrence.
- `MARSHAL_WEB_OPEN=0` also keeps the architecture tab closed; the message
  points at the review link.

## Upgrading to 0.7.3

- `marshal doctor` words its verdict differently. In a project Marshal has not
  set up yet, it prints NOT SET UP (the exit code is still 2). A missing CLI
  (Codex and OpenCode too) shows NOT_INSTALLED and does not change the verdict. It also
  checks tmux 3.3a or newer; `--verbose` shows the optional rows.
- While the run waits for your Accept, or while a worker builds, `/marshal close`
  only says what is going on. Type it a second time to close without
  delivering.
- With no coding CLI installed, the first screen lists the supported CLIs. Press
  `r` to check again, Enter to go on to the Board, or `q` to quit.

## Upgrading to 0.7.2

- In default Auto, review and accept any architecture revision that Marshal
  drafts for delivery. The run continues automatically and still needs a
  passing final check before delivery.
- In Manual, worker tasks for the same goal stay in one run. Use the Board's
  return action or `/marshal return <task> <reason>` to send work back.
- If Marshal is killed, run `marshal` again in the project to recover the
  session. Recovery keeps the uncommitted work of interrupted builds in their
  checkouts and pins committed work. In Manual, the waiting card and the
  Board's Activity name the folder (`its files are kept in …`); in Auto the
  Board does not list the path. The interrupted task is queued to build again.
  Nothing starts by itself: in Manual, confirm the build when Marshal offers
  it; in Auto, type `/continue`.
- Tasks that edit the same file run one after another. When a reviewer or the
  final checker cannot run, Marshal moves the check to another provider; if
  none is left, the paused card lists what you can do (wait, enable a provider,
  or `/marshal settings cross-review off` with your approval). See
  [provider limits](providers.md#handling-provider-limits-and-failover).
- `/marshal close` on a paused run closes it without delivering and keeps
  merged work on the run's integration branch. `/marshal web copy` copies a fresh
  Web Board link. If a used Board link is refused, press `w` in the terminal
  and open the fresh link.
- If you moved the whole project and the old location is gone, run `marshal` in
  the new folder to reopen it with its tasks and history.
- While the terminal Board asks for a work mode, use `a` or `A` for Auto and
  `m` or `M` for Manual.

## Upgrading to 0.7.1

- Open **Architecture** to draft a map of existing source when the Marshal chat
  is running and the project has no accepted or pending architecture. For a
  finished goal, `/marshal architecture` opens the accepted map.
- Default Auto approves the imported plan. If the plan reduces guarantees,
  confirm the prompt before work starts. Delivery requires your architecture
  acceptance and a passing final check.
- Internal memory requests stay out of chat, and ordinary chat is excluded
  from memory suggestions. Copying a Web Board link works in tmux. If a link
  was already used, the Web Board asks you to open a fresh link.

## Upgrading to 0.7.0

- Review, comment and accept on the Web Board's **Architecture** page. Press
  **Ctrl+K**, then `architecture`, on the terminal Board to open it. **Ctrl+K**, then `decide`, shows the waiting card and
  `c` there copies the review link when available.
- Eligible workers run in parallel after upgrading. Use the global and
  per-provider [worker caps](configuration.md#concurrency) in the default
  edition.
- Manual build, review, merge, final check and delivery attempts show their
  status and deadline. Use **Stop** on either Board to stop running work
  while keeping its artifacts.
- Choose **Light** in the Web Board or set
  `/marshal settings display-theme light` for the terminal.
- Use [Memory and MCP](memory-and-mcp.md) to find current project memory.
  Upgrades retain historical learning records.

## Upgrading to 0.4.13

A patch release. Update the same way as before (`marshal update install`, then
let the Board restart). What changes when you come from 0.4.12:

- **The Marshal chat opens empty.** Marshal no longer sends `Hello.` into a
  new chat; it waits for your first message.
- **Auto no longer returns a finished task for its test** when the test uses
  a part that shares a file with other parts of the architecture.
- **A Manual order is delivered to the branch you are on** when you give it,
  and the reply names that branch.
- **A (allow for this chat session) covers less** in Marshal's own chat in
  Manual: a file tool inside the project, a fetch on the same host, a plain
  command with the same first two words. Every Git command that is not a
  plain read still asks each time. See
  [Manual planning controls](board-and-keys.md#manual-planning-controls).
- **The second `Ctrl+X` must be deliberate**: a moment after the first, within
  ten seconds, while the question is still shown.

## Upgrading to 0.4.12

`marshal update install` shows both versions and asks before it installs; you
can also run the installer again. The Board keeps running the old
version until it restarts: when you start `marshal` after an update, it asks
**"Restart it now to load the update? [Y/n]"**. Anything the Board is
running stops when it restarts.

What changes when you come from 0.4.11:

- **Manual mode is free (default edition).** The Marshal chat keeps the
  provider's own tools and permission prompts and does plain orders itself.
  Nothing is forced: no architecture, review, merge, push or close. A worker
  starts only when you ask for one; each worker order is its own run, and
  orders build side by side. "merge order-1" (or `/marshal merge <task>`) puts
  an order on your branch, and nothing is pushed unless you ask. Auto mode and
  the governed edition keep their checks. See
  [Working in Manual](getting-started.md#working-in-manual).
- **No browser tab opens by itself**, at start or when the architecture is
  ready. `w` opens the Web Board. Type `/marshal architecture` to open the review.
  `/marshal settings web-auto-open on` or `MARSHAL_WEB_OPEN=1` brings back the
  tab at start.
- **Every provider can be the Marshal.** OpenCode and Antigravity chats open in
  their own interface, as Claude Code and Codex do.
  `/model select opencode <model>` chooses OpenCode's model.
- **State folder repair and doctor.** After a recursive `chmod`, Marshal makes
  its own state private again when it opens and says what it restored.
  `marshal doctor` checks the whole folder and names what others can still
  read or write. Never run a recursive `chmod` on `.marshal`.
- **Telemetry opt-outs.** `MARSHAL_CLOUD_ENDPOINT=off` and
  `MARSHAL_NO_UPDATE_CHECK` now reach the Board inside tmux, and installing
  with the first saves telemetry as off. `marshal version`, `help`, `status`,
  `doctor` and `update` no longer report a start.

Known issues in 0.4.12, both fixed in 0.4.13: in Auto, a finished task could
be returned by the architecture check when its test used a part that shares a
file with other parts; and a new Marshal chat opened with one greeting turn
you did not type. See
[Troubleshooting](troubleshooting.md#known-issues-in-0412).

## Upgrading to 0.4.11

What changes for an existing project:

- **Work mode.** A project that already has saved settings, goals or runs keeps
  Auto and is not asked. Use `/marshal settings work-mode manual` between goals
  to switch to Manual.
- **Marshal chat.** The chat now opens in the provider's own interface.
  `/view chat native` brings back Marshal's own chat for the project when the
  provider supports it; otherwise the provider's interface stays. (`native`
  here means Marshal's own chat, not the provider's interface.)
- **Sandboxes (from 0.4.10).** The default edition no longer wraps coding
  agents in Marshal's own OS sandbox; each provider uses its own sandbox and
  permission settings. The governed edition keeps Marshal's confinement.
- **State permissions.** Marshal restores owner-only permissions on its
  `.marshal/` folder and database when it opens the project. It prints one
  notice when it repairs them.

## Upgrading from v0.0.x

Marshal 0.2.0 keeps project state in `.marshal/`, the same directory used by
v0.0.7. Stop any running Marshal session before you upgrade, and back up the
whole `.marshal/` directory first.

### What happens on first open

Old v0.0.7 (schema 90) databases are upgraded in place by the built-in,
transactional schema migrations. Your project and its records are kept.

If a migration fails, Marshal stops with the migration error. Do not reset or
delete the database. Instead:

1. Restore your backup and open it with the release that created it.
2. Export the records you need.
3. Run `marshal init` in a separate copy of the project with 0.2.0.
4. Import the supported records there.

Keep the original database and the export until the new project is checked.

## Telemetry

Anonymous telemetry is off unless you turn it on; it then goes to
`https://marshal.blackhat.uz`. See [telemetry](telemetry.md) to turn it on,
inspect it or turn it off.
