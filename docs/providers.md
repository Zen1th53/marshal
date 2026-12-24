# Providers and Harness Verification

Marshal orchestrates multiple AI coding agents across your project. Instead of relying on a single provider for planning, execution, and verification, Marshal coordinates different CLIs to ensure balanced, independently verified work.

> [!WARNING]
> **Host Execution Notice**: In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement. Ensure you trust the goals and instructions given to each provider.

---

## Supported Providers

Marshal supports four runtime providers out of the box:

| Provider | Binary | Roles | Authentication / Setup |
|---|---|---|---|
| **Claude Code** | `claude` | Marshal, Worker, Reviewer, or final checker | Run `claude` and sign in |
| **OpenAI Codex** | `codex` | Marshal, Worker, Reviewer, or final checker | Run `codex login` |
| **OpenCode** | `opencode` | Worker and hand-in reviewer | Sign in with `opencode auth login` |
| **Antigravity** | `agy` | Marshal, Worker (Linux only), Reviewer, or final checker | Run `agy` and sign in |

Marshal uses the CLIs already installed on your system. It does not bundle agent binaries, proxy credentials, or manage API billing.

In the default edition each provider runs in its own sandbox and permission
modes: Codex workers use Codex's `workspace-write` mode in the task worktree,
and Claude workers use `acceptEdits`. Marshal adds no OS sandbox of its own, so
Codex also works as the Marshal on macOS. The governed edition keeps Marshal's
confinement. Details are in
[Configuration](configuration.md#provider-sandboxes-and-governed-confinement).

Claude Code workers run headlessly with `acceptEdits`. Shell commands that
need permission can be denied because there is no interactive approval. The
worker brief asks Claude to explain blocked work in its final reply. Marshal
runs any approved task checks on the recorded result when checks are enabled.
A task that still needs a denied shell command may require you to run it.

In the default edition, several workers can run on one provider and model at
once. For example, two
or three OpenCode workers on the same model share one sign-in, and each keeps
its own session, state and socket. See [Concurrency](configuration.md#concurrency).

## What workers may run and read

In the default edition the owner can extend a project's permissions on either Board under Settings or by typing these commands in chat. The Marshal chat's setting tool cannot grant access. Changes apply to the next Auto or Manual build, including in an existing run. Leave the value empty or use `""` to clear it.

```text
/marshal settings worker-allow-commands php, node, npx
/marshal settings worker-read-dirs ~/work/acme-specs
```

Separate command prefixes and folders with commas. Use absolute paths or `~/` for existing folders. Marshal checks them again at launch and refuses the filesystem root, home itself, SSH and provider state, Marshal state and their enclosing folders. Folder grants are read only. Command grants can run project code, so grant only programs you trust. Specific runners such as `node --test`, `npx vitest` and `php vendor/bin/phpunit` already work without granting a whole interpreter.

If a provider refuses a tool, see [A worker was not allowed to do something](troubleshooting.md#a-worker-was-not-allowed-to-do-something) for how to interpret the message and retry the order.

For a compound owner check such as `cd tools && node check.mjs && node --version`, follow the single `sh` invocation in the worker brief. Marshal writes a separate script in each worktree's Git directory and authorizes that exact invocation. If the script path contains spaces or shell metacharacters, or creation fails, the brief leaves the check to Marshal at hand-in. Marshal still verifies the recorded result independently.

**Claude Code** receives the additional command prefixes and folder Read rules with explicit Edit and Write denials. Claude loads its user configuration. Marshal also merges allows and denies from the main checkout's `.claude/settings.json` and `.claude/settings.local.json` so ignored local rules can follow a task into its worktree.

**Antigravity (agy)** receives the additional prefixes and uses `read_file(D/)` to list and read files in each granted folder. Marshal merges its built-in rules with the owner's allows and denies from `~/.gemini/antigravity-cli/settings.json`. Denies take precedence. Marshal leaves the file untouched and reports an unreadable or malformed file once in Activity.

**Codex** keeps its own configuration and `--sandbox workspace-write`. A local macOS workspace sandbox check read a sibling file and ran Node without either grant. Codex receives the same compound check instructions.

**OpenCode** keeps its existing permissions and check workflow, apart from the rule about [commands as root](#commands-as-root). Neither setting changes OpenCode or the governed edition. An OpenCode worker starts only when it really uses the chosen model; otherwise the task stops and says so. Its hand-in lists the permission requests that were refused, and Marshal waits for its sub-agents to finish.

## Final check

The final check is not tied to one provider. Any enabled provider that is
installed, has tool access and capacity, and passes its identity checks can
perform it in a fresh session, distinct from worker and review sessions. Marshal
prefers a family that did not implement the work. Set
`/marshal settings final-provider <any|codex|claude|opencode|agy>` to pin a
family for the next run. The check records the observed model and exact commit;
if no provider qualifies, the run pauses with the reason.

## Choosing the Marshal

The Marshal is the provider you talk to. Claude Code, Codex or Antigravity
can be the Marshal. OpenCode remains available for worker tasks and hand-in reviews.

> [!IMPORTANT]
> As the Marshal, Antigravity has so far run only with a stand-in engine and in
> one short live probe of its structured mode, not in a full real session. In the
> governed edition it can be chosen, but its chat does not start yet.

- **At first start**, an engine is ready when it is installed, switched on in the
  project's settings, signed in and not out of limit. When several are ready, the
  terminal Console asks which one is your Marshal. When exactly one is ready,
  Marshal takes it and says so, with the engines it left out and why. While none
  is known to be ready, the Console asks too. On the Web, type
  `/marshal model <provider>`.
- **At a later start** the one you chose stays while it can work. When it cannot,
  for example because it is out of limit, and another one is ready, Marshal
  changes nothing by itself: the terminal Console says why and asks who goes on.
  Claude Code plans on `opus` and Codex on `gpt-6.2-sol` when the installed CLI offers them, unless you chose a model.
  Marshal's reviews and its final check on Claude Code also use `opus`, and workers use the model in `claude-worker-model`. Marshal never takes Fable by itself, not even when another model is at its limit or that setting is `none`: it runs only when you name it.
- **Later**, choose **Change the Marshal** from **Ctrl+K**. Move to a row and press `Enter` a moment
  later; `Esc` keeps the current Marshal. `/marshal model <provider>` does the
  same. If a step is running, the switch waits until it ends.
- **A provider that is out of limit** cannot be chosen: the picker stays open
  and says why and until when. At first start such a provider is not taken.
- **The model** is chosen with `/model select <provider> <model>`; see
  [Model selection](#model-selection-and-configuration).

When you switch to another provider and later back, the chat continues that
provider's own earlier conversation.

## Commands as root

Marshal never runs commands as root. The rules it gives Claude Code,
Antigravity and OpenCode deny `sudo`, `doas`, `sudoedit`, `su`, `pkexec` and
`run0`, for the Marshal chat, for workers and for reviews, and an approval on the
Board cannot allow them. Where Claude Code plans or reviews, it has no shell at all.
Codex workers of the governed edition get the same rule. When Codex reports such a
refused command, Activity says so. Codex workers of the default edition, and Codex
reviews, run in Codex's own sandbox, which does not let a program switch to root.
If you need such a command, run it yourself in your own terminal.

When an agent asks before it runs a command, Marshal also finds these programs inside
`if …; then …`, after a redirection, through `env`, `sh -c` or `xargs`, and in
quotes. When a command's name is only known at run time (`$S`, `$(which sudo)`),
it is refused if one of these programs is named anywhere in the line. Marshal can
only judge what is written in the command. It does not see inside a script or
Makefile, a name put together from several parts, or code for an interpreter
such as `python -c`.

In a [conversation of your own](#conversations-of-your-own), Claude Code, Codex
and Antigravity get the same rule, also for commands they would run without
asking. Where it does not hold, Activity says so. For Antigravity the rule is a
temporary file, `.agents/hooks.json`, which Marshal keeps out of Git and removes
at the end. A hooks file of your own is never changed.

In the default edition the Marshal chat with Antigravity uses the same temporary
file. It also refuses tool calls that name Marshal's private files; a script that
opens one without naming it is stopped only by Antigravity's own question to you.
If the project has an `.agents/hooks.json` of its own, Antigravity cannot be the
Marshal there, and Marshal says so.

A Codex Marshal chat that keeps your own Codex approval settings (the Manual
chat, or any chat in the governed edition) gets the same rule from a temporary file,
`.codex/rules/marshal-session-*.rules` in the project. Marshal keeps it out of Git and removes it when the session ends, or at
the next start after a crash. Your own rules files are never changed. While the
file is there, it also applies to a Codex you start yourself in that project.

Codex reads project rules only in a project it trusts. If it does not trust this
one, or Marshal cannot add the file, Activity says that `sudo` is not blocked in
that chat; decline a `sudo` prompt there. The same holds for any other provider
you start with your own `--settings`.

## Marshal chat

Marshal draws the Marshal chat itself, on the left of the Board, for every
provider ([Marshal chat](board-and-keys.md#marshal-chat)). What it may do
depends on the work mode.

When Claude Code is the Marshal, it has only Marshal's own tools and the tool servers in the project's `.mcp.json`, not the services connected to your claude.ai account, your personal tool servers or those of plugins; `/marshal settings claude-chat-services on` loads them too, and they can use very many tokens. Claude workers, reviewers and checkers get only Marshal's own tools, and your own `/claude` conversations load the tool servers that you have set up. Over the [ACP adapter](#acp-adapters) they leave out the services connected to your claude.ai account.

**In Manual (default edition)** Marshal adds no read-only settings: Claude Code
keeps its shell, and Codex uses the sandbox settings of your own
Codex configuration. The chat does
plain orders itself. A new chat opens empty, and Marshal types nothing
into it on its own.

- **Claude Code** asks before it uses a tool that needs your permission. The
  question comes to the Board inbox under **From you**, in the terminal and on
  the Web Board. There, **A** allows later
  asks like the one you saw for the rest of the chat session (a file tool inside
  the project, a fetch on the same host, a plain command with the same first two
  words), but every Git command that is not a plain read, and a command that
  chains or wraps others, still ask each time. The full rule is in
  [Manual planning controls](board-and-keys.md#manual-planning-controls).
- **Codex** works within its sandbox settings. Your own Codex approval setting
  decides whether it asks for what they do not allow; its questions come to the
  same places.

**In Auto** the Marshal plans and does not change your project itself. What
keeps it from doing so differs by provider:

- **Codex and Claude Code** (default edition) start read-only: Marshal starts
  Codex with a read-only
  permission profile and Claude Code in a permission mode that refuses, without
  asking, every write it was not given, so the CLI itself refuses project
  writes; only `.marshal/marshal` and `.marshal/proposals`, where the Marshal
  writes its plan files, stay writable.
- When **Codex** in the default edition needs more than that, it asks. Marshal
  itself refuses changes to project files and to Git outside a run; other
  questions come to you.
- **Antigravity** (default edition) starts in the mode in which it asks before
  each tool. Marshal allows its own tools and the plan files the Marshal writes
  in `.marshal/marshal` and `.marshal/proposals`, and refuses changes to
  project files and to Git outside a run. Everything else comes to you.
- The **governed edition** still starts a provider only when Marshal can
  confine it to read-only access, and otherwise offers its CLI tools instead
  of its chat. This holds in Manual too. Claude can be the Marshal there, and its
  questions before it uses a tool come as cards. When you allow a change to a
  project file, Claude makes it. Antigravity can be chosen
  there too, but its chat does not start yet: Marshal cannot confirm
  Antigravity inside its boundary.

Switching the work mode restarts an open chat, so it starts with the new
mode's settings.

Marshal names a provider's working Marshal as working: once its chat has
answered within the last
day, Home and `marshal doctor` no longer say its sign-in is not checked. Its
workers still need one check (`y` on Home or `v` in Providers). This does not
apply when the Marshal's provider is the only one that could run the final
check and none is checked (doctor then still names the planner check). A message
that was not confirmed as delivered is kept across a restart and is not sent
again by itself.

---

## Conversations of your own

`/claude`, `/codex`, `/agy` and `/opencode` open a conversation of your own with
that provider, beside the Marshal's. Marshal draws it, and no window of the
provider opens. What you write there goes to that provider only; it is never an
order to the Marshal.

- In it, `/` lists the commands, `@` the project files, and `↑` brings back what you sent.
- A conversation that you close in one window closes in the others too. A window with an unsent draft in it keeps it on the screen.
- `Enter` sends, `Esc` stops the answer, `Ctrl+Y` sends a copy of the last answer to your terminal, `F11` returns to Marshal. The conversation goes on until you close it with `/end` or Marshal closes; the same command comes back to it.
- `/end` closes the conversation. Its history stays in `/sessions`.
- `/model`, `/effort` and `/mode` show and change what the conversation uses. `/help` lists the provider's own commands.
- Claude Code's own `/context` adds about 15,000 tokens to the conversation when you type it. The context figure Marshal shows costs nothing.
- Codex sends a summary of its thinking only when your own Codex settings ask for one.
- `/claude new --add-dir <folder>` lets the provider work in one more folder. Repeat it for others. The provider's own settings still decide what it may do there.
- `/search on` or `off`, `/codex sandbox read-only` or `workspace-write` and `/codex approval on-request` or `never` open a new Codex conversation with that setting.
- `/claude resume <id>` and `/claude continue` go on with an earlier one; `/claude fork <id>` opens a copy of it.
- `/claude mcp`, `/codex features` and the provider's other programs run in this terminal, and the Board comes back when they end. So does `/claude login`. From a shell, `marshal claude login` (or `codex`, `agy`, `opencode`) signs in without the Board.

A project's own `.codex/config.toml` cannot change the sandbox of a Codex
conversation in Marshal. A `/codex` conversation may write in its folder and in
the folders you named, and is read-only if your own Codex configuration says so.
It never gets full access. In the Manual chat your own Codex configuration
decides the sandbox and the approvals; a file in the project does not. If your
configuration uses a permission profile of your own, name the sandbox when you
open a conversation: `/codex sandbox read-only` or `/codex sandbox workspace-write`.
When Codex starts with another sandbox than Marshal asked for, the conversation
does not open and Marshal says what differs. Command rules and MCP servers in a
project's `.codex` folder still count, so open only projects you trust with Codex.

Conversations of your own with Claude Code and Codex run over an
[ACP adapter](#acp-adapters).

`/takeover <worker>` stops a worker and goes on with its conversation yourself,
in the worker's own folder. The run stops with it. When you are done, close the
conversation with `/end`; **Continue** then gives the task back to Marshal.
The next worker starts with the files as you left them, whether you committed
them or not. It works in a new folder, and your files stay in the old one
too; files that Git ignores are only there. A task may still change only its own
files. If a file of yours is not in the result, the card names it and says where
it is kept, so that you can order it separately. While your conversation is open,
Marshal starts no worker on that task. When the worker's
conversation is not known, as in the governed edition, the worker keeps running;
`/takeover <worker> new` stops it and opens a new conversation in its folder.

## ACP adapters

The Agent Client Protocol (ACP) is an open protocol between a program like
Marshal and a coding agent. For Claude Code and for Codex, the Agent Client
Protocol organisation publishes an adapter that speaks it. Everything that
Marshal does with Claude Code or Codex runs over that adapter: the Marshal chat, planning,
workers, reviews, the final check and the
[conversations of your own](#conversations-of-your-own). There is no other way in the
default edition:

| | Codex | Claude Code |
|---|---|---|
| Adapter | `@agentclientprotocol/codex-acp` | `@agentclientprotocol/claude-agent-acp` |
| Needs | Codex 0.166.0 or newer | Claude Code 2.1.327 or newer |

**Both need Node.js 22 or newer with npm**
([how to get it](installation.md#nodejs-for-the-acp-adapters)). The conversation
uses the Claude Code or Codex that you installed, with its own sign-in.

Marshal still asks the installed program itself for things that need no model: its version,
your sign-in, the list of models and the limits of your account. Antigravity and OpenCode
have no adapter here and are not affected.

**The governed edition** still has Marshal's own connection. Its Marshal chat, planning,
workers, reviews and final check use it, and a conversation of your own uses it when the
adapter cannot be used or is turned off; the conversation says so.

**The download.** The first conversation that uses an adapter downloads it with your
npm, and a card shows the progress. In the governed edition the card first asks
you to press **Download the adapter**. Marshal puts it into its own folder, never
into a project, and never uses `sudo`:

- macOS: `~/Library/Application Support/Marshal/adapters`
- Linux: `~/.local/share/marshal/adapters`, or `marshal/adapters` in `$XDG_DATA_HOME`

**When the adapter cannot start,** nothing takes its place. The message says what is missing,
and a card has the one step that helps:

| What is missing | What you see | The step |
|---|---|---|
| Node.js 22 or newer | "Codex did not start: the ACP adapter needs Node.js 22 or newer, and …" | **How to get Node.js** |
| The download, for example without a network at the first use | "… did not start:" and the reason | **Try again** |
| A newer Claude Code or Codex | the version you have and the one it needs | update that program |
| Your sign-in | that the provider is not signed in | sign in, from the same screen |
| A setting of yours with a mistake | the file or folder, when the provider's message names it | correct it, then **Try again** |

A plan or a worker that meets this waits, and does not count as a failed attempt. It goes on
from where it stopped when you continue.

**New versions.** Marshal reads the ACP registry in the background. When a conversation next starts, it
installs a newer version of the same major version beside the one in use, and goes back to
the one before if the new one does not work. `MARSHAL_NO_UPDATE_CHECK=1` stops
that background look, for the adapters as for Marshal itself.

**In Settings,** each choice is one click, in the terminal (`/marshal settings`) and on
the Web:

- `claude-adapter-updates` and `codex-adapter-updates` follow the ACP registry, or stay
  on the version tested with this Marshal.
- `claude-adapter-version` and `codex-adapter-version` show the version in use, with
  **Update now** and **Remove**. A version that an open conversation uses is deleted later.

**Without a network** Marshal starts with the installed adapter, and looks for newer versions
again later. Only the first use needs the network. Marshal does not run the
install scripts of the adapters' packages.

The line at the message box of your own conversation names its connection: `ACP` with the
adapter's version. In the governed edition it can also be `direct`.

> [!NOTE]
> With its adapter, Claude Code applies the settings files, hooks and tool servers
> of the project folder without its question whether you trust the folder, as
> `claude -p` does. Do not open a project you do not trust with Claude Code in
> Marshal before you have read those files.

**What a conversation over an adapter does not have:**

- Both: going back to before an earlier message, and the provider's skills listed apart from
  its commands. Copying the whole conversation works.
- Claude Code: the services connected to your claude.ai account, and
  the speed of an answer. The conversation always starts in the mode that asks first, and
  with Opus when you have not chosen a model.
- Codex: the changes of an answer while it still runs, the note that another model answered, and Codex's own plan mode as a choice.
  In the Marshal chat, where your settings say `approval_policy = "never"` or `sandbox_mode = "danger-full-access"`,
  Codex asks you and stays in its workspace sandbox instead, and the conversation says so. With
  `approval_policy = "untrusted"`, a permission profile or another setting that the adapter cannot
  take, Codex does not start and the message names the setting. In the governed edition it uses the adapter
  only when your own Codex configuration has `approval_policy = "on-request"` and a `sandbox_mode`.

A conversation that an older Marshal held on its own connection goes on over the adapter:
Marshal keeps its text and tells it to the provider again with your next message.

The adapters run on macOS and Linux.

The adapters are not made by Anthropic or OpenAI, and Marshal is not affiliated
with either company or with the adapters' publisher. What a conversation costs
and which terms apply is between you and the provider. The licences are in the
[third-party notices](legal/THIRD_PARTY_NOTICES.md#acp-adapters).

## Harness Verification

Before assigning tasks to an agent provider, Marshal runs a **harness verification probe**.

### What Verification Proves

The harness probe tests the provider binary to verify:
1. **Binary Availability**: The command is present on `$PATH` and executable.
2. **Headless Protocol**: The provider runs non-interactively in a detached Git worktree and emits structured output.
3. **Probe Integrity**: The model responds with the exact verification handshake string (`MARSHAL_PROBE_OK`).
4. **Clean Worktree**: The probe instructs the model not to use tools or change files, and checks with `git status --porcelain` that the worktree is untouched.

If a probe times out, exits with a non-zero status, or produces invalid output, the provider is marked `unverified` or `limited` and will not be assigned tasks until re-verified.

The probe runs by itself the first time a plan routes work to a provider that has no current check. Once a provider has a current check, the default edition may run a task on any other model that check proved for the same installed CLI, and moves to another proven model when one is limited (in Auto; in Manual it asks you first), without a new check. A new CLI version needs a new check, which is made by itself the next time a plan uses the provider.

---

## How to Verify Providers

You can verify providers through several interfaces:

### 1. On the Board (TUI)

- **Automatically**: MARSHAL checks a provider by itself, with one model call, the first time a plan routes work to it. Home and the Web Board show no "not checked" prompt and no check button. The result is one line in Activity. A provider you switched off is never called, and a provider that dispatch would refuse for a limit (no quota left, or its model or the provider in a cooldown) is not called until the limit lifts. A failed check stops only the task that needed the provider: it is escalated with the code `provider_check` and a **From you** card names the cause. The check switches no provider on or off and moves no work to another provider; sign in, then retry the task and it is checked again.
- **Providers View**: Choose **Providers** from **Ctrl+K**, select a provider with `j` / `k`, and press **`v`** then **`Enter`** to verify it now (advanced).

### 2. From the TUI Command Line

Type `/` on the Board to open the command prompt. `/provider check <name> [model]` (also `/providers check`) runs the same check on request; it is typed and advanced:

```text
/provider check codex
/harness verify codex
/harness verify claude opus
/harness verify-native agy        # auto: the best model agy offers
/harness verify-native agy fast
/provider status
```

### 3. From the Terminal (CLI)

These diagnostics check CLI availability, versions and required help flags. They do not call a model or record a verified harness profile. For live `MARSHAL_PROBE_OK` verification, choose **Providers** from **Ctrl+K**, then press `v` and `Enter` or `/harness verify`:

```bash
# Check the project and installed provider CLIs
marshal doctor --probe-providers

# Probe an individual provider adapter
marshal adapter probe agy
marshal adapter probe codex
marshal adapter probe claude
marshal adapter probe opencode
```

---

## Model Selection and Configuration

Marshal allows you to configure which models each provider uses:

```text
# Show the current choice, and the models each provider offers with their efforts
/model

# List one provider's models with their efforts
/model list claude

# Set the worker model and its effort together for new tasks
/model codex <model> <effort>

# Select a model for a specific harness
/model select claude opus
/model select codex gpt-6.2-sol
/model select agy best
```

The model and its effort are one choice, made with `/model`. `/models` is an
alias of `/model list`, and `/effort <level>` an alias of
`/model effort <level>`; they stay for older habits. For an effort, `default`
restores the built-in one and `none` leaves it to the provider. `/task-model
<task>`, the model of one task, stays a typed (advanced) command for the cases
that need it. On the Web Board each provider's workers have one row with a
model field and an effort field that are saved together or not at all.

The Marshal chat, however it starts, and the Marshal's own review, planning
and draft turns run the model you selected for the Marshal's provider (Claude
Code `--model`, Codex `-m`). With
no selection the provider's own default applies.

When you switch the Marshal to another provider with **Ctrl+K**, **Change the Marshal**, and later switch back, the
chat resumes that provider's own earlier conversation. A provider that takes
over gets the earlier conversation with your next message: what you and the Marshal
wrote, and one line for each tool. When it is too long, the latest turns go over and
Marshal says how many were left out. Pictures are only mentioned. The chat shows where
the other provider took over and how many turns it was given. It is marked as
information, and the provider is told not to carry anything out from it again.

### OpenCode: choose the model

OpenCode does not report which model it would use, and its terminal interface
takes no `--model` flag. Choose one with `/model select opencode <provider/model>`
(`/opencode models` lists what your OpenCode offers and marks the free ones);
Marshal checks that OpenCode offers it and keeps the choice for the project.
OpenCode sessions opened from the Board run it from their
next start, set through OpenCode's own per-launch configuration (OpenCode 2.x
reads that only on its own server, so these launches add `--standalone`), and the
harness check probes it; workers run the model once it is checked. Without a
choice, `MARSHAL_OPENCODE_MODEL` names the model, then the last checked one,
then OpenCode's own configuration. The task picker shows the OpenCode row's model.

In OpenCode sessions opened from the Board, OpenCode's
own subagents are turned off for that launch (`permission.task` is `deny`
unless your own OpenCode configuration sets it), so a "tasks" order goes
through Marshal's tasks, review and merge instead of OpenCode subagents in
worktrees of their own. A plain OpenCode session opened from the Board is told
that Marshal's functions run in the Marshal chat.

### Antigravity: name a need, not a model

agy is never tied to one model. Give Marshal a selector and it picks the
exact model from what your signed-in agy offers right now (`agy models`), so a
new model is used as soon as your plan has it, with no Marshal update:

| Selector | Picks | Example (Google AI Ultra, 19 November) |
|---|---|---|
| `auto` (or nothing) | the Orchestrator with the strongest planner (a planner model plans, Hydrogen executes), else `best` | `gemini-pro-orchestrator-neon` |
| `best`, `plan` | newest generation, strongest family, high effort | `gemini-4-neon-high` |
| `fast` | newest fast family (Hydrogen, then Flash), high effort | `gemini-4-hydrogen-high` |
| a family word (`neon`, `argon`, `hydrogen`, `flash`, `orchestrator`, …) | that family's newest model | e.g. `gemini-4-argon-high` |
| `<family>-<effort>` (`neon-xhigh`, `argon-low`, …) | that family at that effort | `gemini-4-neon-xhigh` |
| an exact ID | that model, if agy offers it | `claude-opus-5-5-high` |

A family Marshal does not know yet is taken as the newest, so a model that
appears under a new name (Neon arrived as Carbon left) is preferred without a
Marshal update; an Orchestrator's planner is read from its display name.
On a Pro plan `auto` takes the Argon Orchestrator; with only Flash it takes
Flash. Verification probes the exact model the selector resolved to, and the
evidence records that model.

## Provider versions

Marshal does not keep a list of allowed provider versions. A CLI is used at
whatever version is installed once its probe passes: Marshal runs it, checks
its output, and records the result. When a provider updates itself, Marshal
notices the new version and re-runs the probe on its own, before planning, at
dispatch and in the background, instead of asking you to run
`/harness verify` again. Which commands a provider offers (`/agy mcp add`,
`/claude plugin install`, …) is read from that CLI's own `--help`.

---

## Handling Provider Limits and Failover

What happens when a worker's provider or model has no limit left depends on the work mode. In **Auto**, Marshal moves the work to another provider that is turned on and has limit left, and writes one line in Activity for each move, for example `Codex has no limit left: the build of T01 moved to Claude.` In **Manual**, Marshal moves nothing by itself. The step stops, the work done so far is kept, and a card asks you: **Move to** the named provider or model (`y`), **Wait for the reset** at the time shown (`w`), or **Stop** (`x`). Only you can answer it, in the terminal or on the Web Board. The same holds for a review you asked for and for the final check. If you wait, the step starts again by itself shortly after the reset; if the provider named no reset time, start it again when you want.

In the governed edition no task changes provider by itself, in either mode. A limit in the middle of a build stops that task for your decision; in Manual a change to another model of the same provider is asked on the card.

If an AI provider encounters rate limits, billing caps, or network errors during a run:
1. Marshal records the failure reason in `.marshal/state.db`.
2. The affected provider lane is marked as limited.
3. If an alternate verified provider is available, Marshal reassigns pending tasks according to the approved plan.
4. If no eligible provider remains, the run pauses and the Board shows the **paused** card. Open it with **Ctrl+K**, **Decide the waiting card**: `y`, then `Enter` a moment later, moves the tasks to a provider with room or waits for one, `w` and then `Enter` waits for the reset, `d` shows the raw error, and `x` and then `Enter` a moment later stops the run.

### A reviewer or final checker that cannot run

When a reviewer or the final checker cannot run (out of credits, over its limit,
or refused by its CLI), Marshal moves that check to another provider that is
switched on, installed and has room, and records the move in Activity. A
review move never goes back to the task's own worker provider or to one that
already failed this check. In Manual, a limit is asked on the card described above; other causes move the check as described here. If no provider is left, the run pauses and the paused card lists what you can do:

- wait until the provider's limit frees or it is signed in again, then press
  `y` and confirm with `Enter` after a moment, or take the recovery action on the Web Board’s paused card. For work you stopped yourself, choose **Ctrl+K**, then **Continue**, or use the Web Board’s **Continue** button;
- enable an installed provider that is turned off, for example
  `/marshal settings codex-enabled on`, then press `y` and confirm with `Enter` after a moment;
- lower the guarantee for this run only with `/marshal settings cross-review off`
  and approve the change when asked. The task then merges without an
  independent review.

## Antigravity sessions and limits

`marshal agy` and `/agy` open a [conversation of your own](#conversations-of-your-own)
with Antigravity. It does not get Marshal's own tools or briefing.

agy's limits are per model family. A spent family leaves the others available:
hand-in reviews, independent reviews and final checks can use another agy model
group with quota left. When every agy model family is at its limit, nothing
new starts on agy until one resets.

## Provider Limits on the Board

The top row shows what each provider reports, never a guess:

- **Codex** — % left and reset time, marked with the time they were read.
  For each home and window, Marshal combines the session log and cached
  app-server readings. A newer report can update the 5-hour window while
  the weekly figure stays in effect until its own reset. Marshal keeps the
  reported usage for a period still in progress when the app-server gives
  a full window that has yet to start. A reading that is 30 minutes old, or whose
  last refresh failed, is marked stale in the Web header and terminal Readiness. For a home that may be
  refreshed, it asks the local `codex app-server` (`account/rateLimits/read`)
  when you press **Refresh limits**. It also asks automatically for the home
  in use, and for another home whose figures are old when the home in use
  runs low (10% left or less), so it has current figures for an account with
  room. When the home in use has no limit left, the default edition asks you
  whether to switch to that account or wait for the reset. It never switches
  by itself.
  Codex handles the sign-in and the request to its servers. Marshal reads only
  the new lines of the session logs, and skips a log that has not changed.
- **Claude** — % left of the 5-hour and weekly windows and when they reset.
  Marshal reads them from Anthropic's Claude subscription usage service
  periodically and after Claude workers
  finish. The sign-in token comes from `CLAUDE_CODE_OAUTH_TOKEN` when it is set.
  Otherwise, on macOS, Marshal tries the `Claude Code-credentials` Keychain
  entry (with a directory-specific suffix when a credential directory is set)
  and then `.credentials.json`; on Linux it reads `.credentials.json`. The
  credential directory is `~/.claude`, or the one named by
  `CLAUDE_SECURESTORAGE_CONFIG_DIR`, else `CLAUDE_CONFIG_DIR`. If the service
  cannot be reached, the row says why. With an API key, a proxy base URL,
  Bedrock, Vertex or Foundry in use, Claude reports no subscription limits.
  Turn this read off with `/marshal settings read-claude-limits off`.
- **OpenCode** — the Go allowance, from the OpenCode Go usage service, or from
  OpenCode Console's when the credential has a selected workspace.
  Marshal opens the `credential` table of `opencode.db` read-only (the file
  named by `OPENCODE_DB`, otherwise in `$XDG_DATA_HOME/opencode` or
  `~/.local/share/opencode`). When that table is missing it uses the older
  `auth.json` in the same folder. `OPENCODE_AUTH_CONTENT` replaces the file
  lookup, and the keys `OPENCODE_GO_API_KEY`, then `OPENCODE_API_KEY`, are the
  last fallback.
- **agy** — `agy -p /usage` supplies the 5-hour and weekly allowance for
  Gemini and for Claude and GPT. Marshal also displays separate groups such as
  Gemini 4 Argon when agy reports them. Marshal normally waits at least 12 minutes
  between reads of each command, `agy models` and `agy -p /usage`. When an agy
  worker finishes, the next poll can refresh usage once two minutes have
  passed since the last usage read. The model list keeps its 12-minute
  interval. Marshal skips both commands while agy is off for the project
  (`agy-enabled off`) or all groups are spent and awaiting a known reset.
  Terminal Readiness lists each window
  with its reset time. The Web Board header shows the windows together, with
  reset times in the tooltip. A spent group leaves the other groups available.
  When a preferred group is spent, new worker launches, reviews and final
  checks can use a model agy offers in a group with room, such as Claude Opus
  5.5 or Claude Sonnet 5.5. Governed workers still require a verified model, and
  a task-specific worker model choice is binding. When agy cannot report quota,
  Marshal can still show which model families the CLI offers.

### Limits and resets per account

In the terminal Console, press `l` in **KEYS**. On the Web, turn on **More → Advanced** and choose **Limits**. Look for the provider, plan and each reported window. For example, `5h 42% used` means you have used 42% of the five-hour allowance. `Resets 14:05 (in 1h05m)` gives the local time and countdown. The weekly window has its own reset.

**Updated** gives the age of the newest reading. A reading becomes stale after 30 minutes, or when the last refresh failed. A stale reading cannot confirm room to work. When a reset passes, the window says **Reset passed** and Limits says **awaiting new reading**: Marshal needs a fresh report from the provider before it can show the new balance. If several windows are exhausted, the account can come back only after the last of those windows resets. Marshal shows a return time when all those reset times are known.

If Codex reports a positive number of available limit resets in a fresh reading, Limits shows the count. You can use a reset yourself in Codex with `/usage`. Marshal never spends a reset or switches accounts automatically.

- **Runs out first** marks the window that currently limits the model when there are at least two comparable windows. It does not predict when usage will reach the limit.
- With several accounts for one provider, **Resets next** marks the limited account with the earliest known return. The optional **Who resets next** status element can show `room 1/3 ?1 · next Codex 2 1h05m (14:05)`. One of three accounts has room, one has an unknown balance and Codex 2 is due back first. Accounts are identified by a masked address or a number.

### Changing provider homes while Marshal is running

Open the project again with the provider directories you want to use. If
they request a different home from the one the control centre is using,
both Boards show **Restart the control centre for the new provider homes?**
with the current and requested values. This covers `HOME`, `CODEX_HOME`,
`CLAUDE_CONFIG_DIR`, XDG directories and the other provider directory
overrides Marshal passes to panes.

Choose **Restart control centre** to stop the current work and start the
control centre with the requested directories. Only your choice triggers
this restart. Saved account preferences still apply when their launch override
is unset. If the Web Board disconnects, `marshal board` prints a fresh
private link to open in your browser. Choose **Keep current homes** to leave the control centre running
with its current directories. Both Board headers name the homes it keeps
using. Opening the project again with the active homes withdraws any
pending restart choice.

An older control centre may be unable to report its current homes. When
Marshal supervises that centre, the opening terminal warns that the homes
may differ and offers a restart using this launch's homes. If you started
the host separately, keep it running or stop it from its owning terminal
and start it again with the requested homes. Its old values are unavailable.

### Accounts, plans and every Codex home

Each account is named by its label, its plan and its email, half-masked
(`~/.codex-2 · Team · dev…@example.com`). The full email is never shown,
logged or stored, and no token is ever shown. A home whose directory name holds an
email shows it half-masked too (`~/.codex-dev…@example.com`), and a local
part of one character shows none of it (`…@example.com`).

- **Every Codex home.** The home Codex workers use (`CODEX_HOME`, else
  `~/.codex`) is the dispatch account. Every other `~/.codex` or `~/.codex-*`
  directory signed in with ChatGPT gets its own row with its own limits, up to
  16 homes. A home signed in with an API key, signed out or unreadable is not
  listed, unless it is the one workers use. Each account is listed once: a
  home signed in as the same ChatGPT user and workspace as one already listed
  (a copy of `~/.codex`, say) is skipped, so Marshal never refreshes a copied
  sign-in. Homes are found when the Board starts: a home signed in later
  shows after a restart. The home in use is read every 30 seconds and the
  other homes every 12 minutes. Each home's app-server read keeps its own
  5-minute limit; **Refresh limits** asks every home, except an extra home
  whose sign-in names no user, which is read from its session log only.
- **Provider directories at launch.** On Linux and macOS, Marshal passes its
  non-empty `HOME`, `CODEX_HOME`, `CLAUDE_CONFIG_DIR`, XDG and other provider
  directory overrides to the sessions you open and to the Marshal chat. A
  directory variable that is empty or unset in Marshal is not passed on. Workers, reviewers, final
  checkers and provider limit readers omit empty values from their process
  environments. Explicit launch choices, such as a selected Codex account or
  a sandbox home, take precedence. Existing provider sessions keep the
  environment they started with.
- **Before the first read.** Both Board headers show the selected Codex home
  beside the provider. Its limits say they are being checked until the first
  read finishes. The headers also show the homes for other configured
  providers when Marshal can identify them.
- **Account limits.** The Web header, Team page, `l` Providers view and
  Readiness page list every account. The terminal vitals row and Team's
  "Limits readable" describe the dispatch account. To choose the account it
  offers in the switch question, Marshal checks the tightest applicable window
  of each eligible home.
- **Codex plan.** The newest of three local sources: the plan
  `codex app-server` named on the last refresh, the `plan_type` in the newest
  session log, and the `chatgpt_plan_type` in the home's sign-in (dated by its
  last refresh, and only while its subscription is active). The email comes
  from that sign-in, masked as it is read; the access and refresh tokens are
  never read. The limits cache keeps the plan as Codex names it (`team`),
  never an email or a token.
- **Claude plan.** From `.claude.json`'s `oauthAccount`: `planDisplayName`,
  else the organization type (`claude_max` is `Max`), else the rate-limit
  tier. The email is masked as it is read. No name or organization name
  is read, and this plan lookup reads no credential or Keychain entry.
- **agy and OpenCode** report no plan or email locally, so none is shown. agy
  keeps no plan in a file, and its email appears only in internal logs.
  OpenCode keeps its email beside its tokens.
- When no limits collector runs (a one-off read), Codex limits come from the
  default home only, with the plan its session log names.

Choosing a provider that is out of limit in either picker never does nothing
silently: the picker stays open and says which provider cannot be chosen,
why and until when, and its key line no longer offers to keep it.
