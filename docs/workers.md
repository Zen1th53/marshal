# Working with workers

For larger changes, Marshal hands work to **workers** that run beside you instead of editing your working folder directly.

Each worker gets:
- Its own Git worktree under `~/.marshal-worktrees`
- Its own Git branch (`marshal/...`), cut from your current `HEAD`

Your own folder and branch stay untouched until you review the result and click **Accept**.

![Tasks page showing the build form and a finished worker ready to accept](img/tasks.png)

## Before the first worker

Workers need a Git repository with at least one commit. If your folder is not a Git repository yet (or has no first commit), Marshal says so on **Tasks** and under **Functions**, and offers a one-click button to prepare it.

## Planning and starting work

You can start work in three ways:

- **Tasks page (Web window):** click **Tasks** in the menu (or **Runs** in the bottom right, or **Functions** beside the message box). Describe what should be done, choose the engine, model, effort and **Permissions** mode, then click:
  - **Make a plan** — splits the work into tasks you can review, edit as text, reorder, or build one by one.
  - **Build it now** — sends the task straight to a worker.
  - **Design it first** — writes down a design before turning it into tasks.
  - **Add it as one task** — adds it to the task list without starting a worker yet.
- **Functions menu (terminal window):** open **Actions → Functions** (or click **Functions** on a new conversation) and pick **Plan**, **Build**, **Review**, or **Deliver**.
- **Inside a conversation:** ask the Marshal in plain words to hand a task to a worker.

### Which engine and permission mode a worker uses

- Work ordered **inside a conversation** takes that conversation's engine, model, effort, and permission mode (when it uses the same engine). In a mode that asks (such as Claude Code's **Manual**), Marshal shows a start card (**Yes, start it / No**) before launching the worker, and the worker asks before changing files or running commands.
- Work ordered from the **Tasks** or **Build** form starts with the permission mode set in **Settings → Permissions for new conversations and workers**. The active mode is shown in the form so you can change it with one click before pressing **Build it now**.
- You can set a separate default engine/model for workers under **Settings → Workers use**.

## While workers are running

Several workers can run at the same time; extras wait for a free slot. You can adjust concurrency, time limits, and silence warnings under **Settings → Workers**.

While a worker is running you can:
- Watch its steps and answer any permission card it raises (in either window).
- Click **Say something to this worker** (Web) or **Write to the worker** (terminal) to give guidance mid-run.
- Pause, resume, or **Stop** a worker (or **Stop everything** / **Stop all work**).

Closing Marshal stops all running workers. Anything a worker already wrote is committed onto its branch so you do not lose it; on the next start, Marshal lists it as **Cut off** with **Go on**, **Accept what is there**, **Build it anew**, **Review**, or **Decline**.

## Reviewing, testing and accepting

When a worker finishes, it appears under **Waits for you** (**Ready for you**):

- **Look at the changes:** open the task to read the diff file by file.
- **Review:** runs a code review on the worker's branch. Findings appear on the task and on the **Reviews** page.
- **Run the tests:** runs your project's test command (detected automatically, or configured in **Settings → Test command of this project**).
- **Send it back:** tell a new worker what to change; it continues from the files the previous worker produced.
- **Decline:** discard the result without touching your branch.
- **Accept into \<branch\>:** merges the worker's branch into your current branch and removes its temporary worktree folder.

If you have uncommitted changes in your own working folder that would conflict with the merge, Marshal tells you before accepting and offers **Put my changes aside, then accept** (which saves your uncommitted edits on a separate branch first).

There is no Undo button after you accept a merge; use Git if you want to revert a merged commit.

## Commit messages and attribution lines

Marshal keeps your Git history clean when workers commit:

- Claude Code is started with attribution disabled for commits and pull requests.
- Before a worker's branch is accepted, Marshal strips tool attribution lines from the worker's commit messages — including `Co-Authored-By:` lines for coding agents/AI tools, `Generated with ...` footers, and session links — while keeping human co-authors intact.

*(Note: commits made directly inside a conversation without a worker, or external branches brought in with **Take it in**, are not rewritten.)*

## Auto mode

**Auto** (where Marshal plans, builds, reviews and delivers by itself) is locked in 1.1.0 and shown as **Soon**. You order each step — plan, build, review, accept — yourself.
