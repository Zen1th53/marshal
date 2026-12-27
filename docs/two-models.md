# Two models in one conversation

You can bring a second model into any conversation so that two models look at the same project together:

- **The lead** is the Marshal of the conversation. It can edit files, run commands (within your chosen permission mode), and order workers. In a project that is [built as a tree](tree.md#work-in-a-tree) it is told to leave changes to workers.
- **The second** only advises. It reads the project and answers beside the lead, but changes nothing.

![The Web window: Haiku leads on the left, Sonnet advises on the right, and both are writing](img/two-models.png)

## Which engines can be the second model

Any ready engine can **lead**. Only **Claude Code** and **Codex** can be the **second** model:

- For **Claude Code**, Marshal runs the second model in Plan mode and takes away its tools for writing, editing, running commands and starting sub-agents. Your personal MCP servers are left out too.
- For **Codex**, Marshal runs the second model in **Read-only** mode and declines any permission request to change files or run commands.
- **Antigravity** cannot be the second model because its own settings decide what it may change without asking, so Marshal cannot reliably keep it read-only. It can still be the lead while Claude Code or Codex advises.

## Adding, changing and removing the second model

- **Web window:** click the name of the model at the message box, then **+ Add a model that advises**, and choose one; the suggested one is marked. Its name then stands beside the lead's at the message box. Click it to change it, or the **×** beside it to remove it. The model window also has **Swap**.
- **Terminal window:** open **Model and effort**, click **Add a second model** and pick the engine, model and effort. To remove it, return to **Model and effort** and click **Remove** beside **The second**.

You can pair two models from the same engine (for example Claude Opus and Claude Sonnet, or Claude Haiku and Claude Sonnet) or models from two different engines (for example Claude Code and Codex). Your pairing and who leads are saved with the conversation across restarts.

## Talking to both, or just one

Once there is a second model, a button beside **Send** says who gets your message: **to both**. Click it to choose. It is the same in both windows, and your choice stays until you change it.

- **to both** — both models receive your message and stream their replies, each under its own name, with its own time and tokens. The Web window marks them **leads** and **advises**, the terminal window **the lead** and **the second**.
- **only \<lead\>** — only the lead answers.
- **only \<second\>** — only the adviser answers.

Each model is told what the other model said since its last reply, so they stay in sync even when you address only one for a turn.

While both are writing, their replies stand side by side: the lead on the left, the second on the right. When both are done, they fold into one column, the lead first. (In 1.1.1 they will stay side by side.) In a narrow window they stand one below the other from the start.

While both are replying, each reply has its own **Stop** button so you can stop one while the other finishes, or stop both with **■** on the Web or **Stop** in the terminal. A Stop counts only for the reply it was shown with, never for the next one.

## Acting on advice and swapping roles

Look below the latest reply from the second model.

- **Let the lead act on this** appears when the adviser finishes successfully with text. It passes the advice to the lead to carry out under the lead’s permission mode.
- **Swap** exchanges roles for the next message once the lead finishes, if both models can advise. An Antigravity lead cannot swap.

If one of the two models fails or reaches its usage limit while the other is still available, Marshal says which one fell silent and offers **Go on with \<model\> only**.
