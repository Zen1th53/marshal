<div align="center">

# Marshal

**One architecture and one memory for every AI coding agent on your project.**

Marshal is an open-source tool with a terminal UI and a local Web Board for coordinating
Claude Code, Codex, OpenCode, and Antigravity. One agent plans the work, workers build in
separate Git worktrees, and you follow the run and review the architecture on the Board.

[![CI](https://github.com/Zen1th53/marshal/actions/workflows/ci.yml/badge.svg)](https://github.com/Zen1th53/marshal/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Zen1th53/marshal?color=blue)](https://github.com/Zen1th53/marshal/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/Zen1th53/marshal)](https://go.dev)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL--3.0--only-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows%20(WSL2)-informational)](#requirements)
[![Status: early release](https://img.shields.io/badge/status-early%20release-orange.svg)](https://marshal.blackhat.uz)

**[Why Marshal](#why-marshal) · [Quick start](#quick-start) · [Architecture from code](#architecture-from-code) · [Scale and accuracy](#scale-and-accuracy) · [Documentation](https://marshal.blackhat.uz/docs/)**

</div>

## Why Marshal

Each coding agent starts from zero. Claude Code does not know what Codex decided yesterday,
no agent holds the whole structure of the project, and every new session learns your rules
again. Marshal gives all of them the same two things, kept in your project and under your control.

### One architecture for the whole project

- **Created from the code.** Marshal reads the imports of your Go, Python, and
  TypeScript/JavaScript sources and drafts the project's architecture: the parts, the files
  each part owns, and which part uses which. The draft is computed without a model.
- **Accepted by you.** You review the drawing on the Web Board, full screen if you like,
  leave comments on parts, and select **Accept architecture**. Nothing becomes the
  architecture until you accept it.
- **Kept true.** Every goal proposes a revision that shows what it adds, changes, and removes.
  `marshal architecture check` compares a commit with the accepted architecture and reports
  drift: a use nobody declared, or a part that lost its code.
- **Measured.** On 14 pinned open-source repositories, Marshal v0.7.3 resolved 98,788 of
  100,778 single imports (98.03%). What it cannot resolve it reports as unknown.
  [Results by repository and language](#scale-and-accuracy)

### One memory for every provider

- **Shared across agents.** Project memory lives in the project (`.marshal/state.db`), not in
  one provider's session. A decision recorded while Claude Code planned is there when a
  Codex, OpenCode, or Antigravity worker builds the next task.
- **Confirmed by you.** Marshal keeps the requirements, decisions, and preferences you
  confirmed, with the outcomes of earlier tasks. A record does not bind anyone just because
  it exists: what it can do depends on its state and on who confirmed it.
- **Recalled where the work happens.** Agents recall the relevant records over Marshal's
  local MCP server. You read and search the same memory on the Web Board's **Memory** page
  or with `/memory` in the terminal.
- **Local.** Memory stays in a folder that is private to your account. Ordinary chat
  messages are not turned into memory suggestions.

```mermaid
flowchart LR
    You([You]) -->|goal, Accept| M[Marshal]
    M --- A[(Accepted architecture)]
    M --- P[(Project memory)]
    M --> C[Claude Code]
    M --> X[Codex]
    M --> O[OpenCode]
    M --> G[Antigravity]
    C & X & O & G -->|hand-ins from separate worktrees| R[Review and final check]
    R -->|delivery| B[Your branch]
```

### What you get

| | |
| --- | --- |
| **Any mix of providers** | The planner, builders, reviewer, and final checker can each be a different CLI. Marshal prefers a reviewer from a different provider than the builder. |
| **Parallel work without collisions** | Every task has its own Git worktree and branch, a file scope, acceptance criteria, and a check. |
| **Auto or Manual** | Auto takes a goal to delivery and asks you for the requirements and the architecture. Manual follows your orders in chat. |
| **Your machine, your branch** | Marshal runs the CLIs you already installed and only pushes when you ask. |
| **Tried on large code** | Goals were delivered on Kubernetes (32,119 tracked files). |

## New in v0.8.0

- **Marshal builds Marshal.** Since v0.7.15 every release was ordered, built in parallel by Codex and agy workers and merged through Marshal in Manual mode. Marshal starts every build you order, a worker's brief names the whole write scope, and a leftover git lock no longer stops a run.
- **Marshal works with the providers and models you choose.** `/marshal reassign <task> <provider> [model] [effort]`, or name the worker in a chat order; the choice is kept, never replaced silently, and shown on the task, the lane and the Web Board.
- **The Codex account you start Marshal with is the one it uses** (`CODEX_HOME`), for limits, workers and the planner; `/marshal settings codex-home` chooses another.
- **The Marshal's own model is a setting** (`marshal-model`, `marshal-effort`, `[m]` on the Board).
- **Manual merging is plain:** the whole reason for a refused merge, clean same-file merges without a rebuild, and `/marshal edit <task> check <command>`.

## New in v0.7.11

- **Manual builds are not thrown away after 15 minutes.** A build has 60 minutes (`/marshal settings manual-build-minutes`), keeps its work when it reaches the limit, and building again continues from it.
- **Manual is no longer one build at a time.** Tasks of one run build side by side, and merge, drop and reassign of other tasks run at once.
- **`/marshal stop` stops the running build at once**, and the Board names the stop key while something builds.

## New in v0.7.10

- **Manual: change the work without starting over.** `/marshal drop`, `/marshal files`, `/marshal criteria`, `/marshal note` and `/marshal after` edit or remove a task; "stop planning" cancels a plan in progress; closing a run in which nothing was built just closes it.
- **Workers run their own tests** (default edition): the task's checks and ordinary build and test commands need no approval. This is a convenience, not a security boundary.
- **The chat knows what you did on the Board**, carries orders up to 24,000 bytes, and `Enter` on a task row shows the whole task.
- **Project memory you can rely on.** Confirming a record no longer strands an Accept, an unconfirmed record is a suggestion and never blocks delivery, the Marshal can propose a correction of a confirmed rule, and a key typed in the chat is not stored.
- **Your tmux servers are left alone.** Marshal no longer looks into tmux servers it did not start.

## New in v0.7.9

- **Web Board fixes.** One rule for provider limits everywhere, locked settings say why, an applied setting shows at once, and the architecture review has one Full screen control and a help button.

## New in v0.7.8

- **No study at start.** Marshal no longer sizes or indexes your project when it opens. The search index is built the first time a function needs it.
- **Web Board redesigned.** Settings are grouped, named and explained, with one review-and-apply step. Team, Work, Memory, Activity and Home are easier to read, and the phone header is compact.

## New in v0.7.7

- **Full-screen architecture.** The architecture review has a Full screen control (`f`, Esc to leave) that covers the whole browser window, on the Board and on its own page.

## New in v0.7.6

- **Marshal always opens.** A folder that is not a Git project, or one too large for the start-up size check, opens the Board with a notice instead of a refusal screen.

## New in v0.7.5

- Quitting Marshal while an architecture revision waits for Accept no longer withdraws it. After the
  next start the same revision is offered again and the planner chat resumes, also when the chat
  window ends first.
- In Auto, an approval the planner answers is applied and the run continues by itself.
- A final check on a very large repository continues instead of stopping, and a worker checkout's
  copy of the search index is removed when the checkout is cleaned up.
- Checkpoints share unchanged files, so they take much less disk.

## New in v0.7.4

- Large repositories: project files are read within the time limit, and the search index is much
  smaller and no longer blocks queries. It rebuilds once after you upgrade.
- Accepted architectures over 128 KiB are read instead of refused.
- `MARSHAL_WEB_OPEN=0` also keeps the architecture tab closed.

## New in v0.7.3

- `/marshal close` always answers, and a second close closes without delivering.
- Auto says what it is waiting for and keeps building while delivery waits for your Accept.
- Without a coding CLI, the first run shows one clear install screen. `marshal doctor` says
  NOT SET UP before a project is set up.
- Old decision cards no longer hide the live one, and Activity lines wrap.

## New in v0.7.2

- If Marshal is killed, run `marshal` again in the project. Uncommitted work of interrupted builds
  stays in their checkouts. An Auto run continues by itself; Manual waits for you.
- When a reviewer or the final checker cannot run, Marshal moves the check to another provider.
  If none is left, the run pauses and the Board lists what you can do.
- Manual keeps the worker tasks of one goal in one run. `/marshal return <task> <reason>` sends a
  hand-in back, and `/marshal close` on a paused run closes it without delivering.
- Press `a` or `A` for Auto, `m` or `M` for Manual when the Board asks for a work mode.

## New in v0.7

- The terminal and Web Boards have a new layout and a light theme. Choose **Light** on the
  Web Board or use `/marshal settings display-theme light` for the terminal.
- Review the drawing, leave comments, and select **Accept architecture** in the Web Board's
  **Architecture** section.
- Eligible workers run in parallel by default, within a global cap and a cap for each provider.
- Each Manual build, review, merge, final check, and delivery attempt shows its status and
  deadline. Press `Shift+X` on the terminal Board or choose **Stop** in the Web Board to stop it.
- Default Auto approves the imported plan itself and asks you once if the plan reduces
  guarantees. Delivery still requires your architecture acceptance and a passing final check.
- Chat leaves out internal memory requests, and ordinary messages are excluded from memory suggestions.

[v0.7.0 release notes](release/RELEASE_NOTES_0.7.0.md) · [v0.7.1 release notes](release/RELEASE_NOTES_0.7.1.md) · [v0.7.2 release notes](release/RELEASE_NOTES_0.7.2.md) · [v0.7.3 release notes](release/RELEASE_NOTES_0.7.3.md) · [v0.7.4 release notes](release/RELEASE_NOTES_0.7.4.md) · [v0.7.5 release notes](release/RELEASE_NOTES_0.7.5.md) · [v0.7.6 release notes](release/RELEASE_NOTES_0.7.6.md) · [v0.7.7 release notes](release/RELEASE_NOTES_0.7.7.md) · [v0.7.8 release notes](release/RELEASE_NOTES_0.7.8.md) · [v0.7.9 release notes](release/RELEASE_NOTES_0.7.9.md) · [v0.7.10 release notes](release/RELEASE_NOTES_0.7.10.md) · [v0.7.11 release notes](release/RELEASE_NOTES_0.7.11.md) · [v0.7.12 release notes](release/RELEASE_NOTES_0.7.12.md) · [v0.7.13 release notes](release/RELEASE_NOTES_0.7.13.md) · [v0.7.14 release notes](release/RELEASE_NOTES_0.7.14.md) · [v0.7.15 release notes](release/RELEASE_NOTES_0.7.15.md) · [v0.7.16 release notes](release/RELEASE_NOTES_0.7.16.md) · [v0.8.0 release notes](release/RELEASE_NOTES_0.8.0.md) · [v0.8.1 release notes](release/RELEASE_NOTES_0.8.1.md) · [v0.8.2 release notes](release/RELEASE_NOTES_0.8.2.md) · [v0.8.3 release notes](release/RELEASE_NOTES_0.8.3.md)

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
   for a work mode. Press `a` or `A` for Auto, `m` or `M` for Manual.
3. Press `Enter` on the Board's home screen to open the Marshal chat and describe what you
   want done. Press `w` to open the Web Board or `a` to go to **Architecture**.

Opening Marshal does not read or index your project. The project index and file digests are
built only when a function needs them (the architecture, the planner's context read for a goal,
a knowledge query, delivery verification), and the Board shows their progress.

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
  <img src=".github/assets/web-work.png" alt="Marshal v0.7.2 Web Board Work page for an inventory project: run stages, five tasks (two building, one in review, one sent back for rework, one waiting on its dependencies) and the Claude workers running them." width="100%">
</p>

## Architecture from code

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

Marshal reports imports it cannot resolve as unknown. A check with unknowns and no failing
rule returns **PARTIAL**. Describe HTTP, queue, and database connections separately.
Languages without an import reader still get ownership checks.
[Architecture accuracy benchmark](docs/architecture-accuracy.md)

## How it works

Marshal runs the agent CLIs you already use. If you coordinate agents across terminals, Marshal
manages the worktrees and keeps the task plan, reviews, and verification tied to the run.
Marshal only pushes when you ask.

### Auto

1. **Agree on the scope.** Give the planning agent, called the *Marshal*, your goal. In the
   default edition, confirm your requirements. Marshal approves the imported task plan and
   starts workers while the architecture is in review. If the plan reduces guarantees, confirm
   the prompt first. In the governed edition, you approve the plan.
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
   acceptance and a passing final check on the integrated result. Review missing ownership and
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

## Scale and accuracy

The largest repository on which goals were delivered was Kubernetes, with 32,119 tracked files (goal 1 was delivered without a restart in the v0.7.5 live trial; in v0.7.4 one of two goals needed a restart). Larger repositories were not tried.

In Marshal v0.7.3, static import and file-ownership scores were exact on 7 of 13 repositories with dependency scores, out of 14 pinned repositories (Go 3 of 4, Python 2 of 5, JavaScript/TypeScript 2 of 4, and Rust had one coverage-only repository). Three of the exact results had 1 to 3 edges. Part-edge scores are coarse: counted import by import, Marshal resolved 98,788 of 100,778 imports that the reference resolved (98.03%; 94.99% without Kubernetes), from 85.52% (Vite) to 100%. Marshal itself marked 11 of 14 drafts PARTIAL (not fully decided). The architecture benchmark was not re-measured because the import resolvers did not change in v0.7.4.

| Repository | Benchmark source files (v0.7.3) | Part graph exact? | Part-edge recall / precision | Single-import recall | Live trial v0.7.3 | Live trial v0.7.4 | Live trial v0.7.5 |
| --- | ---: | --- | --- | ---: | --- | --- | --- |
| Prometheus | 1,048 | Yes | 100.00% / 100.00% | 97.93% | Not tried | Not tried | Not tried |
| Django | 3,054 | No | 98.45% / 99.22% | 89.89% | Two goals delivered | Two goals delivered. Goal 1 took about 11 min, and goal 2 had to be given again after a restart lost the pending architecture revision and confirmed requirements. | Two goals delivered. Goal 1 took about 12 min and goal 2 about 20 min. The owner quit Marshal twice while goal 2's architecture revision waited for Accept. Each restart offered the same revision again with the confirmed requirements kept. |
| Kubernetes | 18,392 | No (76.06% coverage) | 100.00% / 100.00% | 100.00% | Planning did not complete in 60 min | Two goals delivered in about 29 min and about 17 min. The first needed a restart and resume to pass the final check. | Goal 1 delivered in about 32 min with no restart. The owner only confirmed the requirements and accepted the architecture. The final check took about 10 min. Goal 2 was started and two parallel tasks began building, but the trial was stopped because the test machine's disk ran low, so goal 2 has no result. |
| TypeScript | 32,798 | No | 100.00% / 88.00% | 98.20% | Not tried | Not tried | Not tried |

Limits seen in the v0.7.5 live trial: each live task keeps a worktree, a second checkout and a copy of the search index (about 0.9 GB per task on Kubernetes). On Kubernetes the build started 4 to 5 min after the architecture was accepted. A final check takes 7 to 12 min.

By language (v0.7.3, pooled over that language's repositories):

| Language | Repositories | Part graph exact | Part-edge precision | Part-edge recall | Single-import recall |
| --- | ---: | ---: | ---: | ---: | ---: |
| Go | 4 | 3 of 4 | 100.00% (466/466) | 100.00% (466/466) | 99.92% (63,633/63,687) |
| Python | 5 | 2 of 5 | 99.61% (512/514) | 97.90% (512/523) | 92.72% (16,622/17,927) |
| JavaScript/TypeScript | 4 | 2 of 4 | 98.88% (266/269) | 98.88% (266/269) | 96.71% (18,533/19,164) |
| Rust and other languages | 1 | not scored | not resolved | not resolved | not resolved |

Marshal resolves dependencies for Go, Python and JavaScript/TypeScript. In other languages it assigns files to parts and reports the dependencies as not resolved.

[Scale and accuracy results and reproduction](docs/scale-and-accuracy.md)

## Web Board

Press `w` from the terminal Board to open the local Web Board with a one-use link. For a
terminal-only workflow, use the shortcuts in the [keyboard guide](docs/board-and-keys.md).
Press `a` on the terminal architecture card to open the Web Board's **Architecture** section,
where you can inspect, comment on, and accept the proposal.

<table>
  <tr>
    <td width="40%">
      <img src=".github/assets/web-team.png" alt="Team view showing the Claude Marshal and worker, agy and OpenCode workers, a Codex worker at its limit, with models, readiness checks, reported quota windows and reset times." width="100%">
      <br><sub><b>Team</b> · Roles and provider limits</sub>
    </td>
    <td width="40%">
      <img src=".github/assets/web-architecture.png" alt="Architecture review of the inventory package showing new parts (alerts, bulk, export, stock, items) with dependency arrows, and the Accept architecture button." width="100%">
      <br><sub><b>Architecture</b> · Proposal diagram, comments, and acceptance</sub>
    </td>
    <td width="20%">
      <img src=".github/assets/web-phone.png" alt="Work page at phone width showing run status, provider limits, stage filters and the task list with building, rework, in review and waiting states." width="100%">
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

Run `marshal doctor` in your project, after the first `marshal` there, to check local setup. To verify a provider with a model
call, press `4` on the Board, select the provider, then press `v` and `Enter`.

From the source checkout, run `go build -o marshal ./cmd/marshal` for the default edition
or `go build -tags governed -o marshal ./cmd/marshal` for the governed edition. The governed
edition adds OS confinement and runs workers on Linux. [Installation and source builds](docs/installation.md)

### Installer options and what it changes

By default the installer puts `marshal` in `~/.local/bin`, adds that folder to `PATH` with one line in
your shell's startup file (only when it is not on `PATH` already), checks Git and tmux, and registers
the anonymous install count (telemetry). It never installs a coding CLI and never runs `sudo` without a
terminal to answer. Set these variables in front of `sh` to change that:

| Variable | Effect | Default |
|---|---|---|
| `MARSHAL_INSTALL_DIR` | folder for the `marshal` binary | `$HOME/.local/bin` |
| `MARSHAL_VERSION` | release tag to install, for example `v0.8.3` | latest release |
| `MARSHAL_NO_MODIFY_PATH=1` | leave shell startup files alone and print the `PATH` line instead | edit the file |
| `MARSHAL_INSTALL_DEPS=0` | only report a missing Git or tmux, never install it | install it |
| `MARSHAL_INSTALL_YES=1` | answer yes to the installer's questions (still no `sudo` without a terminal) | ask |
| `MARSHAL_INSTALL_NONINTERACTIVE` | any value: never ask, print the commands instead (also set when `CI` is) | ask on a terminal |
| `MARSHAL_CLOUD_ENDPOINT=off` | skip the install count and save telemetry as disabled | register |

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
