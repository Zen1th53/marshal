# Memory

Marshal keeps one project memory shared across every conversation, engine and worker in the project. A decision made while talking with Claude Code is available when Codex or Antigravity works on the next task.

Memories are stored in Marshal's own state folder outside your project files.

![Memory page in dark theme](img/memory.png)

## Nothing is saved without your word

When an engine notices a decision, convention or preference worth remembering, it proposes a memory. Marshal does **not** save it automatically — instead, a card appears in both windows showing the title and text with **Keep** and **Drop** buttons:

- Click **Keep** to save it so future conversations and workers receive it.
- Click **Drop** to discard the proposal.

## Managing memories

Open **Memory** in the Web window (or **Actions → Memory** in the terminal) to view and manage everything stored for the project:

- **Add a memory:** write a memory yourself at any time.
- **Search and filter:** search by text or filter by kind (such as **Decisions**).
- **Edit or forget:** click any kept memory to **Edit** it, **Open the conversation** it came from, or click **Forget it** (**Yes, forget it**).
- **Bring back a forgotten memory:** click **What was forgotten** and press **Bring this back** on any entry you want restored.
- **See what engines receive:** click **What engines tell each other** to inspect the exact memory summary passed to engines.

## Moving memories between projects

You can export a project's memory and import it into another project or share it with a teammate:

- Click **Save the memory as a file** to export your kept memories.
- Click **Take memories from a file** in another project to pick a memory file. Entries already present are marked **Is here already**; select the ones you want and click **Keep it**.

## Turning recall off

If you want new conversations and workers to start without the project's stored memories, set **Settings → Tell a new conversation what the project remembers** to **No** (globally or **Only in this project**).

## Do not store secrets in memory

Marshal saves memory text as written and does **not** redact passwords, API keys or tokens from memories. Keep credentials out of project memory.
