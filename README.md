<div align="center">

# Marshal

**One architecture and one memory for Claude Code, Codex, and Antigravity.**

Marshal is an open-source local tool with a terminal window and a local Web window for
working with Claude Code, Codex, and Antigravity over ACP. Build projects as a strict tree
of branches, map real imports, confirm one shared memory, and review isolated worker branches.

[![CI](https://github.com/Zen1th53/marshal/actions/workflows/tree.yml/badge.svg)](https://github.com/Zen1th53/marshal/actions/workflows/tree.yml)
[![Release](https://img.shields.io/github/v/release/Zen1th53/marshal?color=blue)](https://github.com/Zen1th53/marshal/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/Zen1th53/marshal)](https://go.dev)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL--3.0--only-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Linux%20%7C%20macOS-informational)](#requirements)
[![Status: stable](https://img.shields.io/badge/status-stable-brightgreen.svg)](https://marshal.blackhat.uz)

**[Why Marshal](#why-marshal) · [Quick start](#quick-start) · [Architecture from code](#architecture-from-code) · [Scale and accuracy](#scale-and-accuracy) · [Documentation](docs/README.md)**

</div>

## Why Marshal

Each coding agent starts from zero. Claude Code does not know what Codex decided yesterday,
no engine holds the whole structure of the project, and sideways imports turn one change into
unrelated breakage. Marshal gives every engine the same two things, kept under your control.

### One architecture for the whole project

- **Built as a strict tree.** One root wires branches together; parents use only their direct
  children, never sideways and never upward. Each folder carries a `node.json` card naming its
  address, its one-line job, and its children. When something is to be built in an empty folder,
  a card shows the root and first branches before any is made (**Start this tree** or **Change
  the plan**); in an existing project it studies nothing until you click **Study this project**, then proposes
  **Keep it a tree**, **Grow new features as new branches**, **Start a root and the first
  branches**, or **Leave it as it is**, with **Why this way?** and **Show tree breaks**,
  without touching old code.
- **Created from the code.** An engine groups your files into parts, and Marshal takes the
  connections between them from the real imports in Go, Python, JavaScript, TypeScript, Vue,
  and Svelte. The map is drawn in the Web window.
- **Accepted and checked by you.** Drafts wait for **Accept**; **History** opens earlier
  revisions, and **Compare with the code** lists drift under **Problems**. Before any worker
  branch merges, Marshal checks its changed files and imports. A result that breaks the tree is
  sent back once to be fixed, with exact file and line, and then you decide.
- **Observed with real engines.** On 27 December 2026 on Linux (`amd64`), the map of `lefthook`
  was drawn 3 of 3 times with Claude Code and 2 of 2 times with Codex, with no import between
  two parts missing. With Claude Code 9 of 9 changed files, and with Codex 7 of 7 workers,
  stayed in the worker's own branch. [Observed figures and limits](#scale-and-accuracy)

### One memory for every provider

- **Shared across engines.** Project memory lives outside Git in Marshal's state folder
  (`~/.local/state/marshal/tree` on Linux, `~/Library/Application Support/Marshal/tree` on
  macOS), not in one provider's session. A decision kept while working with Claude Code is
  there for Codex and Antigravity.
- **Confirmed by you.** Every memory proposal is saved as pending and waits for your click
  (**Keep** or **Drop**) in either window. Nothing enters shared memory behind your back.
- **Controlled and forgettable.** Search, filter by kind, edit with wording history, choose
  what engines tell each other, and export or import as a file. After **Forget it**, no
  conversation from before that moment is passed to an engine again. What was already sent to a
  provider cannot be taken back. [What forgetting does](docs/memory.md#what-forgetting-does)
- **Local, with no secret redaction.** Memory stays on your computer and is saved as written.
  Keep passwords, API keys, and tokens out of memory text.

```mermaid
flowchart LR
    You([You]) -->|one-click choices| M[Marshal]
    M --- A[(Project tree and map)]
    M --- P[(Project memory)]
    M -->|ACP| C[Claude Code]
    M -->|ACP| X[Codex]
    M -->|ACP| G[Antigravity]
    C & X & G -->|isolated Git worktrees| R[Tree check, review, and tests]
    R -->|Accept| B[Your branch]
```

### What you get

| | |
| --- | --- |
| **Three engines over ACP** | Claude Code, Codex, and Antigravity connect exclusively over the Agent Client Protocol, with no terminal scraping. |
| **Two models in one thread** | Pair any ready lead model with a read-only adviser (Claude Code or Codex). It gives guidance before the work and looks at the result after it; one click asks the two to discuss a message first. You see all of it. |
| **One click, two windows** | Work in the terminal window, the local Web window, or both at once on one live state. Every choice is one click, with no Confirm step before sending. |
| **Isolated workers, clean commits** | Each worker builds in its own Git worktree (`~/.marshal-worktrees`) on a `marshal/...` branch, checked before **Accept**, with coding-tool attribution lines stripped from commit messages. |
| **Your machine, your branch** | Marshal runs the engines you already installed, sends no usage telemetry, and only pushes when you ask. |

## What changed

Each release is described in the [changelog](docs/CHANGELOG.md) and on the [releases page](https://github.com/Zen1th53/marshal/releases). 1.1.0 was a new Marshal; [Coming from 1.0.8](docs/from-1-0-8.md) says what is different.

## Quick start

**The desktop app** (2.0.0): take the file for your computer from the
[releases](https://github.com/Zen1th53/marshal/releases/latest), open it and choose a folder.
Git, Node.js and npm are inside, and the engines are installed from Marshal's own page with
**Install**. Linux is ready; Windows and macOS are a preview and not signed yet.

| Computer | File |
|---|---|
| Linux, x86_64 | `Marshal-2.0.0-x86_64.AppImage` |
| Windows, x64 or arm64 | `Marshal-Setup-2.0.0-x64.exe`, `Marshal-Setup-2.0.0-arm64.exe` (or the `.zip` beside it) |
| macOS, Apple silicon or Intel | `Marshal-2.0.0-mac-arm64.zip`, `Marshal-2.0.0-mac-x64.zip` |

**The terminal program** is deprecated and will be removed; the line below still installs it.

Start with a trusted project folder, Git, and at least one signed-in engine (Claude Code,
Codex, or Antigravity). Claude Code and Codex also require Node.js 22 or newer with npm.
[Requirements](#requirements) · [Supported engines](docs/engines.md)

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

Downloads the latest release for your platform, verifies its SHA-256 checksum against
`checksums.txt`, uses no `sudo`, and installs into `~/.local/bin` (preview with
`| sh -s -- --dry-run`). If the installer prints a `PATH` command, run it in this shell.

1. Run `marshal` in a trusted project folder. The terminal window opens without scanning your
   files. Click **Open in browser** at the bottom right if you also want the Web window.
2. Click the model name (Web) or **Model and effort** (terminal) to choose your engine, model,
   effort level, and permission mode (such as **Manual** or **Read-only**).
3. Send your first message. In a folder without code it is answered like any other, and a plan
   comes when something is to be built; in an existing project it offers **Study this project** or **Not now**. Answer
   permission or memory cards with one click.

Opening Marshal does not read or index your project and leaves nothing in your project folder.
Marshal reads your codebase only when you ask it to study the project, draw the architecture
map, or run an engine turn.

[First-run walkthrough](docs/getting-started.md)

### Safety

Open only projects you trust. Marshal can start an engine before your first message, and
engines can load project settings, hooks, or MCP configurations on start. Marshal adds no OS
sandbox: engines and workers run as your OS user under each engine's own permission mode.

A worker is checked by its result, not caged while it runs. Each worker builds in its own Git
worktree copy, and only a result you accept reaches your branch. Closing Marshal (**Quit** in
the terminal or **M → Close Marshal** on the Web) asks once and stops active replies and
workers; interrupted work is offered again on restart.

## Architecture from code

- **Build as a strict tree.** When something is to be built in an empty folder, a card shows the
  root and first branches before any is made; **Plan this as a tree** asks for it. In an existing project, **Study this project** maps how
  folders use each other, proposes the fitting path, and shows **Why this way?** and
  **Show tree breaks** without touching old code. New features grow as new branches after your
  click; one worker owns a branch at a time, and a second order for the same branch waits and
  says so. Marshal's own Go codebase follows this shape: one root
  (`internal/marshal`) and ten branches, checked by `go run ./tools/treecheck` and inspectable
  with `marshal tree`. See [TREE.md](TREE.md).
- **Map real imports.** An engine groups the files into parts; the connections come from the
  real imports in **Go**, **Python**, **JavaScript**, **TypeScript**, **Vue**, and **Svelte**.
  Drafts wait for **Accept**; **History** opens earlier revisions;
  **Compare with the code** lists drift under **Problems**; from any part, **Ask the Marshal
  about this** or **Give it to a worker** passes on its exact files.
- **Check before merge.** Before a worker's branch merges, Marshal checks every changed file
  and import. Out-of-branch edits and sideways imports are sent back once with exact file and
  line; if the result still breaks a rule, you choose **Accept**, **Fix again** or **Decline**.
  Files that you name in the order belong to the work. Imports Marshal cannot follow are
  flagged as unclear for your decision. When a new branch has to be used from outside,
  **Connect the branch** lets an engine write the card of the folder above and the call in the
  worker's copy, or **Keep separate** leaves them out.
  Read the diff before **Accept**.

Exact import resolution covers **Go**, **Python**, **JavaScript**, **TypeScript**, **Vue**,
and **Svelte**. The drawn map lives in the Web window; the terminal lists its parts
and links under **Actions → Architecture → Open the map**. [Project map](docs/map.md) · [Tree style](docs/tree.md)

## How it works

Marshal drives the coding engines you already installed over the Agent Client Protocol (ACP).
Marshal manages worker Git worktrees, checks results against the tree, and only pushes when
you ask.

### Conversation and workers

1. **Start in conversation.** Choose an engine, model, effort level, and permission mode per
   conversation. Messages send at once with no Confirm step; while a reply streams, further
   messages wait in order. When an engine needs permission, a card shows the file change or
   command and you answer with one click.
2. **Plan or study the tree.** When something is to be built in a folder without code, Marshal
   shows the root and first branches on a card before it makes them. In an existing project, opt-in **Study this project** maps
   folder connections and proposes how to work without altering old code.
3. **Build in isolated worktrees.** Workers run in separate Git worktrees under
   `~/.marshal-worktrees` on `marshal/...` branches from the latest commit, leaving your
   uncommitted changes untouched. Only one worker edits a given branch at a time.
4. **Review, test, and accept.** Inspect file-by-file diffs, run reviews or project tests,
   send work back, continue the session, decline, or click **Accept into \<branch\>**. Marshal
   checks branch boundaries and imports before merge and strips coding-tool attribution lines
   from worker commit messages while keeping human co-authors.

### Two models in one conversation

Pair any ready lead model (Claude Code, Codex, or Antigravity) with a read-only adviser
(Claude Code or Codex) in the same thread. **With the adviser**, the adviser guides the lead
before the work and looks at the result after it, and you read what they say to each other side by
side. One click asks them to discuss a message before anything is changed, or sends it to only
one of them. When they do not agree, one click decides.
[Two models](docs/two-models.md)

Marshal's **Auto** workflow and **Security** section are locked (**Soon**) and not enabled in
2.0.0. Engines can still offer their own permission modes, including Auto.

## Features

- **Project memory.** Confirmed decisions and facts carry across Claude Code, Codex, and
  Antigravity in Marshal's local state folder. Every proposal waits for **Keep** or **Drop**;
  you can search, filter, edit with wording history, control per-engine sharing, forget facts,
  and export or import as a file. [Memory](docs/memory.md)
- **Provider limits.** Remaining usage windows and reset times appear under the Web message
  box, on **Limits**, and under **Actions → Engines and limits** in the terminal. When a limit
  is reached, Marshal offers retry, wait until reset (when known), switch engine or account,
  or stop — never switching accounts silently. [Engines and limits](docs/engines.md)
- **Workers and clean commits.** Inspect diffs, run reviews and project tests, send work back,
  or accept into your branch. Coding-tool attribution lines are stripped from worker commit
  messages while keeping human co-authors. [Workers](docs/workers.md)
- **Saved copies and one-click removal.** **Settings → Saved copies** backs up and restores
  project state (conversations, memory, and map) without touching repository files.
  **Settings → Remove Marshal from this computer** removes the binary, installer shell lines,
  and local reports after one confirmation, refusing while work is running.
  [Settings](docs/settings.md)

## Scale and accuracy

A wider multi-repository accuracy benchmark has not been run on Marshal 2.0.0 yet. The figures
below come from real engines on Linux (`amd64`) on 27 December 2026, with pre-release builds of
1.1.0. They show what happened in these runs, not a rate to expect. In those
builds a sideways import was refused; since 1.1.1 it is sent back to be fixed.

| Check | Engine | Observed result | Build |
| --- | --- | --- | --- |
| Map of `lefthook` | Claude Code | Drawn **3 of 3** times; **53 of 53** links right each time | `76d6d20a8` |
| Map of `lefthook` | Codex | Drawn **2 of 2** times; **120 of 120** links right (66 and 54). 3 further lines join parts that share one Go package, without an import between them | `76d6d20a8` |
| Map of `go-task/task` | Claude Code | Drawn 1 of 1 time; **50 of 50** links right | `76d6d20a8` |
| Map of `go-task/task` | Codex | Drawn 1 of 1 time; **46 of 46** links right, none invented | `76d6d20a8` |
| Worker boundaries | Claude Code | **9 of 9** changed files stayed in the worker's own branch; 1 of 1 sideways import was refused with file and line | `35dc31771` |
| Worker boundaries | Codex | **7 of 7** workers changed only files in their own branch; 1 of 1 sideways import was refused with file and line | `35dc31771` |
| **Connect the branch** | Codex | **5 of 5** connections were made | `76d6d20a8` |
| **Connect the branch** | Claude Code | 2 of 3 were made, both writing only the card of the folder above; in the third there was nothing to connect | `76d6d20a8` |
| **Forget it** | Claude Code, Codex | The forgotten fact came back by none of the ways tried: a new conversation, the same one, a second model, after a restart | `76d6d20a8` |

Links were counted against the Go imports by a separate script. Where one Go package is split
between two parts, the part that defines the names in use counts. Links in other languages were
not counted.

Marshal resolves real imports for Go, Python, JavaScript, TypeScript, Vue, and Svelte. Imports
it cannot resolve are flagged as unclear for your decision.

## Web and terminal windows

Run `marshal` for the click-driven terminal window, and click **Open in browser** to open the
local Web window on `127.0.0.1` behind a one-use link. Both stay live on one Marshal: answering
a permission card, keeping a memory, or accepting a worker in one settles it in the other. A
second `marshal` in the same folder refuses and prints the running Web link.
[The two windows](docs/windows.md)

<table>
  <tr>
    <td width="40%">
      <img src="docs/img/map.png" alt="Architecture page in dark theme: a draft map of go-task/task with 12 parts, its connections, Accept and Compare with the code." width="100%">
      <br><sub><b>Architecture</b> · Draft map of <code>go-task/task</code></sub>
    </td>
    <td width="40%">
      <img src="docs/img/terminal-window.png" alt="Terminal window in dark theme: the finished work of a Codex worker with buttons to see the changes, send it back, run the tests, merge it or put it aside." width="100%">
      <br><sub><b>Terminal</b> · Finished work of a Codex worker</sub>
    </td>
    <td width="20%">
      <img src="docs/img/phone.png" alt="Web window at phone width in dark theme: Claude Code asks before it changes a file, with the change and the buttons Yes, No, and No, and say why." width="100%">
      <br><sub><b>Narrow window</b> · Permission card</sub>
    </td>
  </tr>
</table>

### Closing and restarting

There is no background Marshal. Closing Marshal (**Quit** in the terminal or
**M → Close Marshal** on the Web) asks once before stopping active replies and workers. On
restart, interrupted replies are offered again and interrupted workers appear as **Cut off** on
**Tasks**.

## Requirements

| Requirement | Details |
| --- | --- |
| Platform | Linux or macOS on `amd64` or `arm64`. Tried with real engines on Linux (`amd64`) only: Claude Code and Codex on 27 December 2026, Antigravity only with early builds of 1.1.0. No real engine has run on macOS yet, and nobody has tried Windows (WSL2). |
| Tools | Git. Node.js 22 or newer with npm for Claude Code or Codex (Marshal installs and upgrades their ACP adapters itself). Antigravity speaks built-in `agy acp` and does not need Node.js. |
| Coding engine | At least one installed, signed-in CLI: Claude Code (`claude`), Codex (`codex`), or Antigravity (`agy`). |

Marshal is free and uses your own provider accounts. It keeps project state outside your
repository in `~/.local/state/marshal/tree` on Linux (or `$XDG_STATE_HOME/marshal/tree`) and
`~/Library/Application Support/Marshal/tree` on macOS, with worker Git worktrees in
`~/.marshal-worktrees`.

From a source checkout with Go 1.26.12 or newer, run `go build -o marshal ./cmd/marshal`.
Check the repository with `go build ./... && go vet ./... && go run ./tools/treecheck && go run ./tools/deadcheck && go test ./...`.
[Installing by hand](docs/install.md)

### Installer options and what it changes

By default `install.sh` puts `marshal` in `~/.local/bin`, adds that folder to `PATH` with one
line in your shell's startup file (only when it is not already on `PATH`), and checks for Git
and an engine (plus Node.js 22 or newer with npm when Claude Code or Codex is found). It never
installs other software or runs `sudo`. Preview without changing files using
`curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh -s -- --dry-run`.
Set these variables before `sh` to customise installation.

| Variable | Effect | Default |
| --- | --- | --- |
| `MARSHAL_INSTALL_DIR` | Folder for the `marshal` binary | `$HOME/.local/bin` |
| `MARSHAL_VERSION` | Release tag to install, for example `v2.0.0` | Latest release |
| `MARSHAL_NO_MODIFY_PATH=1` | Leave shell startup files alone and print the `PATH` line instead | Edit the file |

### Privacy and reports

Marshal 2.0.0 sends **no usage telemetry**. Only optional **problem reports** and **crash
reports** can leave your computer, and only on release builds after you say yes (source and
prerelease builds have no default report destination).

- **Problem reports.** Written under **Report a problem** in either window. Marshal replaces
  your home folder path with `~`, strips recognised secrets, `curl` credentials, and Web window
  keys, and shows the full report before anything is sent. You can save it to a file locally
  without sending, and a report that cannot be delivered is written to a file as well.
- **Crash reports.** Default to **Ask each time** (**Settings → Send crash reports**), showing
  the failure kind, Marshal stack frames, build version, OS/architecture/Go version, and
  minute-rounded UTC time before you choose **Send this one**, **Always send**, or
  **Never send**.
- **Release checks.** Release builds check GitHub Releases for a newer version at most once
  every 12 hours when **Settings → Look for a newer Marshal** is on; downloads happen only on
  your click. Set `MARSHAL_CLOUD_ENDPOINT=off` to disable sending reports and update checks, or
  `MARSHAL_NO_UPDATE_CHECK=1` to disable automatic update checks.
  [Settings and environment variables](docs/settings.md#for-one-start)

## Documentation

- [Getting started](docs/getting-started.md) · [Installing by hand](docs/install.md) · [The two windows](docs/windows.md)
- [Tree style](docs/tree.md) · [Project map](docs/map.md) · [Memory](docs/memory.md) · [Two models](docs/two-models.md)
- [Engines and permissions](docs/engines.md) · [Workers](docs/workers.md) · [Settings](docs/settings.md) · [Troubleshooting](docs/troubleshooting.md)
- [Changelog](docs/CHANGELOG.md) · [Release notes](docs/releases/2.0.0.md) · [Codebase tree rules](TREE.md)

## Contributing

Issues and pull requests are welcome. Marshal's Go codebase is a strict tree: read
[TREE.md](TREE.md) before changing code and run
`go build ./... && go vet ./... && go run ./tools/treecheck && go run ./tools/deadcheck && go test ./...`.

## License

Marshal is licensed under the GNU Affero General Public License v3.0 (**AGPL-3.0-only**).
[License](LICENSE) · [Third-party notices](NOTICES.md)
