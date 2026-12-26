# Marshal documentation

> **This guide describes Marshal 1.1.0, the `main` branch. It is not released yet.** To have it today, [build it from `main`](getting-started.md#build-110-from-main).
> The install script and the releases page give **1.0.8**, which looks and works differently: it needs tmux 3.3a or newer, has slash commands, and keeps its data in `.marshal/` inside the project. Its own guide is [the README of 1.0.8](https://github.com/Zen1th53/marshal/tree/v1.0.8).

Start Marshal in a project folder with `marshal`. Inside the windows, choose actions by clicking.

## Start here

- [Getting started](getting-started.md) — build Marshal, see what is missing, sign in to an engine, and hold your first conversation.
- [Installing by hand and on Windows (WSL2)](install.md) — download a release by hand, check it, or run Marshal inside WSL2.
- [The two windows](windows.md) — how the Web window and the terminal window work together, and what each one shows.

## Daily work

- [Engines, models, effort and permission modes](engines.md) — Claude Code, Codex and Antigravity over ACP, thinking levels, and each engine's permission modes.
- [Two models in one conversation](two-models.md) — one lead model that can make changes and a second model that reads and advises.
- [Working with workers](workers.md) — planning, building on separate Git branches and worktrees, reviewing, running tests, and accepting into your branch.
- [The map of your project](map.md) — drawing the architecture from code, accepting it, comparing it with the code, and asking about a part.
- [Building a project as a tree](tree.md) — the plan of a new project, the study of an old one, growing branches, and how the results of workers are checked.
- [Memory](memory.md) — proposing, keeping, editing, forgetting and sharing project memories across engines.
- [Settings](settings.md) — every setting, its default, per-project overrides, saved copies, and environment variables.

## Upgrading and help

- [Coming from 1.0.8](from-1-0-8.md) — what 1.1.0 keeps from a 1.0.8 project, what is gone on purpose, and how to roll back.
- [Troubleshooting](troubleshooting.md) — missing Node.js, engines without a sign-in, usage limits, running beside 1.0.8, where state lives, and sending problem reports.
- [Changelog](CHANGELOG.md) — the release history, and what `main` changes.
