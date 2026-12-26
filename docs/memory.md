# Memory

Marshal keeps one project memory shared across every conversation, engine and worker in the project. A decision made while talking with Claude Code is available when Codex or Antigravity works on the next task.

Memories are stored in Marshal's own state folder outside your project files.

![The Memory page: one proposed memory waits for Keep or Drop](img/memory.png)

## Nothing is saved without your word

When an engine notices a decision, convention or preference worth remembering, it proposes a memory. Marshal does **not** save it automatically — instead, a card appears in both windows showing the title and text with **Keep** and **Drop** buttons:

- Click **Keep** to save it so future conversations and workers receive it.
- Click **Drop** to discard the proposal.

## Managing memories

Open **Memory** in the Web window (or **Actions → Memory** in the terminal) to view and manage everything stored for the project:

- **Add a memory:** write a memory yourself at any time.
- **Search and filter:** search by text or filter by kind (such as **Decision**).
- **Edit or forget:** click any kept memory to **Edit** it, **Open the conversation** it came from, or click **Forget it** and then **Yes, forget it**. Forgetting is final: a forgotten memory cannot be brought back.
- **See what was forgotten:** **What was forgotten** lists the names of forgotten memories. Their words are gone.
- **Bring back an earlier wording:** open a kept memory that was changed. Under **Where it comes from**, open **What it said until then** and click **Bring this back**.
- **Choose what engines tell each other:** a new conversation starts with a few lines about what was done in the last ones. Under **What engines tell each other** you choose, for each engine, which engines are told what it did.

## Moving memories between projects

You can export a project's memory and import it into another project or share it with a teammate:

- Click **Save the memory as a file** to export your kept memories.
- Click **Take memories from a file** in another project to pick a memory file. What you have already is marked **Is here already**. All others are chosen at first; click **Keep it** on one to leave it out. Then click **Keep ... memories**.

## Turning recall off

If you want new conversations and workers to start without the project's stored memories, set **Settings → Tell a new conversation what the project remembers** to **No** (globally or **Only in this project**).

## Do not store secrets in memory

Marshal saves memory text as written and does **not** redact passwords, API keys or tokens from memories. Keep credentials out of project memory.
