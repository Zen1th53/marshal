# Troubleshooting

## Node.js is missing or older than 22

Claude Code and Codex need **Node.js 22 or newer with npm** for their ACP adapters. The first screen does not check Node.js. When Marshal first opens Claude Code or Codex, it offers **Get Node.js** if Node.js or npm is missing.

- Check what is on your `PATH` by running `node --version` and `npm --version` in your terminal.
- Install Node.js 22+ from [nodejs.org](https://nodejs.org/en/download), open a new terminal so `PATH` updates, and start `marshal` again.
- Antigravity speaks ACP built in (`agy acp`) and does not need Node.js.

## Git does not know your name or email address

If Git lacks your name or email address, Marshal refuses each worker order at once. One sentence tells you which settings are missing. Once Git has both `user.name` and `user.email`, retry without restarting Marshal.

For an existing repository, you can set them just for this project. Choose **Report a problem → Tell Git your name** on the Web or **Actions → Help and updates → Is everything ready here → Tell Git your name** in the terminal. Click **Look again** if the old warning remains. A folder that is not a repository yet needs no settings: [**Prepare**](workers.md#before-the-first-worker) asks for the name.

## An engine is not installed or not signed in

Marshal looks for `claude`, `codex`, and `agy` on your `PATH`.

- Open **Team** on the Web (or **Actions → Engines and limits** in the terminal) to see how each engine stands.
- If an engine says **Not installed on this computer**, install it first and make sure its command is on `PATH`, then click **Check it again** (in the terminal: **Look at ... now**).
- If an engine says **Installed, but not signed in**, click **Sign in**, **Sign in to ...** or **How to sign in to ...**, whichever is shown, and sign in with your own account. Then click **Check it again** (in the terminal: **Look at ... now**).
- Right after startup, Marshal asks installed engines for their model lists and may wait several seconds before every model appears.

## An engine is silent

The page says how long the engine has not answered and whether it still runs, also when a reply stands still in the middle. Click **Stop and send again** on the Web or in the terminal. The network or the provider can be slow too.

A worker from which nothing comes any more is shown on **Tasks** as standing still, with the same button. It gives the worker its work once more.

## An engine does not know what I kept

After **Forget it**, engines are told nothing that was said before, and a kept memory that says only what you forgot is held back too. Click **Tell engines again** beside it on **Memory**. See [What forgetting does](memory.md#what-forgetting-does). What an engine has to know now, tell it in your message.

## A usage limit is reached

- **In a conversation** you can **Try again now** or **Stop**. **Go on with** appears for available alternatives, such as another engine or account. If Marshal knows a future reset time, **Wait until** retries your message then.
- **In a worker:** the worker pauses as **Met a limit** and waits on **Tasks** (or under **Functions** in the terminal) for you to choose how it continues.
- **With Antigravity:** when a model group hits its limit, Marshal tells you which group is limited and when it resets; models in other groups stay usable. Before that Marshal can show what is left only from a saved reading of the last 30 minutes, because Antigravity does not tell it.
- Open **Limits** (Web) or **Actions → Engines and limits** (terminal) to check remaining windows and reset times.

## The chosen account is not on this computer any more

If you chose an account under **Settings → Account of an engine** and it is gone, Marshal does not switch by itself.

- **In a conversation** it asks before anything is sent. Click **Go on with ...** for another account or engine.
- **A worker** waits. On the Web, open it on **Tasks** and click the account to go on with. In the terminal, open **Actions → Functions → All workers**, click the worker, then **Go on with ...**.

## “This place changed. Choose it again.”

In a project that is [built as a tree](tree.md), the files that you chose for a worker changed after you chose them. Open **Architecture** on the Web, click the part again and then **Ask the Marshal about this**. In the terminal click **Open the map** and then the part. Then accept the work.

## The result of a worker breaks the tree

Marshal has sent it back once, and it still breaks a rule. The card names each file and line that reaches into another branch, and each file outside the worker's own branch. **Accept** takes the work as it is, **Fix again** sends it back once more, and **Decline** puts it aside. If you studied this project and do not want it held to a tree any more, choose **Leave it as it is** on **Architecture**.

## “Marshal could not find a new call or registration”

An engine was to connect a branch, but Marshal found nothing that uses the new code. The reason stays on the card. Click **Connect the branch** again. If the call is there and Marshal does not recognise it, which can happen outside Go, click **Keep separate**, accept the work, and order the call as work of its own.

## Another Marshal or an older 1.0.8 Marshal is still open

- **Another Marshal in the same folder:** the second one does not start. It says **Marshal is already open in this folder, in another window or terminal.** and prints a link to the page of the first one. Go on there, or close the first one and start again.
- **A 1.0.8 Marshal still open in the same folder:** Marshal shows **An older Marshal has this folder open too.** and holds back taking in 1.0.8's branches until you close 1.0.8. Close 1.0.8 completely before switching.

## Where Marshal keeps its state

Marshal keeps its state outside your project folder:

| Platform | State folder |
|---|---|
| Linux | `~/.local/state/marshal/tree` (or `$XDG_STATE_HOME/marshal/tree`) |
| macOS | `~/Library/Application Support/Marshal/tree` |

Worker Git worktrees live in `~/.marshal-worktrees`. To use a separate state folder for one start, run `MARSHAL_STATE_DIR=/path/to/folder marshal`. The worktrees are then in `worktrees` inside it.

Workers add branches and worktrees to your repository. Your branch changes when you accept work or when a merge ordered in the conversation succeeds. The lead can edit your files directly. Before clicking [**Prepare**](workers.md#before-the-first-worker), check which files Git ignores. Marshal creates a repository if needed and makes the first commit with all files Git includes.

*(Note for macOS: on the default case-insensitive macOS disk, `~/Library/Application Support/Marshal` is the same parent folder as 1.0.8's `~/Library/Application Support/marshal`. If you ever delete the new Marshal's data, delete only the `tree` subfolder so you do not delete 1.0.8's data.)*

To back up or restore Marshal’s project data, see [Saved copies](settings.md#saved-copies).

## Sending a problem report or crash report

A build that you made yourself has no address for reports and does not update itself.

On the Web, open **Report a problem**.

1. Check your version and click **Look for a newer version** if you want to check for updates.
2. Click **Show the programs and versions** to see the system and engine versions Marshal detected.
3. Describe what happened and click **Show the report**. If you want an answer, fill in **How to reach you**. It is optional, and what you write there is in the report that you see before it is sent.

Marshal replaces your home folder path with `~` and removes secrets it recognises, names and passwords in `curl` commands, and keys in Web window links. Check the preview before sharing. If a report cannot be delivered, Marshal writes it to a file and says where. You can choose **Keep it on this computer** or **Save it as a file**. Where offered, you can send the report or open a public issue with **Tell it in public**.

In the terminal, open **Actions → Help and updates**. Choose **Look for a newer Marshal** for updates or **What Marshal uses here** for versions. Use **Report a problem → Next** to preview the report. You can choose **Keep it in a file and send nothing**.

For crash reports Marshal asks each time by default. Change this in **Settings → Send crash reports** or disable sending for one start with `MARSHAL_CLOUD_ENDPOINT=off`.
