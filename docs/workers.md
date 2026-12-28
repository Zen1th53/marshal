# Working with workers

The model you talk with can change your files itself. For larger changes, or several at once, you can hand work to **workers**. Each builds in a separate folder.

Each worker gets:
- Its own Git worktree under `~/.marshal-worktrees`
- Its own Git branch (`marshal/...`) starting from your last commit. Uncommitted changes are left out.

Your branch changes when you accept the result or when a merge you ordered in the conversation succeeds. If you include a merge in the order, Marshal can merge without asking again. The lead model can also edit your working files directly.

![The Tasks page: a worker that builds, and a finished one that waits for your word](img/tasks.png)

## Before the first worker

Workers need a Git repository with at least one commit and a name and email address Git can use. If either setting is missing, Marshal refuses the order immediately, before a start card or worktree appears. One sentence tells you which settings to supply. [Set the missing Git details](troubleshooting.md#git-does-not-know-your-name-or-email-address) and retry without restarting Marshal.

For a new folder, check which files Git will ignore, then prepare it on **Tasks** or under **Actions → Functions**. The button is called **Prepare: make a Git repository and commit everything** or **Prepare: make a first commit of everything**, and it commits every file that Git includes.

If Git does not know your name, you set it on the same card:

- **Web:** click **Set up Git here**, fill in **Your name** and **Your email**, and click **Save here and make the first commit**.
- **Terminal:** click one of the names it offers, or **Set name and email**.

The name counts only for this folder. Whoever sees the commits sees the name and the email address.

## Three places to start

- **Tasks page (Web window):** click **Tasks** in the **M** menu, or **Runs** under the **M** at the left. Describe what should be done, choose the engine, model, effort and **Permissions** mode, then click:
  - **Make a plan** — splits the work into tasks you can review, edit as text, reorder, or build one by one.
  - **Build it now** — sends the task straight to a worker.
  - **Design it first** — writes down a design before turning it into tasks.
  - **Add it as one task** — adds it to the task list without starting a worker yet.
- **Functions menu (terminal window):** open **Actions → Functions** (or click **Functions** on a new conversation) and pick **Plan**, **Build**, **Review**, or **Deliver**.
- **Inside a conversation:** ask the Marshal in plain words to hand a task to a worker.

### Which engine and permission mode a worker uses

- **In a conversation**, Marshal takes the engine, model and effort from the order first, then **Settings → Workers use**, then the conversation. A worker on the same engine inherits the conversation’s permission mode. On another engine it uses that engine’s configured mode.
- If Marshal asks before it starts a worker, the card offers **Start** and **Not now**. It names the engine, model, effort and permission mode, and you can change them there: on the card itself on the Web, under **Engine and permissions** in the terminal. Once work starts, the worker’s own mode determines when it asks.
- **On a form**, check the starting mode set in **Settings → Permissions for new conversations and workers**. On the Web, choose **Permissions** and click **Build it now**. In the terminal’s **Build** form, open **Permissions for this**, choose a mode and click **Give it to a worker**.

## While workers are running

Several workers can run at the same time; extras wait for a free slot. You can adjust concurrency, time limits, and silence warnings under **Settings → Workers**.

While a worker is running you can:
- Watch its steps and answer any permission card it raises (in either window).
- Click **Tell it something** (Web) or **Write to the worker** (terminal) to give it a hint while it works.
- Pause, resume, or **Stop** a worker (or **Stop everything** / **Stop all work**).

Closing Marshal stops running replies and workers. It asks once before, in either window. On restart, look for **Cut off** on **Tasks**. Click **Go on** when offered. **Accept what is there** requires a branch with changes. A reply that was interrupted is offered again in its conversation.

In a project that is [built as a tree](tree.md), one worker works in a branch of the tree at a time; the next one waits and says so.

## Reviewing, testing and accepting

Finished work waits on a card in the Web conversation, with **Accept into \<branch\>**, **Decline** and **Review**. **Open in Tasks** shows the whole task. There you find:

- **Changes** shows the diff file by file.
- **Review:** runs a code review on the worker's branch. Findings appear on the task and on the **Reviews** page.
- **Run the tests:** runs your project's test command (detected automatically, or configured in **Settings → Test command of this project**).
- **Send it back:** tell a new worker what to change; it continues from the files the previous worker produced.
- **Say something to this worker** lets you continue in the worker’s own session when it can be reopened.
- **Decline:** puts the result aside. Your own files stay as they are, and the worker's branch is kept. In a tree, the folder of a branch that was new for this work goes too when nothing else was put into it, and the card says so.
- **Accept into \<branch\>:** merges the worker's branch, with a merge commit, into the branch that was open when the worker started. The button names that branch. The worker's folder is removed; its branch is kept. The conversation that ordered the work gets a line about the merge. When no conversation ordered the work, such as from **Tasks** or **Functions**, both windows show the line; **Activity** lists it always.

If you have uncommitted changes in files that the worker changed too, Marshal says so and merges nothing. You then choose **Commit my changes, then accept**, or **Put my changes aside, then accept**, which moves your changes to a branch of their own.

In a project that is [built as a tree](tree.md#work-in-a-tree), a result that breaks the tree is sent back once to be fixed. If it still breaks a rule, you see where, and choose **Accept**, **Fix again** or **Decline**.

In the terminal the same work is under **Actions → Functions**, with some other names: **Send it back with a word**, **Go on in its own session**, **Let fresh eyes look at it** (the review). **Accept into \<branch\>** and **Decline** are named alike.

There is no Undo button after you accept a merge; use Git if you want to revert a merged commit.

## Commit messages and attribution lines

When workers commit, Marshal keeps lines that name a coding tool out of the commit messages:

- Claude Code is started with attribution disabled for commits and pull requests.
- Before a worker's branch is accepted, Marshal takes such lines out of the worker's commit messages: `Co-Authored-By:` lines of coding tools, `Generated with ...` lines, and links to sessions. Co-authors who are people stay.

*(Note: commits made directly inside a conversation without a worker, or external branches brought in with **Take it in**, are not rewritten.)*

## Auto mode

Marshal’s **Auto** workflow and **Security** section are locked in this version and marked **Soon**. An engine’s [**Auto** permission mode](engines.md#permission-modes) controls what it may do without asking.
