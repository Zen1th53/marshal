# v1.1.0

> Draft. Lines marked PENDING are not proven yet and are settled before the release.

A new Console, one Marshal chat drawn by Marshal, and nothing granted without your answer.

## What is new

- **The Console.** Marshal now opens in a quieter view, in the terminal and on the Web: the conversation, one card for what waits on you, and a status line you can arrange. `/view board` in the terminal and **More → Back to Board** on the Web show the Board.
- **One chat.** Marshal draws the chat itself, on the left of the Board. Messages wait in order while the Marshal answers, and you can edit, remove or send them at once. `/` lists commands, `@` finds project files and `/sessions` continues an earlier conversation. At a provider's limit, waiting messages go out after the reset. If Marshal cannot tell whether a message arrived, it asks you.
- **The same conversation in the terminal and on the Web**. It goes on when you close the terminal.
- **Live figures.** The status line shows limits with the time of their reset, running workers and the measured speed.
- **The Web Board in its own window** with Chrome, Edge, Brave or Chromium. The delivery card shows each merged task's changes and takes **Ask for changes**.
- **Marshal explains itself.** The settings and `marshal doctor --verbose` say what Marshal would choose and why. It applies nothing by itself.

## What changed for existing projects

- Marshal opens in the Console instead of the Board. In the terminal, press `Tab` before single keys such as `w` or `y`.
- Workers have no window of their own. **Ctrl+K**, then **Open worker <name>**, shows what a running worker prints.
- `q` only leaves the terminal. Work keeps running in the background.
- The chat in the provider's own window (`/view chat tmux`) is gone. A saved choice is ignored.
- `/claude`, `/codex`, `/agy` and `/opencode` open a conversation that Marshal draws, not a window of the provider. `/takeover <worker>` goes on with a worker's conversation yourself.
- Antigravity can still be the Marshal. In a project with its own `.agents/hooks.json` it cannot, and Marshal says so.
- When a Codex account runs out, Marshal asks before it switches to another.
- A request nobody answered is never granted. It waits for you as a card.
- Every agent's `sudo`, `doas`, `sudoedit`, `su`, `pkexec` or `run0` command is refused, and no approval can allow it.
- Only you can change safety limits, checks, the work mode, provider switches and worker commands.
- Edited project copies of `CAPABILITIES.yaml`, `PACK-VERSION.yaml` and `RUNTIME-VERSION.yaml` are no longer used.

## Upgrade

- Projects from 1.0.x open with their saved settings, runs and task results. The conversation with the Marshal goes on where the provider can continue it; its older text is not shown.
- If the older Marshal is still running, Marshal asks whether to finish there or to stop it and continue here. If only its chat may still be open, you start a new conversation or close the old one first.
- Before you go back to 1.0.8, let the new Marshal end: 1.0.8 does not notice that it is still running.
- See [Upgrading](https://github.com/Zen1th53/marshal/blob/main/docs/upgrading.md#upgrading-to-110).
- Marshal no longer needs tmux. The installer asks for Git only.

## Known limits

- As the Marshal, Antigravity has so far run only with a stand-in engine and in one short live probe of its structured mode, not in a full real session.
- PENDING: On macOS the default edition was tried with stand-in engines only, and the automatic macOS check on GitHub did not run.
- PENDING: These were tried with stand-in engines only, not with a real provider: another provider taking over the conversation or a build, waiting for a reset, and `/takeover`.
- With a snap, flatpak or unknown browser, the Board's one-use link shows in the process list for a moment.
- Governed edition: Marshal does not open on macOS, and on Linux Codex and OpenCode cannot complete work inside Marshal's boundary.
- Governed edition: Antigravity can be chosen as the Marshal, but its chat does not start there yet, because Marshal cannot confirm Antigravity inside its boundary.
