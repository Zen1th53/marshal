# Two models in one conversation

You can bring a second model into any conversation so that two models look at the same project together:

- **The lead** is the Marshal of the conversation. It can edit files, run commands (within your chosen permission mode), and order workers.
- **The second** only advises. It reads the project and writes its reply under the lead's reply, but changes nothing.

With one model, the only sign of this is the **Add a second model** button in the model window.

![The terminal window: Haiku leads, Sonnet is the second and advises](img/two-models.png)

## Which engines can be the second model

Any ready engine can **lead**. Only **Claude Code** and **Codex** can be the **second** model:

- For **Claude Code**, Marshal runs the second model in Plan mode and takes away its tools for writing, editing, running commands and starting sub-agents. Your personal MCP servers are left out too.
- For **Codex**, Marshal runs the second model in **Read-only** mode and declines any permission request to change files or run commands.
- **Antigravity** cannot be the second model because its own settings decide what it may change without asking, so Marshal cannot reliably keep it read-only. It can still be the lead while Claude Code or Codex advises.

## Adding, changing and removing the second model

- **Web window:** open the model window from the message box and click **Add a second model**. Once two models are active, the model window shows **Lead** and **Second** tabs at the top (plus **Swap** and **Remove the second model**), and the second model's name appears next to the lead's in the message box.
- **Terminal window:** open **Model and effort**, click **Add a second model**, and pick the engine, model and effort.

You can pair two models from the same engine (for example Claude Opus and Claude Sonnet, or Claude Haiku and Claude Sonnet) or models from two different engines (for example Claude Code and Codex). Your pairing and who leads are saved with the conversation across restarts.

## Talking to both, or just one

Once there is a second model, a row appears at the message box: **Who should answer?** in the Web window, **Who answers:** in the terminal window.

- **Both** — both models receive your message and stream their replies, each under its own name, with its own time and tokens. The Web window marks them **leads** and **advises**, the terminal window **the lead** and **the second**.
- **Only \<lead\>** — only the lead answers.
- **Only \<second\>** — only the adviser answers.

Each model is told what the other model said since its last reply, so they stay in sync even when you address only one for a turn.

While both are replying, each reply has its own **Stop** button so you can stop one while the other finishes, or use the main **Stop** button to stop both.

## Acting on advice and swapping roles

Below each reply from the second model, two buttons appear:

- **Let the lead act on this** — passes the adviser's reply to the lead as an instruction to carry out (under the lead's permission mode).
- **Swap** — switches roles so the second model becomes the lead from the next message on, and the former lead becomes the adviser.

If one of the two models fails or reaches its usage limit while the other is still available, Marshal says which one fell silent and offers **Go on with \<model\> only**.
