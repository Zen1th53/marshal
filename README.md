# Marshal

Marshal is a local program for developers who work with Claude Code, Codex or Antigravity. It gives you one conversation in a Web window and a terminal window, a shared project memory, a code-based map of your repository, and workers that build on separate Git branches. Your own branch stays untouched until you accept their changes. Every choice inside Marshal is one mouse click; there are no commands to learn.

This page describes **1.1.0**, the `main` branch, which is not released yet. The latest release is **1.0.8**, and it works differently: see [Install](#install-and-first-start).

![The Web window: a conversation with Codex](docs/img/web-window.png)

![The terminal window: Claude Code asks before it changes a file](docs/img/terminal-window.png)

## What you can do with it

- **Talk to the Marshal with Claude Code, Codex or Antigravity** over ACP, choosing the engine, model, effort and permission mode per conversation.
- **Put two models in one conversation.** One leads and may change files; the second only reads and advises, and one click swaps them or asks the lead to act on the advice.
- **Plan, build, review and merge.** Workers run in their own Git worktrees and branches; you inspect the diff, have it reviewed, run tests, send it back, or accept it into your branch.
- **Map your project and point to a place on it.** Marshal reads imports in Go, Python, JavaScript, TypeScript, Vue and Svelte, draws the parts and connections, and lets you select a part to talk about those exact files.
- **Keep one project memory across engines.** An engine can propose something worth remembering; it is stored only when you click Keep, and every engine can recall it.
- **Use each engine's own permission modes.** In a conversation, when the engine has to ask, a card shows the change or the command, and you answer with one click. A worker ordered on the Tasks page uses the mode shown in its form.

## Install and first start

There are two versions, and they are not alike. Choose one.

### 1.1.0, described here: build it from `main`

You need macOS or Linux, Git, and at least one of Claude Code, Codex or Antigravity, installed and signed in with your own account. Claude Code and Codex also need Node.js 22 or newer with npm; Marshal installs their ACP adapters itself. To build, you need Go 1.26.12 or newer:

```sh
git clone https://github.com/Zen1th53/marshal.git
cd marshal
go build -o marshal ./cmd/marshal
```

Put the program `marshal` into a folder on your `PATH`, such as `~/.local/bin`. Then go to the folder of your project and start `marshal`. It does not scan or index your project.

The terminal window opens. **Open in browser** at its bottom right opens the Web window. If Git, an engine or its sign-in is missing, Marshal says so, with a button for what to do. Choose a model and write your first message. The next steps are in [Getting started](docs/getting-started.md).

### 1.0.8, the latest release: the install script

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

This installs **1.0.8**, not what this page describes. 1.0.8 needs tmux 3.3a or newer (the script does not check for it), has slash commands, and keeps its data in `.marshal/` inside your project. Its guide is [the README of 1.0.8](https://github.com/Zen1th53/marshal/tree/v1.0.8).

## The state of things today

- **1.0.8 is the latest release; `main` is the coming 1.1.0**. Release history lives in the [changelog](docs/CHANGELOG.md).
- **1.1.0 differs from 1.0.8 on purpose:** engines are reached only over ACP (Claude Code, Codex, Antigravity); every choice is a mouse click, without slash commands and without tmux; closing Marshal stops the replies and workers that run (**Quit** asks once before it does); **Auto** and **Security** are locked ("Soon"); there is no OpenCode and no governed edition. See [coming from 1.0.8](docs/from-1-0-8.md) before upgrading.
- **Safety:** engines and workers run as your user under the engine's own permission mode. Marshal adds no sandbox of its own; do not open a project you do not trust.
- **Not proved yet:** 1.1.0 has run with real engines on Linux, not yet on macOS. Nobody has tried it on Windows through WSL2.

## Documentation

Read the user guide in [docs/README.md](docs/README.md):

- [Getting started](docs/getting-started.md) · [The two windows](docs/windows.md) · [Engines, models and permissions](docs/engines.md) · [Two models in one conversation](docs/two-models.md)
- [Working with workers](docs/workers.md) · [The map of your project](docs/map.md) · [Memory](docs/memory.md) · [Settings](docs/settings.md)
- [Coming from 1.0.8](docs/from-1-0-8.md) · [Troubleshooting](docs/troubleshooting.md) · [Installing by hand](docs/install.md)

## How the code is organised

Marshal's Go code is a strict tree: one root (`internal/marshal`), branches that only go downward and never import each other, and one folder per node. Run `go run ./cmd/marshal tree` (or `go run ./cmd/marshal tree <address>`) to list every node and what it does. The rules for reading and changing the tree are in [TREE.md](TREE.md).

## Build and check

With Go 1.26.12 or newer (the automatic tests use a stand-in, not a real engine):

```sh
go build ./...
go vet ./...
go run ./tools/treecheck
go run ./tools/deadcheck
go test ./...
```

Build the macOS (arm64) and Linux (amd64) binaries into `bin/` with version, commit and build date embedded:

```sh
./build.sh
```

A version containing a dash (such as `1.1.0-tree`) is a trial build: it sends no reports and does not update itself. To package the four release archives (macOS and Linux, amd64 and arm64) with `checksums.txt` without publishing:

```sh
./release.sh 1.2.0
```

Release steps and rehearsals are in [RELEASE.md](RELEASE.md).

## Licence

GNU Affero General Public License v3.0 (**AGPL-3.0-only**). See [LICENSE](LICENSE) and [NOTICES.md](NOTICES.md).
