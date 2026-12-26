# The two windows

Marshal gives you two views of the same project at once: a **Web window** in your browser and a **terminal window** in the terminal where you ran `marshal`. Both talk to the same running Marshal.

- Every conversation, streaming reply, waiting question, worker, memory and setting change appears in both windows.
- Answering a permission card, keeping a memory, or accepting a worker in one window settles it in the other right away.
- Everything works by clicking. There are no slash commands to type in either window.

## The Web window

![Marshal Web window in dark theme](img/web-window.png)

Open it by clicking **Open in browser** at the bottom right of the terminal window, or automatically at startup by turning on **Open the Web window when Marshal starts** in **Settings**. Marshal serves the page only on `127.0.0.1` behind a one-use link.

### Moving between pages

Click **M** at the bottom left to open the menu of sections, or switch to the permanent **Icon rail** under **Settings → Navigation in the Web window**.

| Section | What it is for |
|---|---|
| **Conversation** | Talk with Marshal, pick models and permissions, answer cards, and open past conversations. |
| **Tasks** | Plan work, start workers, check what waits for your word, review changes, and accept merges. |
| **Reviews** | Read findings from code reviews and send work back if needed. |
| **Architecture** | Draw and accept the code-based map of your project, check drift, and ask about a specific part. |
| **Memory** | Keep, drop, add, edit, forget, export and import project memories. |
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

![Marshal terminal window with a permission card](img/terminal-window.png)

When you start `marshal` in a terminal, the terminal window opens immediately. It responds to mouse clicks across the whole screen — buttons, cards, lists, and menus — while the message box takes your typed text.

- **Top bar:** click **Actions** to open the full menu, or **Quit** to close Marshal. Whenever something waits out of sight (a question in another conversation, a worker asking for permission, or a finished result), a highlighted button appears beside **Actions** to jump straight to it.
- **Actions menu:** opens **New conversation**, **Conversations**, **Go back to an earlier message**, **Model and effort**, **Permissions**, **Find in this conversation**, **Functions** (Plan, Build, Review, Deliver, tests, branches, leftovers), **Memory**, **Engines and limits**, **Activity**, **Settings**, **Another project**, **Help and updates**, **Open in browser**, and **Quit** (plus the locked **Auto** and **Security** entries). Type plain words while the menu is open to filter it.
- **Buttons under a reply:** click **Copy**, **Details**, **New conversation**, **Conversations**, or **Model and effort** directly without opening **Actions**.
- **Bottom bar:** shows the project folder name, active engine, model, effort, permission mode, status, context/limit info, and **Open in browser**.

## What is only in one window

Almost everything works in both windows, with two main differences:

- **Architecture (the project map)** is in the Web window only.
- **Reviewing your own uncommitted changes** (**Changed outside a task**) is on the **Tasks** page in the Web window.

## Starting again and quitting

Every time you start Marshal, both windows open on a fresh conversation so you can start right away. Click **Go on with: ...** to jump straight back into your latest conversation, or open **Conversations** to pick any earlier one.

Clicking **Quit** (or closing the terminal) ends Marshal and stops any running replies and workers — work does not continue in the background. If a reply or worker is running, Marshal asks before quitting. Anything a worker already wrote stays saved on its branch, and if Marshal stops unexpectedly, the next start names every cut-off reply and worker so you can continue where it left off.
