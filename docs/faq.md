# FAQ

## How is this different from running Claude Code or Codex directly?

You still use them, through their own CLIs. Marshal adds what a single agent
session lacks: an architecture you accept, a separate worktree per task,
independent review, a final check before the result reaches your branch, and
one Board to watch it all. Auto is locked in 1.1.0 and comes back soon. When it
is open, Auto runs the checks required by the approved plan.
In default Auto, Marshal asks once if the plan reduces guarantees. Delivery
requires your architecture acceptance and a passing final check. In default
Manual, request reviews and final checks when you need them.
Review and final checks use fresh sessions; another provider is preferred when
available, but the same provider can be used in a new session.

## Can I just tell it what to do, without the whole pipeline?

Yes. Choose **Manual** when the project asks for the work mode (`m` or `M`).
In the default edition the Marshal chat is then as free as plain Claude Code or
Codex: it keeps the provider's own tools and permission prompts and does plain
orders itself ("fix this line", "run the tests", "commit"). Ask for a worker
when you want one; worker orders for one goal join one run, and several build side by
side. "merge order-1" merges an order, and the last task to merge puts the work on your branch. Asking for one function
(architecture, tasks, build, review, merge, final check, close) runs just that.
Nothing is forced, and nothing is pushed unless you ask. See
[Working in Manual](getting-started.md#working-in-manual). Auto mode and the
governed edition keep their checks.

## Which agent can be the Marshal?

Claude Code, Codex or Antigravity. In the governed edition Antigravity's chat does not start yet. OpenCode is available for worker tasks.
Marshal picks the planner at first start. To change it later, choose **Change the Marshal** from **Ctrl+K**. Choose the model with
`/model select <provider> <model>`. See [Providers](providers.md#choosing-the-marshal).

## Do I need a browser?

Use the terminal Board to follow the run. Architecture review, comments
and acceptance use the Web Board. Press `w` for the Web Board or choose **Architecture** from **Ctrl+K** to go
straight to the review. If the terminal has no display, open the
one-use link in a browser. [Opening a review over SSH](troubleshooting.md#the-architecture-opened-but-no-browser-appeared)

## I typed on the Board and nothing happened. Why?

Every letter on the Board is a key, so typed text is dropped: a sentence never
stops, quits or switches anything. Press `s` first to write to the Marshal, or
open the chat with `Enter`. For the stop and confirmation keys, see
[Stop and Continue](board-and-keys.md#stop-and-continue).

## Does Marshal send my code anywhere?

No. Your code goes only to the providers you choose, through their CLIs.
Marshal's own anonymous telemetry is off unless you turn it on. When on, it sends a random installation ID, a public
signing key made on your computer, the version, OS/architecture, and start and heartbeat times, never code, prompts,
paths or commands.
Turn it off with `marshal telemetry disable` or `MARSHAL_CLOUD_ENDPOINT=off`.
Exactly what telemetry sends, field by field, is on the [Telemetry](telemetry.md) page.

After a crash, Marshal asks once whether to send anonymous crash reports.
They hold only the kind of failure, versions, OS and the names of Marshal's
own functions, never code, paths or messages, and they are separate from
telemetry. See [Problem reports and crash reports](bug-reports.md).

## What does it cost?

Marshal is free. Agents run on your existing provider accounts and plans.

## Which platforms?

Linux and macOS. Prebuilt, checksum-verified binaries for amd64 and arm64
(Apple Silicon included); the one-line install picks the right one. On Windows,
run it inside **WSL2** — the Linux binary installs and runs there as usual.
There is no native Windows build.

In the standard release, workers run on your host in Git worktrees on Linux
and macOS (amd64 and arm64). Antigravity (`agy`) workers run on Linux only.
Builds compiled with `-tags governed` (the governed edition) add Marshal's own
confinement around workers. Those run on Linux only, on amd64 and arm64. On
macOS a governed build can only plan and review; use the default edition there.

## Is it production-ready?

It is still young. Expect rough edges and read what you
accept. When something breaks, run `marshal report` and attach the file to
an issue; see [How do I report a problem?](#how-do-i-report-a-problem)

## How do I report a problem?

Run `marshal report` in a terminal. It works even when the Board will not
open, from any folder, offline and with telemetry off. It saves a scrubbed
Markdown report, shows you every byte, then opens a prefilled GitHub issue
(`g`), copies it (`c`) or just keeps the file (`f`). Marshal sends nothing
itself. In the Board, `/report` does the same; on the Web Board it is
Settings → Report a problem. What is in a report and what never is:
[Problem reports and crash reports](bug-reports.md).
