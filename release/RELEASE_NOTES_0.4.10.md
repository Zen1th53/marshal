# v0.4.10

## Changed

- **The default edition no longer wraps coding agents in Marshal's own OS
  sandbox.** Codex, Claude, Antigravity and OpenCode each run inside their own
  sandbox and permission modes. The Codex planner writes only to its plan and
  proposal directories. Codex workers start in the task worktree and run in
  Codex's `workspace-write` mode. Claude workers use `acceptEdits`. The governed
  edition keeps Marshal's confinement.

## Fixed

- **Codex works as the Marshal on macOS.** Codex used to fail at start with
  `sandbox_apply: Operation not permitted`, because macOS refuses a sandbox
  inside a sandbox.
- **A crashing Marshal chat no longer restarts forever.** After three fast exits
  the chat stops, shows the last error, and offers a retry. The header no longer
  says `live` for a dead chat.
- **A message is no longer lost when the chat fails.** Marshal keeps it pending
  and restores it when the input is empty.
- **Enter on the Board opens the Marshal chat**, as its label says. F11 focuses
  an open chat, or opens a dead one again.
- **`marshal serve` binds with a long home directory path.** Marshal falls back
  to a short private socket directory and reports the host as running only once
  the socket is bound.
- **`marshal doctor` reports the real RAM on macOS** and shows the real error
  when a Git or worktree probe fails. A missing bubblewrap no longer lowers the
  verdict on macOS.

## Upgrade

Run `marshal update install --yes`, or install again:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```
