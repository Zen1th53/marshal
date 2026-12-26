# The two windows

> This page covers [unreleased 1.1.0 on `main`](README.md). The installer gives you 1.0.8.

Marshal gives you two views of the same project at once: a **Web window** in your browser and a **terminal window** in the terminal where you ran `marshal`. Both talk to the same running Marshal.

- Conversations, replies, waiting questions, workers, memories and settings appear in both windows.
- Answering a permission card, keeping a memory, or accepting a worker in one window settles it in the other right away.
- Everything works by clicking. There are no commands to type in either window.

## The Web window

![The Web window in an earlier build, showing a conversation with Codex](img/web-window.png)

Click **Attach a file** on the Web or **+** in the terminal. On the Web, **Name a file** inserts a project file’s name into your message.

Open the Web window by clicking **Open in browser** at the bottom right of the terminal window, or automatically at startup by turning on **Open the Web window when Marshal starts** in **Settings**. Marshal serves the page only on `127.0.0.1` behind a one-use link.

### Moving between pages

Click **M** at the bottom left to open the menu of sections, or switch to the permanent **Icon rail** under **Settings → Navigation in the Web window**.

| Section | What it is for |
|---|---|
| **Conversation** | Talk with Marshal, pick models and permissions, answer cards, and open past conversations. |
| **Tasks** | Plan work, start workers, check what waits for your word, review changes, and accept merges. |
| **Reviews** | Read findings from code reviews and send work back if needed. |
| **Architecture** | Draw and accept the code-based map of your project, compare it with the code, and ask about a part. |
| **Memory** | Keep or drop what an engine proposes; add, edit and forget memories; save them to a file and take them from one. |
| **Security** | Locked (**Soon**). |
| **Team** | See which engines are installed, signed in, and working right now. |
| **Limits** | See how much of each account's usage window is left and when it resets. |
| **Activity** | Plain-language log of what happened in this project. |
| **Logs** | Detailed event lines when you need to trace a failure. |
| **This computer** | Processor, memory, disk and temperature readings, plus your Marshal version. |
| **Settings** | Defaults for conversations and workers, appearance, status line items, and saved copies. |
| **Report a problem** | Check Marshal's version and tools, switch project folder, and inspect or send a problem report. |

Inside the **M** menu you also find **Conversations**, **Find**, and **Documentation** (a built-in summary of every section).

### Status line and theme

The bar at the bottom shows your project folder, current engine and model, context usage, account limits left, a **Theme** button (dark/light), and **Runs** (a shortcut to **Tasks**). You can pick which items appear and in what order under **Settings → Status line**.

## The terminal window

![The terminal window: Claude Code asks before it changes a file](img/terminal-window.png)

When you start `marshal` in a terminal, the terminal window opens immediately. It responds to mouse clicks across the whole screen — buttons, cards, lists, and menus — while the message box takes your typed text.

- **Top bar:** click **Actions** to open the full menu, or **Quit** to close Marshal. Whenever something waits out of sight (a question in another conversation, a worker asking for permission, or a finished result), a highlighted button appears beside **Actions** to jump straight to it.
- **Actions menu:** opens **New conversation**, **Conversations**, **Go back to an earlier message**, **Model and effort**, **Permissions**, **Find in this conversation**, **Functions** (Plan, Build, Review, Deliver, tests, branches, leftovers), **Memory**, **Engines and limits**, **Activity**, **Settings**, **Another project**, **Help and updates**, **Open in browser**, and **Quit** (plus the locked **Auto** and **Security** entries). If you type a word while the menu is open, the list gets shorter; you still choose by a click.
- **Buttons under a reply:** click **Copy**, **Details**, **New conversation**, **Conversations**, or **Model and effort** directly without opening **Actions**.
- **Bottom bar:** shows the project folder name, active engine, model, effort, permission mode, status, context/limit info, and **Open in browser**.

## What is only in one window

Almost everything works in both windows. The main difference is **Architecture**, the map of the project: it is in the Web window only.

Some things have another name in the terminal. To look at your own changes and have them reviewed, use **Changed outside a task** on the **Tasks** page of the Web window, or **Actions → Functions → What has changed** in the terminal.

## Starting again and quitting

Every time you start Marshal, both windows open on a fresh conversation so you can start right away. Click **Go on with: ...** to jump straight back into your latest conversation, or open **Conversations** to pick any earlier one.

**Closing Marshal stops the work that runs.** Replies and workers do not go on in the background.

- If a worker or reply is running or a message is waiting, **Quit** in the terminal asks once. Choose **Stay** or **Stop everything and quit**. A very small terminal can skip the question. Unsent messages can be lost.
- When you close the terminal itself, Marshal ends without asking.
- The Web page has no **Quit** button. Closing the page leaves Marshal running.

On restart, look on **Tasks** for workers marked **Cut off**. Click **Go on** if offered. **Accept what is there** requires a branch with changes. For an interrupted reply, reopen the conversation yourself.
