# Marshal

Marshal coordinates AI coding CLIs from a terminal UI and a local Web Board.
One agent plans the work, workers build in separate Git worktrees, and you
follow the run and review the architecture on the Board.

> [!WARNING]
> In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement.
> A worker has its own copy of the code (a Git worktree), but it runs as you and
> can read and change other files on this computer. Review the architecture before
> accepting it, watch the run on the Board, and use **Stop** by pressing `Ctrl+X` or `Shift+X` twice on the Board if needed.

## Quick start

First install and sign in to Claude Code, Codex or Antigravity, one of which leads the work; Marshal needs Git and one of them (see [Installation](installation.md)).

```bash
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
cd /path/to/project
marshal
```

On first setup, Marshal explains what it will add and commit, where workers will
start, and its host execution and telemetry settings. Declining leaves the
repository unchanged; setup without a terminal needs explicit consent.

1. Check provider readiness. The Board says **CHECKING** until checks finish and
   shows a reason when something is not ready. Marshal chooses who plans by
   itself from the signed-in providers with room; Claude Code, Codex or Antigravity
   can be the Marshal (in the governed edition Antigravity's chat does not start
   yet). OpenCode can run worker tasks. To switch later, choose
   **Change the Marshal** from **Ctrl+K**.
2. Choose the work mode once for the project: `m` or `M` for Manual
   on the Board, or the Manual button on the Web Board's Home. Auto is locked in
   1.1.0 and comes back soon. When it is open, Auto runs the stages and checks in the approved plan. In Manual,
   each stage runs when you ask.
3. Marshal opens in the [Console](console.md): write to the Marshal in the line
   at the bottom. `/view board` shows the Board.
4. In Auto, describe your goal and confirm the requirements (`y`, then `Enter`).
   Press **Ctrl+K**, then `architecture`, to open the Web Board's **Architecture** page and review and accept
   the proposal there. Default Auto approves the imported plan and can start
   work while you review the architecture. If the plan reduces guarantees,
   Marshal asks you once before approving. In Manual (default edition), the chat is as
   free as plain Claude Code or Codex: it does plain orders itself, starts a worker when you
   ask for one, and "merge order-1" merges that order (the last task of the run puts the work on your branch). Nothing is
   forced, and nothing is pushed unless you ask
   ([Working in Manual](getting-started.md#working-in-manual)). In the governed
   edition the Marshal tells you which command to type
   ([Manual planning](how-it-works.md#manual-planning)).
5. Follow progress on the Board, or press `w` to open the Web Board (no browser
   tab opens by itself). Findings appear on the architecture
   diagram as markers; select a part, connection or area for an in-place
   popover. Filter by severity or show only places with findings. Component
   status shows whether work is built or differs from the architecture when
   results are available. Scroll, zoom and pan every diagram with the mouse,
   keyboard or touch ([controls](board-and-keys.md#moving-around-a-diagram)).
6. In Auto, delivery requires a passing final check. In the default edition,
   it also requires your architecture acceptance and your **Deliver** on the
   run's final card. By default, a fresh model
   session checks the integrated result. Marshal prefers a provider that did
   not build the work. To choose one, use
   `/marshal settings final-provider <any|codex|claude|opencode|agy>`.
   If a model is required and no provider can check, the run pauses and says why.

## The Board

The terminal Board is one short screen; the browser Web Board shows the
plan, tasks, workers, activity, requests and readiness. Both Boards have a
light theme. Eligible workers run in parallel up to the global and provider
caps. Manual builds, reviews, merges, final checks and delivery attempts show
their status and deadline. Both Boards offer **Stop** and **Continue**.

Press `q` for the quit prompt.
`Enter` leaves this terminal and work keeps running. Task state changes follow enforced transitions; invalid
moves are refused.

Updates show the installed and target versions and ask before installation.
Unsafe or incompatible updates are refused, and a failed install keeps the
existing binary.

## Documentation

- [Set up with your agent](SETUP-PROMPT.md)
- [Installation](installation.md)
- [Getting started](getting-started.md)
- [The Board and keys](board-and-keys.md)
- [The Console](console.md)
- [Providers](providers.md)
- [How a run works](how-it-works.md)
- [Memory and MCP](memory-and-mcp.md)
- [Configuration](configuration.md)
- [Telemetry](telemetry.md)
- [Problem reports and crash reports](bug-reports.md)
- [FAQ](faq.md)
- [Troubleshooting](troubleshooting.md)
- [Upgrading](upgrading.md)
- [Changelog](CHANGELOG.md)
