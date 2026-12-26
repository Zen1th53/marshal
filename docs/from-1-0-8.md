# Coming from 1.0.8

Marshal 1.1.0 (currently on `main`, not released yet) is a rewrite. It keeps your 1.0.8 project data readable without altering any 1.0.8 file, and it drops several features of 1.0.8 on purpose.

![Notices shown when opening a 1.0.8 project in 1.1.0](img/from-1-0-8.png)

## Before you upgrade

1. **Deliver any Auto run you want kept** while still on 1.0.8.
2. **Close 1.0.8 completely in every project** (including any `marshal serve` or tmux sessions). Replacing the `marshal` binary while 1.0.8 is still open breaks the running 1.0.8.
3. **Install Node.js 22 or newer with npm** if you use Claude Code or Codex. Antigravity does not need Node.js.

## What 1.1.0 keeps from a 1.0.8 project

When you open a 1.0.8 project in 1.1.0, Marshal writes only to its own new `tree` state folder and never modifies 1.0.8's files.

- **Conversations:** listed beside new conversations and marked **earlier version**. Writing a message in one starts a new conversation that passes the earlier turns as context. Earlier-version conversations cannot be renamed or deleted, and **Find** searches their titles only.
- **Memories:** confirmed memories come over as kept; unconfirmed ones wait for your **Keep** or **Drop**.
- **Accepted map:** your accepted architecture opens on the **Architecture** page.
- **Settings that still exist:** Marshal imports settings that still have an equivalent in 1.1.0 and shows a notice naming which ones came over and which did not.

## What is not taken over

- **Tasks, plans, orders and reviews:** anything already merged is in your Git branch. Finished work that was not merged stays on its Git branch — Marshal shows a notice with **Look at it**, or you can find it under **Tasks → Look for them → Take it in** (Web) or **Functions → Take in a branch** (terminal).
- **Unfinished Auto runs:** the project opens in Manual. Unfinished Auto runs are not continued or delivered; their branches stay untouched in Git.
- **Settings for removed features:** such as review routing or removed modes.

## What is gone on purpose (and why)

| Removed from 1.0.8 | What replaces it in 1.1.0 |
|---|---|
| **Background work, `marshal serve` and tmux** | Closing Marshal stops running replies and workers. Anything a worker wrote stays on its branch so you can continue next time. tmux is no longer used. |
| **Auto mode** (requirements step, automatic retries, final check, Deliver card) | **Auto** is locked (**Soon**). You order each step yourself: plan, build, review, accept. |
| **Typed commands and slash commands** (`/marshal`, `/view`, `/claude`, `/takeover`, and `marshal update`, `serve`, `board`, `init`, `doctor`, `report`, `architecture`) | Every choice inside Marshal is one mouse click. Only `marshal`, `marshal version` and `marshal tree` remain on the command line. |
| **Terminal Board and old Web Board** | One Web window and one click-driven terminal window. The architecture map lives in the Web window only. |
| **OpenCode** (and local models via OpenCode) | Only Claude Code, Codex and Antigravity over ACP. |
| **Governed edition and Marshal's own safety rules** (OS sandbox, grants, secret redaction in memories, `sudo` blocking, access tokens) | Each engine's own permission mode decides what it may do without asking. If you need the governed edition's OS confinement, stay on 1.0.8. |
| **Gates, evidence packs and run checkpoints** | Direct diff inspection, reviews, and running project tests before **Accept**. |
| **External MCP server** (`marshal mcp serve`) | Only engines started by Marshal receive its MCP tools. |
| **Usage telemetry** | Removed. Marshal sends no usage data; only crash and problem reports remain (opt-in). |

## Going back to 1.0.8

Because 1.1.0 leaves 1.0.8's files untouched, you can switch back at any time. Close Marshal, then install 1.0.8:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | MARSHAL_VERSION=v1.0.8 sh
```

1.0.8 opens your project as it left it (without conversations or changes recorded in 1.1.0). Remember that 1.0.8 requires `tmux`.
