# v0.4.13

A patch for 0.4.12: what its live trials and three reviews found.

## Fixed

- **Auto no longer returns a finished task because of its test.** A task that
  only added the test of a new function was returned twice and the run
  paused, when that function's part shares its file with other parts. A file
  that several parts name now belongs to each of them. A use the architecture
  has no link for is still returned, and the reason names the file, the use
  and the missing link.
- **A revised architecture can be accepted in the terminal.** The card of a
  revision kept the review of the one before it, so `o`, `Enter`, `Enter`
  never accepted it. Each revision's card now has its own review.
- **The Marshal chat opens empty.** Marshal sent `Hello.` into a new chat as
  if you had typed it. It now sends nothing: the chat waits for your first
  message, in Auto and in Manual.
- **In Auto the Marshal chat keeps up with the run.** The chat could say that
  no worker had started while the Board showed workers running. The Marshal
  is now told when the run starts and when it pauses and why. A run that
  pauses again for the same reason tells the Marshal to come to you instead
  of resuming again.
- **Every question on the Board shows its keys.** In a narrow pane "Stop
  everything?" was cut before the key that confirms it. Each quit, stop,
  retry and `y` question now names its keys first, and a long line wraps
  instead of being cut.
- **A review is not a stall.** While the Marshal reviewed or checked a task
  whose worker had finished, the Board said "NOT RUNNING · 0 workers" and
  advised a stop and resume. The header now names the step (`REVIEWING`).
- **A Manual order is delivered to the branch you are on (default edition).**
  It went to the branch the project was set up on while the reply said "your
  branch", and on a branch with commits of its own every build was refused.
  The reply now names the branch. An order also survives an amend, a rebase
  or a `pull --rebase` on your branch; only a real conflict stops it.
- **A Manual order without files may add new top-level files and folders**,
  in folders with non-ASCII names too. A returned hand-in says why in the
  build reply, and a merge stopped by a file of yours names that file.
- Manual: nothing is asked after a merged order; requirements confirmed in
  the chat close their card on the Board.
- Reopening Marshal after `q` and `Enter` puts the keys back in the open
  chat. The line printed after a detach names the command that returns. Home
  offers a provider check only for the provider you chose as the Marshal.
  Activity shows the latest event.

## Security

- **"Allow for this session" (`A`) covers only what you saw** (Marshal's own
  chat, Manual). One `A` on a file write allowed every later write anywhere,
  and one on `/bin/sh -c`, `find` or `go run` every later payload. It now
  covers a file tool inside the project (never agent or tool configuration),
  a fetch on the same host, and a plain command by its first two words.
  Wrappers and interpreters in any spelling ask each time, and so does every
  Git command that is not a read (`git clean`, `git restore`, `git pull`).
- **Typing on the Board cannot run a card.** A sentence that starts with `o`
  focused a waiting card, and an `Enter` a moment later ran it; "ok" dropped
  a waiting change. The paused card's `Enter` and the change card's `Enter`
  and `k` now ask first.
- **The second `Ctrl+X` must be deliberate.** A held key or a double tap
  stopped every worker. The second press counts only a moment after the
  first, within ten seconds, while the question is still shown.
- **Manual: requests from the architecture page are not typed into your
  chat** as if you had written them. They wait in the Marshal's inbox until
  you next speak to it.
- **An order without files leaves agent and tool configuration alone in any
  folder** (`CLAUDE.md`, `AGENTS.md`, `.mcp.json`, hook and CI folders), not
  only at the top level. Name such a file in the order to change it.
- **An OpenCode Marshal chat is kept off Marshal's own state**: `sqlite3`,
  `tmux` and Marshal's database, knowledge, backups and architecture folders
  are denied to it, as they are to the other providers' chats.
- The trust-screen helper presses a key only on the trust question's own
  menu. Repairing the state folder never follows a link, also on Linux
  kernels before 6.6. The governed edition no longer suggests accepting a
  task without review.

## Still open

- **OpenCode and Antigravity as the Marshal in Auto (default edition).** These
  chats start under the provider's own permission modes and are not made
  read-only, as the Claude Code and Codex chats are. Marshal keeps them off
  its own state, but nothing in your project is denied to them: their edit
  and shell tools follow the provider's own settings and prompts. A project
  file that changes while the chat is open and no run executes is shown on
  the Board as a decision to keep or undo. Choose Claude Code or Codex as the
  Marshal when the Marshal chat must not be able to change the project.
