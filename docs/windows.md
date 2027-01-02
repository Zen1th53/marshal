# The window

Marshal is one window. Everything in it works by clicking. There are no commands to type.

![The window: Claude Code asks before it changes a file](img/permission-card.png)

Click **+** at the message box for more. It holds **Attach a file** and **Name a file**, which puts the name of a project file into your message; an **@** at the start of a word opens the same list. The functions of your engine have a button of their own beside the model; with two models they are under **+**.

## Moving between pages

The icon rail at the left moves between the sections. Under **Settings → Navigation in the Web window** you can switch to a menu behind the **M** at the top left.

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

<img src="img/phone.png" alt="The page at phone width with the same question of Claude Code" width="320">

## The line under the message box, Runs and the theme

One quiet line under the message box shows your project folder, its branch, how much of the context is used and, on the right, what is left of the limits of the model you talk with.

**Runs** (how much work runs; it opens **Tasks**) and the theme (dark or light) are buttons at the left under the **M**. In a narrow window they are inside the **M** menu.

## Waiting messages

A message that you send while a reply streams waits for its end. Messages go out in order.

- **Send now** adds a waiting message to the reply that runs, if the engine can take it there; otherwise it becomes the first in the queue. **Move up**, **Move down**, **Edit** and **Remove** change the queue, and **Pull back** returns the text to the message box.
- When an engine is silent for a while, the page says for how long and whether the engine still runs, and offers **Stop and send again**.

## Starting again and quitting

Every time you start Marshal, it opens on a fresh conversation so you can start right away. Click **Go on with: ...** to jump straight back into your latest conversation, or open **Conversations** to pick any earlier one.

**Closing Marshal stops the work that runs.** Replies and workers do not go on in the background.

- Close the window. Marshal ends cleanly with the work saved.
- If a worker’s result is just being merged into your branch, Marshal finishes the merge before it ends.
- One project is open in one Marshal at a time.

On restart, look on **Tasks** for workers marked **Cut off**. Click **Go on** if offered. **Accept what is there** requires a branch with changes. A reply that was interrupted is offered again in its conversation.
