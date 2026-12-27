# Memory

> This page covers [unreleased 1.1.0 on `main`](README.md). The installer gives you 1.0.8.

Conversations and workers can draw on the same project memory across engines. For example, a decision kept while talking with Claude Code can help Codex on a later task.

Memories are stored in Marshal's own state folder outside your project files.

![The Memory page: one proposed memory waits for Keep or Drop](img/memory.png)

## What happens to a proposal

When an engine proposes a memory, Marshal immediately saves its title and text as a pending proposal. Both windows show a card with two choices.

- Click **Keep** to add it to shared project memory. With recall on, new conversations receive a limited selection and workers receive memories relevant to their task.
- Click **Drop** to discard the proposal.

## Managing memories on the Web

Open **Memory** in the Web window.

- **Add a memory:** write a memory yourself at any time.
- **Search and filter:** search by text or filter by kind (such as **Decision**).
- Click a kept memory to **Edit** it. **Open the conversation** appears only if the memory links to one. To remove it permanently, click **Forget it** and then **Yes, forget it**.
- **See what was forgotten:** **What was forgotten** lists the names of forgotten memories. Their words are gone.
- **What you forget is told to no engine again.** The same thing can have been said in other words, in another language or by the engine itself, and Marshal cannot recognise all of that. So after **Forget it** no engine is told anything that was said in this project before that moment: not a new conversation, not one that you go on with, not a copy, a second model or a worker. Your other kept memories are still told, also when they share words with the forgotten one, and you still see all your conversations. When earlier messages of a conversation are left out, a line there says how many. An engine that you go on with starts anew and knows only what you write from then on. A worker that was open gets nothing more; click **Go on** and a new one takes over. What was sent to a provider before cannot be taken back. Bringing back a saved copy from before does not bring the forgotten memory back.
- **A kept memory that says only what you forgot** is not told to engines either. Marshal names such memories in both windows. To have one told again, click **Tell engines again** beside it in the Web window, or open it, change its words and save it.
- **A fact that you forgot can be kept again.** When it is proposed once more and you click **Keep**, engines are told it from then on.
- **What you drop is only not kept.** The conversation in which it was said is passed on as before.
- **Bring back an earlier wording:** open a kept memory that was changed. Under **Where it comes from**, open **What it said until then** and click **Bring this back**.
- **Choose what engines tell each other:** a new conversation starts with a few lines about what was done in the last ones. Under **What engines tell each other** you choose, for each engine, which engines are told what it did.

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
