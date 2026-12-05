# Marshal

Marshal helps you plan and supervise work done by local AI coding agents. A
Marshal clarifies the goal, drafts an architecture and task plan, then workers
implement the tasks in separate Git worktrees. Independent review and a final
check happen before the result is merged.

> [!WARNING]
> In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement.
> Worktrees isolate Git changes, not system calls. Review the architecture before
> accepting it, watch the run on the Board, and stop workers with `Ctrl+X` if
> needed.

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
   until checks finish and shows a reason when something is not ready.
2. Describe your goal in the Board chat. Qualified providers use structured
   messages by default; terminal paste is the fallback.
3. Confirm the requirements, review the architecture in the browser and accept
   it. The Marshal then plans and starts the work.
4. Follow progress on the Web Board. Findings appear on the architecture
   diagram as markers; select a part, connection or area for an in-place
   popover. Filter by severity or show only places with findings. Component
   status shows whether work is built or differs from the architecture when
   results are available.
5. A fresh session performs the final check. Any qualified provider can do it;
   another implementing family is preferred. You can pin a family with
   `/marshal settings final-provider <any|codex|claude|opencode|agy>`. If no
   provider qualifies, the run pauses with the reason.

## The Board

The terminal Board is a compact control centre; the browser Web Board shows the
plan, tasks, workers, activity, requests and readiness. Its navigation, cards,
tables and controls share a consistent visual style, including on narrow
screens. You can detach from an active Board and leave work running, or choose
to quit and stop it. Task state changes follow enforced transitions; invalid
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
- [FAQ](faq.md)
- [Troubleshooting](troubleshooting.md)
- [Upgrading](upgrading.md)
- [Changelog](CHANGELOG.md)
