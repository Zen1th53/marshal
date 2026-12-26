# Marshal

Marshal is a local program for developers who work with Claude Code, Codex or Antigravity. It gives you one conversation in a Web window and a terminal window, a shared project memory, a code-based map of your repository, and workers that build on separate Git branches while leaving your own branch untouched until you accept their changes. Every choice inside Marshal is a single mouse click, with no commands to memorize.

![Marshal Web window](docs/img/web-window.png)

![Marshal terminal window](docs/img/terminal-window.png)

## What you can do with it

- **Talk to the Marshal with Claude Code, Codex or Antigravity** over ACP, choosing the engine, model, effort and permission mode per conversation.
- **Put two models in one conversation.** One leads and may change files; the second only reads and advises, and one click swaps them or asks the lead to act on the advice.
- **Plan, build, review and merge.** Workers run in their own Git worktrees and branches; you inspect the diff, have it reviewed, run tests, send it back, or accept it into your branch.
- **Map your project and point to a place on it.** Marshal reads imports in Go, Python, JavaScript, TypeScript, Vue and Svelte, draws the parts and connections, and lets you select a part to talk about those exact files.
- **Keep one project memory across engines.** An engine can propose something worth remembering; it is stored only when you click Keep, and every engine can recall it.
- **Use each engine's own permission modes.** When an engine wants to edit a file or run a command, a card shows the diff or command and its reason for a one-click answer.

## Install and first start

You need macOS or Linux, Git, at least one of Claude Code, Codex or Antigravity installed and signed in with your own account, and Node.js 22 or newer with npm for Claude Code and Codex (Marshal installs their ACP adapters itself).

Install the latest published release (**1.0.8**):

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

The `main` branch holds the next version (**1.1.0**, not released yet). To try `main` today, build it with Go 1.26.12 or newer:

```sh
go build -o marshal ./cmd/marshal
```

Then open your project folder and run `marshal`. Opening Marshal does not scan or index your project. On the first screen, Marshal tells you if Git, Node.js or an engine sign-in is missing, with a button for each. Choose a model and write your first message. Manual installation and WSL2 steps are in [docs/install.md](docs/install.md).

## The state of things today

- **1.0.8 is the latest release; `main` is the upcoming 1.1.0**, rewritten from scratch. Release history lives in the [changelog](docs/CHANGELOG.md).
- **1.1.0 differs from 1.0.8 on purpose:** engines are reached only over ACP (Claude Code, Codex, Antigravity); every choice is a mouse click with no slash commands and no tmux; closing Marshal stops running replies and workers; **Auto** and **Security** are locked ("Soon"); there is no OpenCode and no governed edition. See [coming from 1.0.8](docs/from-1-0-8.md) before upgrading.
- **Safety:** engines and workers run as your user under the engine's own permission mode. Marshal adds no sandbox of its own; do not open a project you do not trust.
- **Not proved yet:** real engines have been tested on Linux, not yet on macOS, and Windows through WSL2 has not been tried with this version.

## Documentation

Read the user guide in [docs/README.md](docs/README.md):

- [Getting started](docs/getting-started.md) · [The two windows](docs/windows.md) · [Engines, models and permissions](docs/engines.md) · [Two models in one conversation](docs/two-models.md)
- [Working with workers](docs/workers.md) · [The map of your project](docs/map.md) · [Memory](docs/memory.md) · [Settings](docs/settings.md)
- [Coming from 1.0.8](docs/from-1-0-8.md) · [Troubleshooting](docs/troubleshooting.md) · [Installing by hand](docs/install.md)

## How the code is organised

Marshal's Go code is a strict tree: one root (`internal/marshal`), branches that only go downward and never import each other, and one folder per node. Run `go run ./cmd/marshal tree` (or `go run ./cmd/marshal tree <address>`) to list every node and what it does. The rules for reading and changing the tree are in [TREE.md](TREE.md).

## Build and check

With Go 1.26.12 or newer (the automatic tests use a played engine only):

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
