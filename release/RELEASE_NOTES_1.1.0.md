# v1.1.0

A new Console, one chat for every Marshal, and nothing granted without your answer.

Upgrading from 1.0.x? Read "What works differently" and "Upgrade" below first.

## What is new

**Starting**

- **No tmux.** Marshal no longer needs or uses it. The installer asks for Git. If you have Claude Code or Codex, it also says when the Node.js 22 they need is missing. `marshal` keeps the project working in the background and opens in the terminal you are in.
- **The Console.** Marshal opens in a quieter view, in the terminal and on the Web: the conversation, one card for what waits on you, and a status line you can arrange. **Advanced** adds logs, tasks, reviews, limits, the computer, settings and, on the Web, the architecture. The Board is one step away: `/view board` in the terminal, **More → Back to Board** on the Web.
- **Missing programs and sign-in.** The Console names what is missing and shows the one command or link. `g` runs a provider's own sign-in in your terminal. Marshal shows when Codex or Claude is signed out.

**Talking to the Marshal**

- **One conversation, everywhere.** Every terminal and the Web show the same one. It goes on when you close the terminal.
- **Messages wait in order** while the Marshal answers. You can edit, remove or send them at once. At a provider's limit they go out after the reset, when the reset is known. If Marshal cannot tell whether a message arrived, it asks you and never sends it again by itself.
- **Nothing to learn by heart.** **Actions** in the bottom line shows what you can do now, the likeliest next steps are buttons above the message box, and Marshal's messages have buttons in place of commands. Typed commands still work.
- **The message box** knows `@` for files, long pastes, earlier messages and, where the provider offers them, the model, the thinking level, pictures and stopping an answer.
- **Earlier conversations.** **Conversations** in the bottom line finds, continues, pins and renames them.
- **Another provider can take over.** When you change the Marshal, the new one gets the earlier turns.
- **Your own conversations.** `/claude`, `/codex`, `/agy` and `/opencode` open one inside Marshal; `F11` leaves it running.

**Adapters for Claude Code and Codex**

- **Claude Code and Codex now need Node.js 22 or newer, with npm.** In the default edition everything Marshal does with them runs over the published ACP adapters: the Marshal chat, planning, workers, reviews and your own conversations. Marshal's own direct connection to them is gone.
- Marshal downloads the adapters into its own folder at the first use, which needs the internet once. Marshal does not install Node.js.
- **Without Node.js Marshal opens, but Claude Code and Codex do not start.** The message says what is missing, a card offers the one step that helps, and work that waits is kept. Antigravity and OpenCode do not need Node.js.

**While work runs**

- **Leaving stops nothing.** Close the terminal and open `marshal` again later: the workers went on.
- **See what a worker does.** Its lane shows the current step, its to-do list and for how long; its live output opens in the terminal and on the Web.
- **Live figures.** Limits with the time of their reset, running workers, the size of the conversation and the measured speed. What Marshal does not know it shows as unknown.
- **After a crash** Marshal says which work was cut off and keeps its files; you decide whether to build it again. **Continue** after a **Stop** starts the stopped task again.

**Deciding and delivering**

- **The mouse works in the terminal.** Cards, questions, lists and settings take one click.
- **Cards** show the choice, the reason and the answers in both places. One answer is enough.
- **Changes** open beside the conversation with `d`. The delivery card on the Web opens each merged task's changes and takes **Ask for changes**.
- **A finished task** says how long it took, what it changed and how many tokens the model wrote.
- **Clean-up.** When finished runs left records behind, a card says how much space they take. Nothing is removed without your answer.

