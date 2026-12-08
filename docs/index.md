# Marshal

Marshal helps you plan and supervise work done by local AI coding agents. A
Marshal clarifies the goal, drafts an architecture and task plan, then workers
implement the tasks in separate Git worktrees. In Auto, independent review and
a final check happen before the result reaches your branch; in Manual they run
when you ask.

> [!WARNING]
> In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement.
> A worker has its own copy of the code (a Git worktree), but it runs as you and
> can read and change other files on this computer. Review the architecture before
> accepting it, watch the run on the Board, and stop workers with `Ctrl+X` on
> the Board if needed (it asks first; press it again to stop them).

## Quick start

```bash
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
cd /path/to/project
marshal
```

On first setup, Marshal explains what it will add and commit, where workers will
start, and its host execution and telemetry settings. Declining leaves the
repository unchanged; setup without a terminal needs explicit consent.

1. Choose who plans and check provider readiness. The Board says **CHECKING**
   until checks finish and shows a reason when something is not ready. Claude
   Code, Codex, Antigravity and OpenCode can each be the Marshal; `m` changes it
   later.
2. Choose the work mode once for the project: `Shift+A` for Auto or `Shift+M`
   for Manual on the Board, or the Auto and Manual buttons on the Web Board's
   Home. Auto runs every stage and keeps every check; in Manual nothing starts
   on its own.
3. Press `Enter` to open the Marshal chat. It opens in the provider's own
   interface; `/view chat native` picks Marshal's own chat instead (`native`
   here means Marshal's own chat, not the provider's interface).
4. In Auto, describe your goal and confirm the requirements (`y`, then `Enter`).
   Press `a` to open the Web Board's **Architecture** page and review and accept
   the proposal there. In default Auto, work can start before you accept, and
   delivery needs your acceptance. In Manual (default edition), the chat is as
   free as plain Claude Code or Codex: it does plain orders itself, starts a worker when you
   ask for one, and "merge order-1" puts that order on your branch. Nothing is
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
6. A fresh session performs the final check. Any provider that is ready can do
   it; Marshal prefers one that did not build the work. To choose the provider
   yourself, use `/marshal settings final-provider <any|codex|claude|opencode|agy>`.
   If no provider can do the check, the run pauses and says why.

## The Board

The terminal Board is one short screen; the browser Web Board shows the
plan, tasks, workers, activity, requests and readiness. Its navigation, cards,
tables and controls share a consistent visual style, including on narrow
screens. Typing a sentence on the Board never stops, quits or switches
anything; every stop asks first and needs a deliberate `Enter`. `q` asks:
`Enter` detaches and leaves work running, and `s`, then `Enter`, stops
everything. Task state changes follow enforced transitions; invalid
moves are refused.

Updates show the installed and target versions and ask before installation.
Unsafe or incompatible updates are refused, and a failed install keeps the
existing binary.

## Documentation

- [Set up with your agent](SETUP-PROMPT.md)
- [Installation](installation.md)
- [Getting started](getting-started.md)
- [The Board and keys](board-and-keys.md)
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
