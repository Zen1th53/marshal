<div align="center">

# Marshal

**An open-source orchestrator for Claude Code, Codex, OpenCode, and Antigravity.**

Plan with one agent, approve the architecture, and have workers build in parallel, each in its
own Git worktree. Follow reviews and checks on a local Web Board.

[![CI](https://github.com/Zen1th53/marshal/actions/workflows/ci.yml/badge.svg)](https://github.com/Zen1th53/marshal/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Zen1th53/marshal?color=blue)](https://github.com/Zen1th53/marshal/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/Zen1th53/marshal)](https://go.dev)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL--3.0--only-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows%20(WSL2)-informational)](#requirements)
[![Status: early release](https://img.shields.io/badge/status-early%20release-orange.svg)](https://marshal.blackhat.uz)

**[Quick start](#quick-start) · [Architecture in v0.6.0](#architecture-from-code-in-v060) · [Documentation](https://marshal.blackhat.uz/docs/)**

</div>

**New in v0.6.0.** Marshal drafts the architecture from your source code and prepares the
next revision after code changes. Both run without a model. It checks architecture and code
in both directions, with exact import resolution for TypeScript, JavaScript, Python, and Go.

## Quick start

Start with a Git repository that has at least one commit and an installed coding-agent CLI
with a usable model. Sign in if your provider requires it.
[Requirements](#requirements) · [Supported agents](docs/providers.md#supported-providers)

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

The installer verifies the release checksum. If it prints a PATH command, run it in this shell.

1. Run `marshal` in your repository. The setup preview shows which configuration files Marshal
   would commit and how many uncommitted paths workers will miss. Confirm to set up the project.
2. Pick the planning agent and check readiness on the terminal Board. A new project asks
   for a work mode. Press `Shift+A` for Auto or `Shift+M` for Manual.
3. Press `Enter` on the Board's home screen to open the Marshal chat and describe what you
   want done. Press `w` from the terminal Board to open the Web Board.

[First-run walkthrough](docs/getting-started.md)

### Safety

In the default edition, workers run as your OS user with their provider's sandbox settings.
Those settings can let workers read or change files outside the worktree and use the network.
Use a dedicated project directory. Marshal refuses `/` and `$HOME` as project roots.

On the terminal Board, press `Ctrl+X` twice with a short pause to stop all workers and keep
the chat and run. In tmux with a chat or run open, press `q` then `Enter` to detach and keep
work running. To stop everything, press `q`, then `s`, wait a moment, and press `Enter`.

<details>
<summary>Essential terminal Board keys</summary>

| Keys | Action |
| --- | --- |
| `s`, then type and press `Enter` | Send a goal or message to the Marshal. The Board drops typed sentences and pasted text outside input fields. |
| `F11` | Switch between chat and the Board. |
| `y`, then `Enter` after a short pause | Confirm requirements when prompted. |
| `a` | Open the Web Board's **Architecture** page to review, comment and accept. |
| `o` | Open the waiting card, or open the review from the terminal Architecture view. |
| `c` | On the architecture card, copy the Web Board review link when available. |
| `m` / `?` | Choose the Marshal's provider / show all keys. |

</details>

<details>
<summary>Set up Marshal with Claude Code or Codex</summary>

Copy the prompt into your agent to install Marshal and check prerequisites before opening a project.

<!-- setup-prompt:start -->
````text
Set up Marshal (https://github.com/Zen1th53/marshal) on this computer. Marshal is a terminal tool that runs coding agents (Claude Code, Codex, OpenCode, Antigravity) as one team. Install it, check that everything it needs is present, fix what is safe to fix, and tell me what is left.

Rules for this job:
- Do not create a test project. Do not run `marshal init`, `marshal doctor` or `marshal` itself, and do not change any Git repository.
- Never use sudo or install system packages without first showing me the exact command and getting my yes.
- Do not sign in to anything for me, and do not read, print or copy credentials or tokens.
- Do not run `claude auth status`: it rewrites Claude Code's settings file. Use only the read-only checks below.
- Run every check from a new empty folder: cd "$(mktemp -d)"
- If your sandbox blocks network access or installing into my home folder, ask me to allow it for this job.

1. Platform. Run `uname -s`, `uname -m` and `uname -r`.
   - Supported: Linux or macOS (Darwin) on x86_64/amd64 or arm64/aarch64.
   - If `uname -r` contains "microsoft" (any case), this is Windows WSL. It must be WSL2 ("WSL2" in `uname -r`). Everything below happens inside this Linux system; tools installed on the Windows side do not count.
   - Anything else (plain Windows, another CPU): stop and tell me there is no Marshal release for it.

2. Install and set up. Run exactly:
   curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
   It downloads the release for this machine, verifies its checksum, installs `marshal` into ~/.local/bin (or $MARSHAL_INSTALL_DIR if I set it), adds that folder to PATH in my shell's startup file, checks Git and tmux (installing them with Homebrew on macOS), lists the coding agents it finds and registers the anonymous install count. It never runs sudo without a terminal to answer. If it fails, show me its last lines and stop.

3. Left to do. If the installer printed "Left to do:", go through it:
   - A PATH line: run it in this session (export PATH="$HOME/.local/bin:$PATH").
   - A sudo command (Git or tmux on Linux): show it to me and run it only after I say yes. Check `git --version` / `tmux -V` again afterwards.
   - macOS without Homebrew and no Git: ask me to run `xcode-select --install` (it opens a dialog).
   - "too old" tmux that the package manager cannot upgrade (Ubuntu 22.04 ships 3.2a): do not build it from source. Tell me I need Ubuntu 24.04 or newer, Debian 12 or newer, or a tmux built from source.
   Then `marshal version` must print a line that starts with "Marshal v".

4. Readiness. Run `marshal setup status`. It only reports and changes nothing. In this empty folder "No project is open" and "This directory is not part of a Git repository" are expected; ignore them. Tell me about any other line whose status is not READY or OPTIONAL.

5. Coding agents. For each of claude, codex, opencode and agy: run `command -v <name>` and, if found, `<name> --version`. Marshal needs at least one. Reviews and final checks use fresh sessions; another provider is preferred when available, but the same provider can be used in a new session. Do not install any of them unless I ask.
   Sign-in, read-only only:
   - codex: run `codex login status`.
   - claude, opencode, agy: there is no read-only check. Report "installed, sign-in not checked" and tell me how to sign in: Claude Code: run `claude` and use /login. OpenCode: run `opencode auth login`. Antigravity: sign in inside the Antigravity app.

6. Telemetry. Run `marshal telemetry status`. Tell me in one line: Marshal sends anonymous usage telemetry (a random install ID, a public signing key made on this computer, the version, OS and CPU type, and start and heartbeat times; never code, prompts or file paths), and `marshal telemetry disable` turns it off. Do not change it yourself.

7. Report. Finish with this short report and nothing after it:
   Marshal: <version> at <path> (PATH: ok | added to <file> | needs fixing)
   Platform: <Linux | macOS | WSL2> <cpu>
   Git: <version | missing>
   tmux: <version> (<ok | too old | missing>)
   Agents: <name: version, signed in | not signed in | sign-in not checked>, one per installed agent; "none found" if none
   Fixed: <what you changed, or "nothing">
   Needs you: <one line per remaining step, or "nothing">
   Telemetry: <on | off> (marshal telemetry disable turns it off)
   Next, check the installed version with `marshal version`, then open a Git repository with `cd /path/to/your/repository && marshal`.
````
<!-- setup-prompt:end -->

</details>

<p align="center">
  <img src=".github/assets/web-work.png" alt="Marshal Web Board showing run stages, four tasks marked building, and three active Codex and Claude Code workers." width="100%">
</p>

## Architecture from code in v0.6.0

- **Draft the structure.** `marshal architecture create` prints directory groups, dependencies,
  and file counts. In the default edition, opening the architecture with the Marshal chat
  running also generates a pending draft when the project has source and no architecture is
  accepted or waiting. You can accept the structure as generated or have the agent describe it.
- **Revise after code changes.** In the default edition, `marshal architecture sync` preserves
  existing grouping and descriptions, updates dependencies and file counts, and proposes parts
  for unowned source. It lists new uses with their import sites. Use `--allow from:to` to approve
  a use and `--register` to submit a changed, valid revision once all new uses are decided and no
  draft is waiting. You still accept the revision in review.
- **Check both directions.** In the default edition, `marshal architecture check` checks a commit
  against the accepted architecture without a model. Under the compiled rules, undeclared uses
  and parts that lose their last owned source file are drift. Proven unused dependencies appear
  under **Out of date** and leave the check status unchanged. Symbol anchors survive line shifts and
  flag renamed or deleted symbols.

New drafts and revisions use exact import resolution for **TypeScript and JavaScript**
(project settings, aliases, workspaces, and package import and export maps), **Python**
(package and namespace layouts and repository-backed search paths), and **Go** (modules,
workspaces, replacements, and build constraints). Previously accepted architectures keep
their legacy rules until you accept a revision. [Architecture workspace](docs/architecture-workspace.md)

### Measured accuracy

The v0.6.0 evaluation compared part-level dependency edges on nine public repositories and two
holdouts. Reference graphs were built independently with the Go command, the TypeScript compiler,
and Python's `ast` with file-system resolution cross-checked with Grimp, then reconciled against
the toolchains.

| Set | Repositories | Part-level result |
| --- | --- | --- |
| Go | cobra, etcd, kubernetes | Precision **1.0000**, recall **1.0000**, zero silent misses |
| TypeScript and JavaScript | express, nest, vscode | Precision **1.0000**, recall **1.0000**, zero silent misses |
| Python | requests, django, home-assistant-core | Precision **1.0000**, recall **1.0000**, zero silent misses. One import requiring an optional wheel was counted as unknown. |
| Holdout | `vuejs/core` | Zero wrong edges and zero silent misses. Two workspace imports were flagged because build output was absent. |
| Holdout | `python-poetry/poetry` | Matched all **1,118** Grimp edges after two reference targets were corrected against CPython for a namespace package. |

The measurements cover static imports in these repositories. Marshal reports unresolved
imports as unknown, including computed targets or runtime search paths it cannot establish.
If no rule fails and some are unknown, the check returns **PARTIAL**. Describe HTTP, queue,
and database connections separately. Languages without an import reader get ownership
checks. [v0.6.0 release notes](release/RELEASE_NOTES_0.6.0.md)

## How it works

Marshal runs the agent CLIs you already use. If you coordinate agents across terminals, Marshal
manages the worktrees and keeps the task plan, reviews, and verification tied to the run.
Marshal only pushes when you ask.

### Auto

1. **Agree on the scope.** Give the planning agent, called the *Marshal*, your goal. In the
   default edition, confirm your requirements. Marshal approves the imported task plan and
   starts workers while the architecture is in review. In the governed edition, you approve the plan.
2. **Build in worktrees.** Each task has a file scope, acceptance criteria, and a check.
   Workers hand in changes from separate Git worktrees and branches. Eligible tasks run in
   parallel within provider and global limits. Governed tasks in an approved plan share an
   execution base and merge in order.
3. **Review and verify.** Before a hand-in can merge, its task checks must pass and the Marshal
   must review it. By default, a separate session reviews the diff and a fresh session checks
   the integrated result. Marshal records the final verifier's provider and commit, plus the
   observed model in the default edition. An approved checks-only policy in the default edition
   reruns the approved checks on the integrated commit before delivery.
4. **Deliver to your branch.** In the default edition, delivery requires your architecture
   acceptance and an integrated result that passes conformance. Review missing ownership and
   dependencies under **Architecture** on the Web Board. Marshal delivers to the project's base branch.
   In the default edition with architecture enforcement enabled, drift introduced by the
   run can block hand-in, merge, or delivery.

For independent review and the final check, Marshal prefers a different provider from the
builder and can fall back to a fresh session of the same provider. [Run lifecycle](docs/how-it-works.md)

### Manual

In the default edition, give the Marshal direct orders in chat or ask it to start a worker
in its own worktree. Request architecture, review, merge, and final checks as needed. Merging
the last hand-in can put unreviewed work on your branch without a separate final check. The
governed edition uses explicit commands and requires review and a passing final check before
delivery. [Working in Manual](docs/getting-started.md#working-in-manual)

## Features

- **Project memory.** Owner-confirmed decisions, requirements, and preferences carry across
  sessions. In the default edition, the accepted project contract decides which records bind
  workers. The governed edition puts these records in the binding worker brief. Agents can
  recall relevant context over local MCP.
  [Memory and MCP](docs/memory-and-mcp.md)
- **Provider limits.** The Web Board's Team view shows reported quota by model group and
  time window, with reset times when available. If a limit pauses work, the Board shows
  recovery options. [Handling provider limits](docs/providers.md#handling-provider-limits-and-failover)
- **Run controls.** Follow tasks, workers, readiness, and pending decisions on the terminal
  Board or the Web Board. Inspect and filter findings on the architecture diagram.
  [Board controls](docs/board-and-keys.md)

## Web Board

Press `w` from the terminal Board to open the local Web Board with a one-use link. For a
terminal-only workflow, use the shortcuts in the [keyboard guide](docs/board-and-keys.md).
Press `a` on the terminal architecture card to open the Web Board's **Architecture** section,
where you can inspect, comment on, and accept the proposal.

<table>
  <tr>
    <td width="40%">
      <img src=".github/assets/web-team.png" alt="Team view showing provider roles, models, reported quota windows, and reset times." width="100%">
      <br><sub><b>Team</b> · Roles and provider limits</sub>
    </td>
    <td width="40%">
      <img src=".github/assets/web-architecture.png" alt="Architecture review showing proposed parts grouped by area, dependency arrows, and an Accept architecture button." width="100%">
      <br><sub><b>Architecture</b> · Proposal diagram, comments, and acceptance</sub>
    </td>
    <td width="20%">
      <img src=".github/assets/web-phone.png" alt="Work view at phone width showing task progress and bottom navigation." width="100%">
      <br><sub><b>Mobile</b> · Task progress</sub>
    </td>
  </tr>
</table>

### Keep runs going without a terminal

Plain `marshal` runs in tmux. Closing the terminal window detaches while the chat and
workers keep running. Run `marshal` again from the same repository to return.

Use `marshal serve` to host the project independently of either Board. From another terminal
in the same project, attach the terminal Board with `marshal tui --serve-host` or get a Web
Board link with `marshal board`. A governed host issues links only after its worker socket
isolation test passes. Work continues while the host runs, even with both Boards closed.
[Host mode](docs/getting-started.md#running-without-a-terminal-attached)

## Requirements

| Requirement | Details |
| --- | --- |
| Platform | Linux or macOS on amd64 or arm64. On Windows, install and run inside WSL2. |
| Tools | Git and tmux 3.3a or newer. |
| Coding agent | At least one installed CLI with a usable model. Antigravity workers require Linux and the default edition. |

Marshal is free and uses your own provider accounts where required. It keeps project state
in `.marshal/`, which setup adds to `.git/info/exclude`.

Run `marshal doctor` in your project to check local setup. To verify a provider with a model
call, press `4` on the Board, select the provider, then press `v` and `Enter`.

From the source checkout, run `go build -o marshal ./cmd/marshal` for the default edition
or `go build -tags governed -o marshal ./cmd/marshal` for the governed edition. The governed
edition adds OS confinement and runs workers on Linux. [Installation and source builds](docs/installation.md)

### Telemetry

Published releases enable anonymous install and usage telemetry by default. Source builds
skip the production endpoint by default. Run `marshal telemetry disable` to opt out, or use
this command to skip install registration and keep telemetry off.

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | MARSHAL_CLOUD_ENDPOINT=off sh
```

Telemetry sends a random install ID, a locally generated public signing key, version, OS, architecture, run mode, and event metadata such as start and heartbeat times. It never sends code, prompts, paths, or commands. [Telemetry fields and controls](docs/telemetry.md)

## Documentation

- [Setup prompt](docs/SETUP-PROMPT.md) · [Installation and updates](docs/installation.md) · [Getting started](docs/getting-started.md) · [How a run works](docs/how-it-works.md)
- [Architecture workspace](docs/architecture-workspace.md) · [Memory and MCP](docs/memory-and-mcp.md) · [Board and keyboard shortcuts](docs/board-and-keys.md)
- [Providers](docs/providers.md) · [Configuration](docs/configuration.md) · [FAQ](docs/faq.md) · [Troubleshooting](docs/troubleshooting.md)
- [Changelog](docs/CHANGELOG.md) · [Upgrading](docs/upgrading.md)
- [Problem reports and crash reports](docs/bug-reports.md): `marshal report`, what it holds and never holds, and automatic crash reports

## Contributing

Issues and pull requests are welcome. Material external contributions require a contributor
assignment agreement before merge. [Contribution guide](.github/CONTRIBUTING.md)

## License

Marshal is licensed under the GNU Affero General Public License v3.0 (**AGPL-3.0-only**).
Commercial licensing is also available.
[License](LICENSE) · [Licensing terms](docs/legal/LICENSING.md) · [Commercial licensing](docs/legal/COMMERCIAL-LICENSING.md) · [Third-party notices](docs/legal/THIRD_PARTY_NOTICES.md)
