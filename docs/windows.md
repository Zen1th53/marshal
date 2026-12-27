# The two windows

Marshal gives you two views of the same project at once: a **Web window** in your browser and a **terminal window** in the terminal where you ran `marshal`. Both talk to the same running Marshal.

- Conversations, replies, waiting questions, workers, memories and settings appear in both windows.
- Answering a permission card, keeping a memory, or accepting a worker in one window settles it in the other right away.
- Everything works by clicking. There are no commands to type in either window.

## The Web window

![The Web window: Claude Code asks before it changes a file](img/permission-card.png)

Click **+** at the message box in either window for more. On the Web it holds **Attach a file** and **Name a file**, which puts the name of a project file into your message; an **@** at the start of a word opens the same list. The functions of your engine have a button of their own beside the model; with two models they are under **+**.

Open the Web window by clicking **Open in browser** at the bottom right of the terminal window, or automatically at startup by turning on **Open the Web window when Marshal starts** in **Settings**. Marshal serves the page only on `127.0.0.1` behind a one-use link.

### Moving between pages

Click **M** at the top left to open the menu of sections, or switch to the permanent **Icon rail** under **Settings → Navigation in the Web window**.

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
| **Settings** | Defaults for conversations and workers, appearance, and saved copies. |
| **Report a problem** | Check Marshal's version and tools, switch project folder, and inspect or send a problem report. |

Inside the **M** menu you also find **Conversations**, **Find**, **Documentation** (a built-in summary of every section), **Theme options**, **Dots on the empty page**, **Link for another browser** (a link for a browser on this computer) and **Close Marshal**.

The page also fits a narrow window, down to the width of a phone:

<img src="img/phone.png" alt="The Web window at phone width with the same question of Claude Code" width="320">

### The line under the message box, Runs and the theme

One quiet line under the message box shows your project folder, its branch, how much of the context is used and, on the right, what is left of the limits of the model you talk with.

**Runs** (how much work runs; it opens **Tasks**) and the theme (dark or light) are buttons at the left under the **M**. In a narrow window they are inside the **M** menu.

## The terminal window

![The terminal window: the finished work of a Codex worker and what you can do with it](img/terminal-window.png)

When you start `marshal` in a terminal, the terminal window opens immediately. It responds to mouse clicks across the whole screen — buttons, cards, lists, and menus — while the message box takes your typed text.

- **Top bar:** click **Actions** to open the full menu, or **Quit** to close Marshal. Whenever something waits out of sight (a question in another conversation, a worker asking for permission, or a finished result), a highlighted button appears beside **Actions** to jump straight to it.
- **Actions menu:** opens **New conversation**, **Conversations**, **Go back to an earlier message**, **Model and effort**, **Permissions**, **Find in this conversation**, **Functions** (Plan, Build, Review, Deliver, tests, branches, leftovers), **Memory**, **Architecture** (the study of the project, your choice and the parts as a list), **Engines and limits**, **Activity**, **Settings**, **Another project**, **Help and updates**, **Open in browser**, and **Quit** (plus the locked **Auto** and **Security** entries). If you type a word while the menu is open, the list gets shorter; you still choose by a click.
- **Buttons under a reply:** click **Copy**, **Details**, **New conversation**, **Conversations**, or **Model and effort** directly without opening **Actions**.
- **Bottom bar:** shows the project folder, the engine with its model and effort, the permission mode, how full the context is, the status, and **Open in browser**. Under **Settings → Status line** you add others, such as what is left of the limits, and change the order. The Web window has no such bar; there this setting is marked **Terminal only**.

## Waiting messages

A message that you send while a reply streams waits for its end. Messages go out in order.

- On the Web, **Send now** adds a waiting message to the reply that runs, if the engine can take it there; otherwise it becomes the first in the queue. **Move up**, **Move down**, **Edit** and **Remove** change the queue, and **Pull back** returns the text to the message box.
- In the terminal the buttons are **Send now**, **Change**, **Earlier** and **Take it out**. **Send now, end this reply** stops the reply first.
- When an engine is silent for a while, the page says for how long and whether the engine still runs, and offers **Stop and send again**.

## What is only in one window

Almost everything works in both windows. The main difference is **Architecture**, the drawn map of the project: it is in the Web window only. The terminal lists its parts and links under **Actions → Architecture → Open the map**. The cards of a project that is [built as a tree](tree.md) are in both windows; a choice made in one is shown in the other at once. That holds for the plan of a first tree, for the line **Sent back to be fixed**, and for **Accept**, **Fix again** and **Decline** on work that breaks the tree.

Whether a project was moved from another folder is asked with buttons only in the Web window. The terminal names it in a line.

Some things have another name in the terminal. To look at your own changes and have them reviewed, use **Changed outside a task** on the **Tasks** page of the Web window, or **Actions → Functions → What has changed** in the terminal.

## Starting again and quitting

Every time you start Marshal, both windows open on a fresh conversation so you can start right away. Click **Go on with: ...** to jump straight back into your latest conversation, or open **Conversations** to pick any earlier one.

**Closing Marshal stops the work that runs.** Replies and workers do not go on in the background.

- In the terminal, click **Quit**. If a worker or reply is running, in either window, or a message is waiting, it asks once: **Stay** or **Stop everything and quit**. Unsent messages can be lost.
- On the Web, click **M → Close Marshal**. If work is running it asks once: **Stay** or **Stop the work and close**. The terminal window ends too.
- If a worker’s result is just being merged into your branch, Marshal finishes the merge before it ends.
- When you close the terminal itself, Marshal ends without asking.
- Closing only the Web page leaves Marshal running.
- A page that is still open after the end says **Marshal is closed. Start it again in this folder to go on.**
- One project is open in one Marshal at a time. A second start in the same folder says **Marshal is already open in this folder, in another window or terminal.**, prints a link to the page of the first one and ends.

On restart, look on **Tasks** for workers marked **Cut off**. Click **Go on** if offered. **Accept what is there** requires a branch with changes. A reply that was interrupted is offered again in its conversation.
