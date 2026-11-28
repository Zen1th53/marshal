# FAQ

## How is this different from running Claude Code or Codex directly?

You still use them, through their own CLIs. Marshal adds what a single agent
session lacks: an architecture you accept, a separate worktree per task,
independent review, a final check before merge, and one Board to watch it all.
Review and final checks use fresh sessions; another provider is preferred when
available, but the same provider can be used in a new session.

## Does Marshal send my code anywhere?

No. Your code goes only to the providers you choose, through their CLIs.
Marshal's own anonymous telemetry sends a random installation ID, version,
OS/architecture, mode and timestamps, never code, prompts, paths or commands.
Turn it off with `marshal telemetry disable` or `MARSHAL_CLOUD_ENDPOINT=off`.
Exactly what telemetry sends, field by field, is on the [Telemetry](telemetry.md) page.

## What does it cost?

Marshal is free. Agents run on your existing provider accounts and plans.

## Which platforms?

Linux and macOS. Prebuilt, checksum-verified binaries for amd64 and arm64
(Apple Silicon included); the one-line install picks the right one. On Windows,
run it inside **WSL2** — the Linux binary installs and runs there as usual.
There is no native Windows build: the TUI requires tmux, which has no native
Windows build.

In the standard release, workers run on your host in Git worktrees on Linux
and macOS (amd64 and arm64). Antigravity (`agy`) workers run on Linux only.
Builds compiled with `-tags governed` use Linux bubblewrap and an amd64 socket
supervisor; their workers need Linux amd64. On macOS or Linux arm64 those
builds can plan and review, but stop when a governed task would start.

## Is it production-ready?

It is still early (v0.4.4). Expect rough edges, read what you accept, and
[open an issue](https://github.com/Zen1th53/marshal/issues) when something
breaks.
