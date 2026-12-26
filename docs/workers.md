# Working with workers

For larger changes you can hand work to **workers**. They run beside you and do not touch your working folder.

Each worker gets:
- Its own Git worktree under `~/.marshal-worktrees`
- Its own Git branch (`marshal/...`), cut from your current `HEAD`

Your own folder and branch stay untouched until you review the result and click **Accept**.

![The Tasks page: the form for new work, and a finished worker that waits for your word](img/tasks.png)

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
- Click **Tell it something** (Web) or **Write to the worker** (terminal) to give it a hint while it works.
- Pause, resume, or **Stop** a worker (or **Stop everything** / **Stop all work**).

Closing Marshal stops all running workers. **Quit** in the terminal window asks once before that. What a worker already wrote is kept on its branch; on the next start, Marshal lists it as **Cut off** with **Go on**, **Accept what is there**, **Build it anew**, **Review**, or **Decline**.

## Reviewing, testing and accepting

When a worker finishes, it appears under **Waits for you** (**Ready for you**):

- **Look at the changes:** open the task to read the diff file by file.
- **Review:** runs a code review on the worker's branch. Findings appear on the task and on the **Reviews** page.
- **Run the tests:** runs your project's test command (detected automatically, or configured in **Settings → Test command of this project**).
- **Send it back:** tell a new worker what to change; it continues from the files the previous worker produced.
- **Say something to this worker** (Web): goes on in the worker's own session after it has ended.
- **Decline:** puts the result aside. Your branch is not touched, and the worker's branch is kept.
- **Accept into \<branch\>:** merges the worker's branch, with a merge commit, into the branch that was open when the worker started. The button names that branch. The worker's folder is removed; its branch is kept.

If you have uncommitted changes in files that the worker changed too, Marshal says so and merges nothing. You then choose **Commit my changes, then accept**, or **Put my changes aside, then accept**, which moves your changes to a branch of their own.

There is no Undo button after you accept a merge; use Git if you want to revert a merged commit.

## Commit messages and attribution lines

When workers commit, Marshal keeps lines that name a coding tool out of the commit messages:

- Claude Code is started with attribution disabled for commits and pull requests.
- Before a worker's branch is accepted, Marshal takes such lines out of the worker's commit messages: `Co-Authored-By:` lines of coding tools, `Generated with ...` lines, and links to sessions. Co-authors who are people stay.

*(Note: commits made directly inside a conversation without a worker, or external branches brought in with **Take it in**, are not rewritten.)*

## Auto mode

**Auto** (where Marshal plans, builds, reviews and delivers by itself) is locked in 1.1.0 and shown as **Soon**. You order each step — plan, build, review, accept — yourself.
