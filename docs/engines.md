# Engines, models, effort and permission modes

Marshal talks to coding agents only over **ACP** (the Agent Client Protocol). It does not use tmux, and it does not read an engine's terminal screen.

## Supported engines

| Engine | CLI program | How Marshal connects | Needs Node.js 22+ with npm? |
|---|---|---|---|
| **Claude Code** | `claude` | `@agentclientprotocol/claude-agent-acp` (installed by Marshal) | Yes |
| **Codex** | `codex` | `@agentclientprotocol/codex-acp` (installed by Marshal) | Yes |
| **Antigravity** | `agy` | Built-in `agy acp` | No |

Marshal downloads and upgrades the ACP adapters for Claude Code and Codex into its own state folder automatically the first time you use each engine. You install and sign in to the engine's own program with your own account.

To hide an engine you do not use, turn it off in **Settings → Engines Marshal may use**.

## Choosing engine, model and effort

![The model window: engines at the top, the models of Claude Code, how hard it thinks, and the button for a second model](img/models.png)

- **Web window:** click the model name in the bottom row of the message box. Choose an engine at the top and then a model. **+ Add a model that advises** opens the choices for a [second model](two-models.md). Use **Search models…** and the **Thinking** slider when they appear.
- **Terminal window:** click **Model and effort** under a reply or inside **Actions**.

Your choice applies to the current conversation, and the next new conversation in this project starts with the same model, in both windows and after a restart. Workers, plans and the map do not follow it. A change in Settings takes its place. To set what every new conversation starts with (globally or only in one project), change **Settings → A new conversation starts with**.

Right after startup, Marshal asks the installed engines for their current model lists; this can take some seconds, a little longer in the terminal window. You can still type and send right away using the default.

## Permission modes

Each engine names its own permission modes. An engine’s **Auto** mode controls what it can do without asking. Marshal’s **Auto** workflow and **Security** section are separate and both are locked (**Soon**).

![The permission modes of Claude Code](img/permission-modes.png)

- **Web window:** click the permission mode beside the model name in the message box.
- **Terminal window:** open **Actions → Permissions**.
- If an engine does not take the mode you chose, Marshal says in which mode it is and does not send your message. Choose a mode and send it again.
- **Defaults:** set the starting mode per engine in **Settings → Permissions for new conversations and workers**.

### Claude Code

| Mode | What it does |
|---|---|
| **Manual** | Always ask before making changes. |
| **Accept edits** | Automatically accept all file edits. |
| **Plan** | Create a plan before making changes. |
| **Auto** *(default)* | Claude handles permission decisions. |
| **Bypass permissions** | Accepts all permissions. |

In **Plan** mode, Claude Code may answer with Sonnet even when Haiku is selected; Marshal tells you when that happens. Your own Claude Code settings can also restrict which of the last two modes are offered.

By default, Marshal starts Claude Code without your claude.ai account services (mail, drive, and similar connectors) because their tool definitions consume tokens on every turn. To enable them for conversations, turn on **Settings → Services of your Claude account** (it takes effect from the next conversation on; workers never load them).

### Codex

| Mode | What it does |
|---|---|
| **Read-only** | Requires approval to edit files and access the internet. |
| **Workspace access** | Edit workspace files; ask before writing outside the workspace or accessing the network. |
| **Auto review** *(default)* | Only ask for actions detected as potentially unsafe. |
| **Full access** | Unrestricted access to the internet and any file on your computer. |

If your Codex configuration defines custom permission profiles, the live session can list those as well.

### Antigravity

| Mode | What it does |
|---|---|
| **Default** *(default)* | Ask before edits and commands, per your permission settings. |
| **Accept edits** | Approve file edits in the workspace without asking. |
| **Auto** | Approve edits and safe commands; ask before irreversible actions. |
| **Plan** | Plan carefully before executing a task. |

These descriptions are Antigravity's own. Marshal shows them once a session is open; before that it shows only the names.

## Safety

Engines and workers run as your own user account. What an engine can do without asking is decided by its permission mode and its own settings. Marshal adds no OS sandbox of its own, and a repository can contain project-level engine settings, hooks, or MCP configurations that an engine reads. **Do not open a project that you do not trust.**

## Accounts and limits

- Open **Team** on the Web (or **Actions → Engines and limits** in the terminal) to check whether each engine is ready, signed in, or busy.
- Open **Limits** on the Web (or **Actions → Engines and limits** in the terminal) to see remaining usage windows and reset times. Antigravity counts its limits for groups of models and does not tell Marshal what is left in them. If a reading from the last 30 minutes is saved on this computer, Marshal shows it and says that it is a saved one. Otherwise you see a limit only once it is used up: which group it is and, if Antigravity tells it, when it resets. Models of other groups stay usable. At the message box you see only the group of the model you talk with.
- If you have more than one account set up for an engine on your computer, **Settings → Account of an engine** appears so you can choose which account new conversations and workers use. If the chosen account is not on this computer any more, Marshal sends nothing with another one by itself: a conversation asks which account or engine should answer, and a worker waits until you give it another account.
