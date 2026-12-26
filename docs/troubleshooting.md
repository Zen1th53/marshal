# Troubleshooting

## Node.js is missing or older than 22

Claude Code and Codex run over ACP adapters that Marshal installs using `npm`. Both require **Node.js 22 or newer with npm**.

- Check what is on your `PATH` by running `node --version` and `npm --version` in your terminal.
- Install Node.js 22+ from [nodejs.org](https://nodejs.org/en/download), open a new terminal so `PATH` updates, and start `marshal` again.
- Antigravity speaks ACP built in (`agy acp`) and does not need Node.js.

## An engine is not installed or not signed in

Marshal looks for `claude`, `codex`, and `agy` on your `PATH`.

- Open **Team** on the Web (or **Actions → Engines and limits** in the terminal) to see how each engine stands.
- If an engine says **Not installed on this computer**, install it first and make sure its command is on `PATH`, then click **Check it again**.
- If an engine says **Installed, but not signed in**, click **How to sign in to ...** to follow its sign-in guide, sign in with your own account, and then click **Check it again**.
- Right after startup, Marshal asks installed engines for their model lists and may wait several seconds before every model appears.

## A usage limit is reached

- **In a conversation:** Marshal asks what to do with your message — **Go on with \<another engine or account\>**, **Wait until \<reset time\>** (sends automatically when the limit resets), **Try again now**, or **Stop**.
- **In a worker:** the worker pauses as **Met a limit** and waits on **Tasks** (or under **Functions** in the terminal) for you to choose how it continues.
- **With Antigravity:** when a model group hits its limit, Marshal tells you which group is limited and when it resets; models in other groups stay usable.
- Open **Limits** (Web) or **Actions → Engines and limits** (terminal) to check remaining windows and reset times.

## Another Marshal or an older 1.0.8 Marshal is still open

- **Another 1.1.0 Marshal in the same folder:** starting `marshal` a second time in the same project does not start a duplicate; it prints a fresh one-use link to the Web window of the Marshal already running there.
- **A 1.0.8 Marshal still open in the same folder:** 1.1.0 shows **An older Marshal has this folder open too.** and holds back taking in 1.0.8's branches until you close 1.0.8. Close 1.0.8 completely before switching.

## Where Marshal keeps its state

Marshal writes nothing into your project folder. Its state lives in:

| Platform | State folder |
|---|---|
| Linux | `~/.local/state/marshal/tree` (or `$XDG_STATE_HOME/marshal/tree`) |
| macOS | `~/Library/Application Support/Marshal/tree` |

Worker Git worktrees live in `~/.marshal-worktrees`. To use a separate state folder for one start, run `MARSHAL_STATE_DIR=/path/to/folder marshal`.

*(Note for macOS: on the default case-insensitive macOS disk, `~/Library/Application Support/Marshal` is the same parent folder as 1.0.8's `~/Library/Application Support/marshal`. If you ever delete 1.1.0's data, delete only the `tree` subfolder so you do not delete 1.0.8's data.)*

To back up or restore a project's Marshal data (conversations, memory, and map — not your repository files), use **Settings → Saved copies** on the Web or **Actions → Help and updates** in the terminal.

## Sending a problem report or crash report

![Report a problem page in dark theme](img/report.png)

Open **Report a problem** in the Web window (or **Actions → Help and updates** in the terminal):

1. Check your version and click **Look for a newer version** if you want to check for updates.
2. Click **Show the programs and versions** to see the system and engine versions Marshal detected.
3. Describe what you did and what happened instead, optionally add how to reach you, and click **Show the report**.

Before showing the report, Marshal replaces your home folder path with `~` and strips detected secrets, curl credentials, and local Web links. Nothing is sent until you read the whole report and click to send it, save it to disk (**Keep it on this computer** / **Save it as a file**), or open a prefilled public issue (**Tell it in public**).

Crash reports default to **Ask each time** (change this in **Settings → Send crash reports**, or disable report sending for a single start with `MARSHAL_CLOUD_ENDPOINT=off`). Trial builds whose version contains a dash (such as `1.1.0-tree`) never send reports and do not check for updates automatically.
