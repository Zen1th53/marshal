# Marshal

Marshal is a local program for developers who use Claude Code, Codex or Antigravity. The Web and terminal windows share one conversation, a project memory and a map of your code. The lead model can edit your files directly. Workers build on separate Git branches. Their work reaches your branch when you accept it or when a merge you ordered in the conversation succeeds.

This page describes **1.1.0**, the `main` branch, which is not released yet. The latest release is **1.0.8**, and it works differently: see [Install](#install-and-first-start).

![The Web window in an earlier build, showing a conversation with Codex](docs/img/web-window.png)

![The terminal window: Claude Code asks before it changes a file](docs/img/terminal-window.png)

## What you can do with it

- **Talk to the Marshal with Claude Code, Codex or Antigravity** over ACP, choosing the engine, model, effort and permission mode per conversation.
- **Put two models in one conversation.** One leads and the other reads and advises. You can ask the lead to act on the advice. After the lead finishes, you can swap roles if both models can advise.
- **Plan, build, review and merge.** Workers run in their own Git worktrees and branches; you inspect the diff, have it reviewed, run tests, send it back, or accept it into your branch.
- **Map your project and point to a place on it.** Marshal reads imports in Go, Python, JavaScript, TypeScript, Vue and Svelte, draws the parts and connections, and lets you select a part to talk about those exact files.
- **Build a project as a tree, if you want to.** When you want something built in an empty folder, a card shows the first folders before anything is written. A worker's result that breaks the tree is sent back to be fixed, and then you decide. An old project is studied only after your click, and you can leave it as it is. [How that works](docs/tree.md)
- **Keep one project memory across engines.** Marshal saves an engine’s proposal as pending. Click **Keep** to add it to project memory or **Drop** to discard it.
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

**Open only projects you trust.** Marshal can start an engine before your first message. Engines can load project settings and hooks as they start.

Put `marshal` in a folder on your `PATH`, such as `~/.local/bin`. Then go to your project folder and start `marshal`.

The terminal window opens. **Open in browser** at its bottom right opens the Web window. If Git, an engine or its sign-in is missing, Marshal says so, with a button for what to do. Choose a model and write your first message. The next steps are in [Getting started](docs/getting-started.md).

### 1.0.8, the latest release: the install script

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

This installs **1.0.8**, not what this page describes. 1.0.8 needs tmux 3.3a or newer (the script does not check for it), has slash commands, and keeps its data in `.marshal/` inside your project. Its guide is [the README of 1.0.8](https://github.com/Zen1th53/marshal/tree/v1.0.8).

## The state of things today

- **1.0.8 is the latest release.** The [changelog](docs/CHANGELOG.md) also covers unreleased 1.1.0 on `main`.
- In 1.1.0 you choose actions by clicking. There are no slash commands, tmux, OpenCode or governed edition. Marshal’s **Auto** workflow and **Security** section are locked (**Soon**). Engines can still offer **Auto** as a permission mode. See [Coming from 1.0.8](docs/from-1-0-8.md).
- Engines and workers run as your user under the engine’s permissions. Marshal adds no sandbox. Closing Marshal stops running replies and workers. Both windows [ask once before stopping them](docs/windows.md#starting-again-and-quitting).
- **Not proved yet:** 1.1.0 has run with real engines on Linux, not yet on macOS. Nobody has tried it on Windows through WSL2.

## Documentation

Read the user guide in [docs/README.md](docs/README.md):

- [Getting started](docs/getting-started.md) · [The two windows](docs/windows.md) · [Engines, models and permissions](docs/engines.md) · [Two models in one conversation](docs/two-models.md)
- [Working with workers](docs/workers.md) · [The map of your project](docs/map.md) · [Building a project as a tree](docs/tree.md) · [Memory](docs/memory.md) · [Settings](docs/settings.md)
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