The full list is in the [changelog](https://github.com/Zen1th53/marshal/blob/main/docs/CHANGELOG.md).

## What works differently

- **Auto is locked in this version and comes back soon.** You still see it, with a lock and "Soon", in the terminal and on the Web. In Manual you order each step of the same work.
- **A project that was in Auto opens in Manual** with its conversation, tasks, results and branches kept. An Auto run that had not finished is stopped, and nothing of it is delivered or merged. If you want an Auto run delivered, deliver it before you upgrade.
- **Claude Code and Codex do not start without Node.js 22 or newer.** See "Adapters for Claude Code and Codex" above. A few Codex settings cannot be used with Marshal; Codex then does not start, and the message names the setting.
- The terminal starts in the message line. Press `Tab` before single keys such as `w`.
- Workers have no window of their own. **Ctrl+K**, then **Open worker**, shows what a running worker prints.
- `q` only leaves the terminal. To stop work, use **Stop**.
- The chat in the provider's own window (`/view chat tmux`) is gone. A saved choice is ignored.
- `/takeover <worker>` stops a worker and goes on with its conversation yourself, in the worker's folder. `/end` closes it, and **Continue** gives the task back to Marshal.
- When a Codex account runs out, Marshal asks before it switches to another. In Manual it also asks before it moves work to another provider.
- A request nobody answered is never granted. It waits for you as a card.
- An agent's `sudo`, `doas`, `sudoedit`, `su`, `pkexec` or `run0` command is refused, and no approval can allow it.
- Only you can change safety limits, checks, the work mode, provider switches and worker commands.
- With Claude Code, the Marshal chat has Marshal's own tools and the project's `.mcp.json`. It no longer loads the services connected to your claude.ai account or your personal tool servers. `/marshal settings claude-chat-services on` brings them back.
- In the default edition, a check that could not run is named as not run and no longer blocks a merge. A check that fails still does.
- Edited project copies of `CAPABILITIES.yaml`, `PACK-VERSION.yaml` and `RUNTIME-VERSION.yaml` are no longer used.

## Upgrade

- If you use Claude Code or Codex, install Node.js 22 or newer first (`node --version` shows yours).
- Run `/update install` in Marshal, `marshal update install`, or the installer again.
- Projects from 1.0.x open with their saved settings, runs and task results. The conversation with the Marshal goes on where the provider can continue it; its older text is not shown.
- If the older Marshal is still running, Marshal asks whether to finish there or to stop it and continue here. If only its chat may still be open, you start a new conversation or close the old one first.
- You can remove tmux if nothing else on your computer needs it.
- Before you go back to 1.0.8, close every Marshal window and page and wait about five minutes until it has ended: 1.0.8 does not notice that a newer one is still running. 1.0.8 needs tmux.
- Details: [Upgrading to 1.1.0](https://github.com/Zen1th53/marshal/blob/main/docs/upgrading.md#upgrading-to-110).

## Tried with real providers

Most of this version was tested with stand-ins that play the provider. What ran with a real one:

| Provider | What was tried |
|---|---|
| Codex | Full sessions on Linux with earlier builds of this version: orders in Manual, and goals in Auto (now locked), built, tested, reviewed and delivered. The faults they found were corrected afterwards. |
| Claude Code | Full sessions on Linux with earlier builds of this version: orders in Manual and a goal in Auto (now locked), built, tested, reviewed and delivered. The corrections made afterwards were tried with stand-ins only. |
| Antigravity | One short check of its connection as the Marshal, not a full session. |
| OpenCode | Not with a real account in this version. |

The full sessions with Codex and Claude Code ran on Marshal's own direct connection, which this version no longer has. Over the adapters:

- **Codex:** one conversation of your own with a real account, with an earlier build. Answers, a file change with your permission, stopping and coming back worked. The faults it found were corrected as far as the adapter allows; the corrections were not tried with a real account.
- **Claude Code:** one run with a real account, with an earlier build. Your own conversation worked: answers, a command and a file change with your permission, stopping, leaving and coming back. One order in Manual was built and merged. The faults it found were corrected, except that what a command printed before you stopped it cannot be shown; the corrections were tried with stand-ins only.
- **Planning, reviews and the final check** of both, and the Marshal chat and workers with Codex: stand-ins only.

Also tried with stand-ins only: another provider taking over a conversation or a build, waiting for a limit to reset, `/takeover`, choosing by the mouse in this last form, and every run on macOS.

If something behaves differently with your provider, please [tell us](https://github.com/Zen1th53/marshal/issues).

## Known limits

- With a snap, flatpak or unknown browser, the Board's one-use link shows in the computer's process list for a moment.
- Marshal recognises secrets by their form. A password with no recognisable form or name beside it stays readable in a worker's saved output.
- Antigravity cannot be the Marshal in a project with its own `.agents/hooks.json`, and Marshal says so.
- OpenCode does worker tasks and reviews; it cannot be the Marshal.

The files below are the default edition. For those who build the governed edition themselves:

- On Linux, Codex and OpenCode cannot complete work inside Marshal's boundary.
- On macOS it can open for planning and review only, because its workers need Linux. This was not tried on a Mac.
- Its Marshal chat asks before each tool, and changes project files when you allow it.
- Antigravity can be chosen as the Marshal, but its chat does not start there yet.
