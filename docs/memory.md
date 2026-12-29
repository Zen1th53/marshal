# Memory

Conversations and workers can draw on the same project memory across engines. For example, a decision kept while talking with Claude Code can help Codex on a later task.

Memories are stored in Marshal's own state folder outside your project files.

![The Memory page: one memory waits for Keep or Drop, two decisions are kept](img/memory.png)

## What happens to a proposal

When an engine proposes a memory, Marshal immediately saves its title and text as a pending proposal. Both windows show a card with two choices.

- Click **Keep** to add it to shared project memory. With recall on, new conversations receive a limited selection and workers receive memories relevant to their task.
- Click **Drop** to discard the proposal. It is only not kept: the conversation in which it was said is passed on as before.

## Managing memories on the Web

Open **Memory** in the Web window.

- **Add a memory:** write a memory yourself at any time.
- **Search and filter:** search by text or filter by kind (such as **Decision**).
- Click a kept memory to **Edit** it. **Open the conversation** appears only if the memory links to one. To take it out of the memory for good, click **Forget it** and then **Yes, forget it**.
- **See what was forgotten:** **What was forgotten** lists when something was forgotten, of which kind it was, and the reason that you wrote. Its title and its words are gone. What was only dropped keeps its name there.
- **Bring back an earlier wording:** open a kept memory that was changed. Under **Where it comes from**, open **What it said until then** and click **Bring this back**.
- **Choose what engines tell each other:** a new conversation starts with a few lines about what was done in the last ones. Under **What engines tell each other** you choose, for each engine, which engines are told what it did.

## What forgetting does

The same thing can have been said in other words, in another language or by the engine itself, and Marshal cannot recognise all of that. So from the click on **Yes, forget it** Marshal tells no engine what was said in this project before: not in a new conversation, not in one that you go on with, not in a copy, by no second model and not after a restart.

- You still see all your conversations. An engine that you go on with starts anew and knows only what you write from then on.
- A worker that was open gets nothing more; click **Go on** and a new one takes over.
- What was sent to a provider before cannot be taken back.
- Marshal takes the memory out of the saved copies of this project too. All else in a copy stays, and it can still be brought back. A line tells you how many copies were cleaned, and names each one that could not be, such as a damaged one: remove it under [Saved copies](settings.md#saved-copies) when you want the words gone.
- The files that the engines keep on this computer can still hold the words. Marshal does not change those.
- Bringing back a saved copy from before does not bring the forgotten memory back.

- Orders and reports of work from before are not told to engines either.
- Where earlier messages of a conversation are left out, a line in both windows says so.
- Your other kept memories are still told, also when they share words with the forgotten one.

Two things can still carry the words:

- **The standing requirements in Tasks** go with every plan and every worker, as you wrote them. If the forgotten fact stands there, take it out yourself.
- **Your files and the history of Git.** An engine that works in the project can read both.

**A kept memory that says only what you forgot** is not told to engines. Both windows name it. To have it told again, click **Tell engines again** beside it, or open it, change its words and save it.

**A fact that you forgot can be kept again.** When it is proposed once more and you click **Keep**, engines are told it from then on.

## Moving memories between projects on the Web

You can export a project's memory and import it into another project or share it with a teammate:

- Click **Save the memory as a file** to export your kept memories.
- Click **Take memories from a file** in another project to pick a memory file. What you have already is marked **Is here already**. All others are chosen at first; click **Keep it** on one to leave it out. Then click **Keep ... memories**.

## In the terminal

Open **Actions → Memory**. Use **Write one down** to add a memory, **Change it** to edit one or **What happened to it → Bring this text back** to restore earlier wording. Open **Forgotten ones, files and engines** for sharing and transfers. To import, choose **Take memories from a file**, select the memories and click **Keep the marked ones**.

## Turning recall off

If you want new conversations and workers to start without the project's stored memories, set **Settings → Tell a new conversation what the project remembers** to **No** (globally or **Only in this project**).

## Do not store secrets in memory

Marshal saves memory text as written and does **not** redact passwords, API keys or tokens from memories. Keep credentials out of project memory.
