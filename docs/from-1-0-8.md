# Coming from 1.0.8

Marshal 1.1.0 is on `main` and not released yet; [build it from `main`](getting-started.md#build-110-from-main) to have it today. The install script gives you 1.0.8 again. 1.1.0 takes over much of what 1.0.8 kept of a project, and changes nothing in 1.0.8's own files. Several features of 1.0.8 are gone on purpose.

![Two notices after a 1.0.8 project was opened in 1.1.0](img/from-1-0-8.png)

## Before you upgrade

1. **Deliver any Auto run you want kept** while still on 1.0.8.
2. **Close 1.0.8 completely in every project** (including any `marshal serve` or tmux sessions).
3. **Install Node.js 22 or newer with npm** if you use Claude Code or Codex. Antigravity does not need Node.js.

## What 1.1.0 keeps from a 1.0.8 project

When you open a 1.0.8 project in 1.1.0, Marshal keeps its own data in a new folder named `tree` and changes none of 1.0.8's files. This was tried with a 1.0.8 project on Linux.

- **Conversations:** those held with Claude Code are listed beside new conversations and marked **earlier version**. Writing a message in one starts a new conversation that passes the earlier turns as context. They cannot be renamed, pinned, copied or deleted. **Find** searches their titles and their words. Conversations held with Codex or Antigravity in 1.0.8 have not been tried yet.
- **Memories:** confirmed memories come over as kept; unconfirmed ones wait for your **Keep** or **Drop**.
- **Tasks not built yet:** tasks that were planned in 1.0.8 and never built are added to your task list.
- **Accepted map:** your accepted architecture opens on the **Architecture** page.
- **Some settings:** a notice names which of them came over and which did not.

## What is not taken over

- **Built tasks, orders and reviews:** what was merged is in your Git branch. Finished work that was not merged stays on its Git branch — Marshal shows a notice with **Look at it**, or you can find it under **Tasks → Look for them → Take it in** (Web) or **Functions → Take in a branch** (terminal).
- **Unfinished Auto runs:** the project opens in Manual. Unfinished Auto runs are not continued or delivered; their branches stay untouched in Git.
- **Settings for removed features:** such as review routing or removed modes.

## What is gone on purpose (and why)

| Removed from 1.0.8 | What replaces it in 1.1.0 |
|---|---|
| **Background work, `marshal serve` and tmux** | Closing Marshal stops running replies and workers. It asks once before, in either window. On restart, check **Tasks** for workers marked **Cut off** and use **Go on** if offered. tmux is no longer required. |
| **Auto mode** (requirements step, automatic retries, final check, Deliver card) | Marshal’s **Auto** workflow is locked (**Soon**). Engines can still offer an **Auto** permission mode. |
| **Typed commands and slash commands** (`/marshal`, `/view`, `/claude`, `/takeover`, and `marshal update`, `serve`, `board`, `init`, `doctor`, `report`, `architecture`) | Every choice inside Marshal is one mouse click. Only `marshal`, `marshal version` and `marshal tree` remain on the command line. |
| **Terminal Board and old Web Board** | One Web window and one click-driven terminal window. The architecture map lives in the Web window only. |
| **OpenCode** (and local models via OpenCode) | Only Claude Code, Codex and Antigravity over ACP. |
| **Governed edition and Marshal's own safety rules** (OS sandbox, grants, secret redaction in memories, `sudo` blocking, access tokens) | Each engine's own permission mode decides what it may do without asking. If you need the governed edition's OS confinement, stay on 1.0.8. |
| **Gates, evidence packs and run checkpoints** | Direct diff inspection, reviews, and running project tests before **Accept**. |
| **External MCP server** (`marshal mcp serve`) | Only engines started by Marshal receive its MCP tools. |
| **Usage telemetry** | Removed. Marshal sends no usage data; only crash and problem reports remain, and at first it asks before it sends one. |

## Going back to 1.0.8

1.1.0 leaves the old Marshal data in place. Close Marshal, then install 1.0.8:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | MARSHAL_VERSION=v1.0.8 sh
```

1.0.8 needs tmux 3.3a or newer. It reads its earlier Marshal data again. Conversations created in 1.1.0 stay separate. Both versions use the same project files and Git repository, so reinstalling leaves your files, branches and merged changes in place.
