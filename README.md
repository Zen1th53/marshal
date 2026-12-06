<div align="center">

# Marshal

### Plan with one AI. Let other AIs build it. Stay in charge.

**Marshal is a free, open-source orchestrator for the coding agents you already use.
Claude Code, Codex, OpenCode and Antigravity work as one team: one plans with you,
others build in parallel Git worktrees, in Auto every hand-in is checked before it merges,
and you follow and steer it all from a local Web Board.**

[![CI](https://github.com/Zen1th53/marshal/actions/workflows/ci.yml/badge.svg)](https://github.com/Zen1th53/marshal/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/Zen1th53/marshal?color=blue)](https://github.com/Zen1th53/marshal/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/Zen1th53/marshal)](https://go.dev)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL--3.0--only-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-Linux%20%7C%20macOS%20%7C%20Windows%20(WSL)-informational)](#requirements)
[![Status: early release](https://img.shields.io/badge/status-early%20release-orange.svg)](https://marshal.blackhat.uz)

**[Documentation → marshal.blackhat.uz/docs](https://marshal.blackhat.uz/docs/)**

<p align="center">
  <img src=".github/assets/web-work.png" alt="The Marshal Web Board's Work section during a real run on a Mac: the stages goal, requirements, design, architecture and tasks are done and build is in progress; four tasks (color, done, due, export) are building in parallel on codex and claude workers, with a live table of workers, their model, step, running time and last signal." width="100%">
  <br>
  <sub>The Web Board during a real run on a Mac: four tasks build in parallel on Codex and Claude Code workers.</sub>
</p>

<table>
  <tr>
    <td width="40%"><img src=".github/assets/web-team.png" alt="The Team section: each provider's role, model and limits per model group and window, such as codex 84% of its 5-hour window left and agy's Claude and GPT group at 0% until Nov 26." width="100%"><br><sub><b>Team</b>: who does what, and each provider's limits per model group and window.</sub></td>
    <td width="40%"><img src=".github/assets/web-architecture.png" alt="The architecture review page: the proposed parts (cli, store, format, export, task) grouped by area with their links, and the Accept architecture button." width="100%"><br><sub><b>Architecture</b>: the Marshal proposes, only you accept.</sub></td>
    <td width="20%"><img src=".github/assets/web-phone.png" alt="The Work section on a narrow screen with bottom navigation: Home, Work, Arch, Team, Activity." width="100%"><br><sub>Narrow screens get their own layout.</sub></td>
  </tr>
</table>

[What you get](#what-you-get) ·
[Set up](#set-up-with-your-agent) ·
[How it works](#how-it-works) ·
[Why Marshal](#why-marshal) ·
[The Board](#the-board) ·
[FAQ](docs/faq.md) ·
[Docs](#documentation)

</div>

## What you get

- **Agree before anything is built.** In Auto, the Marshal turns your goal into a requirements
  card you confirm, then proposes the project's architecture, which only you can accept (on the
  Board or in the browser).
- **Draft or revise the architecture from code.** In the default edition, opening the architecture
  with the Marshal chat running can draft the structure of an existing project. After a code
  change, `marshal architecture sync` prepares a revision of the accepted architecture for your
  review. [Architecture workspace](docs/architecture-workspace.md)
- **Auto or Manual, chosen once per project.** Auto runs every stage for you. In Manual (default
  edition) the Marshal chat is as free as plain Claude Code or Codex: it does plain orders itself,
  and a worker, a review or a merge happens only when you ask. Nothing is forced and nothing is
  pushed unless you ask. [How →](docs/getting-started.md#working-in-manual)
- **Parallel workers.** Codex, Claude Code and the others build separate tasks at the same time,
  each in its own Git worktree and branch. In the default edition, several workers can share one
  provider and model.
- **Architecture carried into the work.** The accepted architecture splits the project into
  parts, and each part lists its files. In the default edition, a worker is given the parts its
  task belongs to. In Auto under the enforce policy, hand-in can return changes outside those
  parts, new unowned source, or newly undeclared imports. Compiled architectures resolve
  Go, JavaScript, TypeScript and Python imports, including scripts in Vue and Svelte files.
  A change to an existing unowned file is reported as an ownership warning.
- **Checked before it merges (Auto).** In Auto, every hand-in is reviewed by the Marshal and its
  task's checks run before it merges. By default, each hand-in also gets an independent review.
  At the end, a final check in a fresh session runs the checks again on the merged result; any
  provider that is ready can do it, and Marshal records which model checked which commit. In
  Manual (default edition), review and checks happen only when you ask: a merge puts a hand-in
  on your branch even if nobody reviewed it.
- **A Web Board as the cockpit.** A local page (127.0.0.1, opened with a one-use link) shows Home,
  Work, Architecture, Team, Activity and Settings. Inspect architecture findings on the
  diagram, filter them and open details in place. Zoom, pan and select in every architecture
  diagram with the mouse, keyboard or touch. A button works once, and only for the card the page
  shows: if the card changed in the meantime, the click is refused and the page shows the Board
  as it is now.
- **Runs that outlive the terminal.** Plain `marshal` runs in a tmux session: close the terminal
  window and the Marshal, its chat and the workers keep running, and `marshal` returns to them.
  `marshal serve` goes one step further and hosts the project without a Board: workers, reviews
  and Board decisions keep going after you close the Board too. Attach a Board with
  `marshal tui --serve-host`. [How →](#keep-runs-going-without-a-terminal)
- **Limits you can see.** Each provider's limits per model group and window, with reset times;
  when one group is spent, the others keep working.
- **Honest readiness and explicit consent.** Setup asks before changing the repository;
  readiness shows missing checks and blockers. Updates show both versions and ask before installing.
- **A short terminal home.** One screen in the terminal (state, what is happening, what is needed
  from you), with the Marshal chat one key away.

## Set up with your agent

Paste this into Claude Code or Codex. It installs Marshal, checks Git, tmux and your coding
agents, fixes what is safe to fix, and tells you what is left. It does not create a project
and does not touch your repositories.

<!-- setup-prompt:start -->
````text
Set up Marshal (https://github.com/Zen1th53/marshal) on this computer. Marshal is a terminal tool that runs coding agents (Claude Code, Codex, OpenCode, Antigravity) as one team. Install it, check that everything it needs is present, fix what is safe to fix, and tell me what is left.

Rules for this job:
- Do not create a test project. Do not run `marshal init`, `marshal doctor` or `marshal` itself, and do not change any Git repository.
- Never use sudo or install system packages without first showing me the exact command and getting my yes.
- Do not sign in to anything for me, and do not read, print or copy credentials or tokens.
- Do not run `claude auth status`: it rewrites Claude Code's settings file. Use only the read-only checks below.
- Run every check from a new empty folder: cd "$(mktemp -d)"
- If your sandbox blocks network access or installing into my home folder, ask me to allow it for this job.

1. Platform. Run `uname -s`, `uname -m` and `uname -r`.
   - Supported: Linux or macOS (Darwin) on x86_64/amd64 or arm64/aarch64.
   - If `uname -r` contains "microsoft" (any case), this is Windows WSL. It must be WSL2 ("WSL2" in `uname -r`). Everything below happens inside this Linux system; tools installed on the Windows side do not count.
   - Anything else (plain Windows, another CPU): stop and tell me there is no Marshal release for it.

2. Install and set up. Run exactly:
   curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
   It downloads the release for this machine, verifies its checksum, installs `marshal` into ~/.local/bin (or $MARSHAL_INSTALL_DIR if I set it), adds that folder to PATH in my shell's startup file, checks Git and tmux (installing them with Homebrew on macOS), lists the coding agents it finds and registers the anonymous install count. It never runs sudo without a terminal to answer. If it fails, show me its last lines and stop.

3. Left to do. If the installer printed "Left to do:", go through it:
   - A PATH line: run it in this session (export PATH="$HOME/.local/bin:$PATH").
   - A sudo command (Git or tmux on Linux): show it to me and run it only after I say yes. Check `git --version` / `tmux -V` again afterwards.
   - macOS without Homebrew and no Git: ask me to run `xcode-select --install` (it opens a dialog).
   - "too old" tmux that the package manager cannot upgrade (Ubuntu 22.04 ships 3.2a): do not build it from source. Tell me I need Ubuntu 24.04 or newer, Debian 12 or newer, or a tmux built from source.
   Then `marshal version` must print a line that starts with "Marshal v".

4. Readiness. Run `marshal setup status`. It only reports and changes nothing. In this empty folder "No project is open" and "This directory is not part of a Git repository" are expected; ignore them. Tell me about any other line whose status is not READY or OPTIONAL.

5. Coding agents. For each of claude, codex, opencode and agy: run `command -v <name>` and, if found, `<name> --version`. Marshal needs at least one. Reviews and final checks use fresh sessions; another provider is preferred when available, but the same provider can be used in a new session. Do not install any of them unless I ask.
   Sign-in, read-only only:
   - codex: run `codex login status`.
   - claude, opencode, agy: there is no read-only check. Report "installed, sign-in not checked" and tell me how to sign in: Claude Code: run `claude` and use /login. OpenCode: run `opencode auth login`. Antigravity: sign in inside the Antigravity app.

6. Telemetry. Run `marshal telemetry status`. Tell me in one line: Marshal sends anonymous usage telemetry (a random install ID, a public signing key made on this computer, the version, OS and CPU type, the run mode (standard or ultra), and start and heartbeat times; never code, prompts or file paths), and `marshal telemetry disable` turns it off. Do not change it yourself.

7. Report. Finish with this short report and nothing after it:
   Marshal: <version> at <path> (PATH: ok | added to <file> | needs fixing)
   Platform: <Linux | macOS | WSL2> <cpu>
   Git: <version | missing>
   tmux: <version> (<ok | too old | missing>)
   Agents: <name: version, signed in | not signed in | sign-in not checked>, one per installed agent; "none found" if none
   Fixed: <what you changed, or "nothing">
   Needs you: <one line per remaining step, or "nothing">
   Telemetry: <on | off> (marshal telemetry disable turns it off)
   Next, check the installed version with `marshal version`, then open a Git repository with `cd /path/to/your/repository && marshal`.
````
<!-- setup-prompt:end -->

Or install it yourself (Linux, macOS, Windows via WSL2; checksum-verified, no sudo):

```bash
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

The installer counts the install anonymously. To install without being counted, run the installer with telemetry off: `curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | MARSHAL_CLOUD_ENDPOINT=off sh`. The installer then saves telemetry as disabled, so it stays off afterwards (`marshal telemetry enable` turns it back on).

Then, in a Git repository of yours, run `marshal`. The first time, it shows what it will commit
(three small config files, on your current branch) and how many uncommitted files workers will
not see, and asks before it changes anything. Choose who plans, check the readiness
list (sign in to any provider it marks), and choose the work mode: `Shift+A` for Auto or
`Shift+M` for Manual (the Web Board's Home has the same two buttons). You are asked once per
project.

In Auto, say what you want built with `s` or in the
Marshal chat. Confirm the requirements card with `y`, then `Enter` a moment later, on the Board
(or edit an answer with `e` then the line's letter); the *From you* line shows both keys. When
the **Accept architecture** card waits, press `a` to open the architecture in your browser and
accept it there, or press `o` and then `Enter` twice to accept it on the Board. That is the
owner gate, and accepting starts the work: the Marshal then writes the task plan, approves it
itself (you are not asked again), starts the workers, and runs a final independent check.

In Manual (default edition), open the Marshal chat (`Enter`) and give orders in plain words, as
many as you want. The chat keeps the provider's own tools and permission prompts and does plain
orders itself ("fix this line", "run the tests", "commit"). Ask for a worker ("have a worker add
…") and the order becomes its own run with one task; several worker orders build side by side.
"merge order-1" puts an order on your branch. No architecture, review, merge, push or close is
forced. In the governed edition the Marshal tells you which command to type, and review and a
passing final check stay required. [Manual from zero →](docs/getting-started.md#working-in-manual)

You need at least one coding agent CLI, installed and signed in ([requirements](#requirements)); Marshal has no model costs of its own.

**Telemetry:** Marshal sends anonymous usage telemetry (a random install ID, a public signing key
made on your computer, the version, OS/architecture, the run mode (`standard` or `ultra`), and
start and heartbeat times; never code, prompts, paths or commands).
`marshal telemetry disable` turns it off. [Exactly what is sent →](docs/telemetry.md)

**Known issues in 0.4.12**, both fixed in 0.4.13: in Auto, the architecture check could send a
finished task back when its test used a part that shares a file with other parts; and a new
Marshal chat opened with one greeting turn you did not type (`Hello.`).
[Details →](docs/troubleshooting.md#known-issues-in-0412)

---

## How it works

```text
  you ──goal──▶ MARSHAL ──architecture──▶ you accept (Board or browser)
                   │
                   ▼
                 plan: small tasks, each with files, criteria and a check
                   │
        ┌──────────┼──────────┐
        ▼          ▼          ▼
     worker     worker     worker        each in its own git worktree
    (codex)    (claude)   (opencode)
        └──────────┼──────────┘
                   ▼
     review in a fresh agent session ──▶  independent verifier runs the checks
                   │
                   ▼
         merged and closed to your branch
```

1. **Plan together.** One agent is the *Marshal*. It reads the repository,
   asks only questions that change the plan, and drafts an architecture you
   accept or send back.
2. **Build in isolation.** The plan is split into small tasks. Each task names
   its files, acceptance criteria and a check command, and runs in its own Git
   worktree and branch, so parallel workers never overwrite each other.
3. **Checked before it merges.** Hand-ins run their task checks and, by default,
   receive independent review in a fresh session. Then a final check runs the checks
   again on the merged result; the run is not delivered without it. Any provider
   that is ready can do it, in a fresh session, and Marshal records which model
   checked which commit. If no provider can, work pauses and says why.
4. **Delivery to your branch.** Accepted tasks merge and the run closes to your
   project's branch: the one Marshal was set up on, often `main`. The close message
   names it. Marshal saves a record of the delivery and checks it again after an
   interruption; a task cannot skip a step such as review.

That is Auto. In Manual nothing starts on its own: each step waits for your order, and the
planning stages are optional. In the default edition the Marshal chat also does plain orders
itself, and review and the final check are optional. [Full lifecycle →](docs/how-it-works.md)

---

## Why Marshal

Coding agents are good at writing code and bad at knowing when they are wrong.
With one agent, the same model plans, writes, tests and approves its own work.
With several agents, you become the glue: copying context between terminals,
keeping them out of each other's files and checking every claim yourself.

Marshal turns that into a process:

- **One conversation, a whole team.** You talk to one Marshal. It plans,
  dispatches and checks; you make the decisions that matter.
- **Independent review.** Another provider reviews the work when one is free;
  otherwise a fresh session of the same one, which never sees the worker's conversation.
- **A separate worktree per task.** A worktree and branch per task, a declared
  file scope, and a hand-in with commit digests and check results.
- **Live and honest state.** The Board shows tasks, lanes, decisions and
  activity as they happen. Nothing is marked done without its check.
- **Shared memory.** Design artifacts, session imports, task outcomes and explicit memory notes are recorded
  and reviewed (kept or rejected). Later workers receive relevant durable or verified records
  within their scope, freshness and context limits; raw session history is excluded. Recall is also
  available through the local MCP server (`marshal mcp serve`).
- **Your tools, your accounts.** Marshal drives the official CLIs you already
  have. It is a single Go binary with state in `.marshal/` inside your repo.

---

## The Board

<p align="center">
  <img src=".github/assets/demo.gif" alt="A real Marshal run on a Mac in the terminal, sped up: Claude Code is picked as the Marshal, the goal is said from the Board, the Marshal asks one question and fills the requirements card, the requirements are confirmed, the architecture is accepted in the browser, Codex builds four tasks in parallel, each task is reviewed and merged, and the run ends DONE with all four on main." width="100%">
  <br>
  <sub>The terminal side of a real run on a Mac, sped up: say the goal → confirm the requirements → accept the architecture in the browser → four tasks build in parallel → reviewed and merged → DONE.</sub>
</p>

`marshal` opens a tmux workspace: the Marshal chat docks on the left, the Board
on the right. The chat opens in the provider's own interface (Claude Code, Codex,
Antigravity or OpenCode). `/view chat native` picks Marshal's own chat instead, where
Marshal shows the messages and replies itself; `/view chat tmux` goes back. In this
command `native` means Marshal's own chat, not the provider's interface.
The terminal Board is one short screen; the **Web Board** is the
full interface. No browser tab opens by itself: press `w` to open it.

```text
 MARSHAL · marshal-work · Auto · RUNNING · 8 workers · 19:31

 Now:       8 running · 4 queued (5/12 done)
 From you:  nothing
 Web:       open with w
 ⏎ chat   w web   s say   r run   i inbox   c checks   ? keys   q quit
```

- **Now**: what is happening, in one sentence.
- **From you**: `nothing`, or the one thing that needs you. A safe step (retry a stuck task,
  move it and continue, resume, confirm the requirements) is named with its key, `y`; `y` asks
  first, and `Enter` a moment later does it. A decision with authority (allow or deny a request,
  a gate, the architecture, stopping the run) says `open the web to decide (w) · o decides here`.
  When the Marshal asked you something in its chat, it says so: `Enter` opens the chat.
- **Web**: where the Web Board is: `open with w` until you open it. Its private link is never on
  the home screen: `w` opens your browser on a fresh one-use link, `/marshal web copy` copies one
  for another screen, and on a computer with no display `/marshal web` (or `w`) shows the link.
  No browser tab opens at start unless you set `MARSHAL_WEB_OPEN=1` or
  `/marshal settings web-auto-open on`.
- The Web Board shows the plan, lanes, tasks, workers, activity, the Marshal's steps and
  requests, the readiness checklist and every card with its buttons.

| Key | Action |
|---|---|
| `Enter` / `F11` | Open the Marshal chat; `F11` switches between chat and the Board |
| `Shift+A` / `Shift+M` | On a new project, before the first goal: choose Auto or Manual |
| `y` | Do the safe step **From you** names. It asks first; `Enter` a moment later does it |
| `w` | Open the Web Board (`/marshal web copy` copies a fresh link instead) |
| `s` | Say something to the Marshal from the Board |
| `a` | Open the architecture in your browser (you can accept it there) |
| `o` | Open the card that waits for you. On the architecture card, `Enter`, then `Enter` again a moment later, accepts it in the terminal |
| `m` | Change the Marshal's provider (`/model select <provider> <model>` chooses its model) |
| `Space` or `Ctrl+K` | Action palette |
| `Ctrl+X` | Stop all workers (press twice on the Board); the Marshal, its chat and the run stay. In the chat or a worker window it stays there |
| `q` | Quit. It always asks first; with nothing open, `Enter` a moment later quits. While work runs, a run is open or the Marshal chat is open: `Enter` detaches (work keeps running; `marshal` returns), `s` then `Enter` stops everything. Text typed on the Board never runs as keys |
| `?` | Every key |

The views (`2`–`8`) still open over the Board. `/task-model <id>` changes the model a task
runs on. The final check runs in a fresh session, separate from the workers and reviewers.
Marshal prefers a provider other than the one that built the work, and records which
provider and model checked which commit.
`/marshal settings final-provider <any|codex|claude|opencode|agy>` chooses the provider
for upcoming runs. If Marshal cannot tell from the provider's own records which model
ran the check, the check is not recorded. In Auto and in the governed edition the run is
not delivered without the final check. [All screens and keys →](docs/board-and-keys.md)

### Keep runs going without a terminal

```sh
marshal serve                 # host for this project; runs and the Web Board stay up
marshal tui --serve-host      # attach the TUI; closing it leaves the host running
marshal board                 # open the Web Board
```

`marshal serve` owns the run: workers, reviews and Board decisions keep going after you
close the Board or the terminal it was opened from. Stop it with `Ctrl-C`. Board buttons and
one-use Board links need a local secret that Marshal creates by itself; you do nothing. In
the governed edition they also stay off until Marshal has tested at start that workers cannot
reach its control sockets; if that test fails, the Board stays read-only and says why. Plain
`marshal` runs everything inside the Board's own process, in a tmux session: closing the
terminal window only detaches and the work goes on, but stopping everything (`q`, `s`, then
`Enter`) ends the work in progress. [Details →](docs/getting-started.md#running-without-a-terminal-attached)

---

## Requirements

- Linux or macOS (amd64 or Apple Silicon/arm64). On Windows, use WSL2: run
  the installer inside your WSL2 Linux distribution.
- In the standard release, workers run on your host in Git worktrees on Linux
  and macOS (amd64/arm64); Antigravity (`agy`) workers run on Linux only.
  The governed edition (`-tags governed`), which adds Marshal's own confinement around
  workers, runs its workers on Linux only (amd64 or arm64).
- Git and tmux 3.3a or newer
- At least one provider CLI, installed and signed in:
  `claude` (Claude Code), `codex` (OpenAI Codex), `opencode` (OpenCode) or
  `agy` (Antigravity). Two or more providers enable cross-provider review.

Check your setup with `marshal doctor`. To verify a provider with a model call,
open the Providers view (`4`), then press `v` and `Enter`.

Build from source instead:

```bash
git clone https://github.com/Zen1th53/marshal.git && cd marshal
go build -o marshal ./cmd/marshal && mkdir -p ~/.local/bin && install -m 755 marshal ~/.local/bin/marshal
```

> [!WARNING]
> **Workers run on your machine, as you.** A worker has its own copy of the code
> (a Git worktree), but it runs as you: it can read and change other files on this
> computer and use the network, within what its provider allows. In the default edition each agent runs with its provider's own
> sandbox and permission settings; the governed edition adds Marshal's OS
> confinement. Use a dedicated project directory and review the architecture
> before you accept it; in Auto the Marshal approves the plan itself. Marshal
> refuses `/` and your home directory as a project root.

---

## Questions

How Marshal differs from running one agent directly, what it costs, which platforms it runs on
and how ready it is: [FAQ →](docs/faq.md)

---

## Documentation

- [Set up with your agent](docs/SETUP-PROMPT.md) · [Installation](docs/installation.md) · [Getting started](docs/getting-started.md) · [How a run works](docs/how-it-works.md)
- [The Board and keys](docs/board-and-keys.md) · [Providers](docs/providers.md) · [Memory and MCP](docs/memory-and-mcp.md)
- [Configuration](docs/configuration.md) · [Telemetry](docs/telemetry.md) · [FAQ](docs/faq.md) · [Troubleshooting](docs/troubleshooting.md)
- [Upgrading](docs/upgrading.md) · [Changelog](docs/CHANGELOG.md)

## Contributing

Issues and pull requests are welcome. Read [CONTRIBUTING](.github/CONTRIBUTING.md)
first. Contributions require the contributor agreement described there.

## License

Marshal is licensed under the GNU Affero General Public License v3.0
(AGPL-3.0-only), with commercial licences available. See
[LICENSING.md](docs/legal/LICENSING.md) and
[COMMERCIAL-LICENSING.md](docs/legal/COMMERCIAL-LICENSING.md). Bundled
open-source components are listed in
[docs/legal/THIRD_PARTY_NOTICES.md](docs/legal/THIRD_PARTY_NOTICES.md).
