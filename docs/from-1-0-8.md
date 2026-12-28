# Coming from 1.0.8

Since 1.1.0 Marshal is a new program. It can read much of what 1.0.8 kept of a project, and it changes nothing in 1.0.8's own files. Its own data goes into a [separate folder](troubleshooting.md#where-marshal-keeps-its-state).

Before you install it, deliver any Auto run that you want to keep, and close 1.0.8 in every project. Claude Code and Codex now need Node.js 22 or newer with npm; tmux is not needed any more.

## What comes over

This was tried with a real 1.0.8 project on Linux, but with sample histories. Do not count on a complete transfer.

- **Conversations** held with Claude Code are listed and marked **earlier version**. Writing in one starts a new conversation that is told the earlier turns. Marshal also reads the histories of Codex, Antigravity and OpenCode; that was tested with samples only.
- **Memories:** confirmed ones are kept, the others wait for **Keep** or **Drop**.
- **Tasks** that were planned and never built, and the **accepted map**.
- **Some settings.** A notice names which of them came over and which did not.

Finished work that was never merged stays on its Git branch. Marshal shows a notice with **Look at it**. An unfinished Auto run is not continued.

## What is gone

- Work in the background, `marshal serve` and tmux: closing Marshal stops the work.
- The **Auto** workflow: it is locked and marked **Soon**.
- Slash commands and all subcommands except `marshal`, `marshal version` and `marshal tree`.
- OpenCode as an engine, and local models through it.
- The governed edition, the OS sandbox, grants, access tokens, `sudo` blocking and the removal of secrets from memories.
- Gates, evidence packs, run checkpoints, the external MCP server and usage telemetry.

## Going back

Close Marshal, then install 1.0.8 again:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | MARSHAL_VERSION=v1.0.8 sh
```

It needs tmux 3.3a or newer and finds its old data again. Conversations of the new Marshal stay with it.
