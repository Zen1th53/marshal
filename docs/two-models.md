# Two models in one conversation

You can bring a second model into any conversation so that two models look at the same project together:

- **The lead** is the Marshal of the conversation. It can edit files, run commands (within your chosen permission mode), and order workers, also in a project that is [built as a tree](tree.md#work-in-a-tree).
- **The second** only advises. It reads the project and speaks with the lead before the work and after it, but changes nothing.

## Which engines can be the second model

Any ready engine can **lead**. Only **Claude Code** and **Codex** can be the **second** model:

- For **Claude Code**, Marshal runs the second model in Plan mode and takes away its tools for writing, editing, running commands and starting sub-agents. Your personal MCP servers are left out too.
- For **Codex**, Marshal runs the second model in **Read-only** mode and declines any permission request to change files or run commands.
- **Antigravity** cannot be the second model because its own settings decide what it may change without asking, so Marshal cannot reliably keep it read-only. It can still be the lead while Claude Code or Codex advises.

## Adding, changing and removing the second model

- **Web window:** click the name of the model at the message box, then **+ Add a model that advises**, and choose one; the suggested one is marked. Its name then stands beside the lead's at the message box. Click it to change it, or the **×** beside it to remove it. The model window also has **Swap**.
- **Terminal window:** open **Model and effort**, click **Add a second model** and pick the engine, model and effort. To remove it, return to **Model and effort** and click **Remove** beside **The second**.

You can pair two models from the same engine (for example Claude Opus and Claude Sonnet, or Claude Haiku and Claude Sonnet) or models from two different engines (for example Claude Code and Codex). Your pairing and who leads are saved with the conversation across restarts.

## Talking with the adviser, or to just one

Once there is a second model, a button beside **Send** says who gets your message: **with the adviser**. Click it to choose. It is the same in both windows. Your choice stays until you change it; only **discuss with the adviser** counts for one message, and then the choice from before is back.

- **with the adviser** — the lead does what you ask, and the adviser advises it. You read all of it.
- **discuss with the adviser** — the same, but for this message the two discuss it before anything is changed: the lead first tells the adviser whether it agrees, what it will do and what it has against the advice.
- **only \<lead\>** — only the lead answers. The adviser is not asked.
- **only \<second\>** — only the adviser answers, and it speaks to you.

There is no separate second answer to your message. If you want two independent opinions, send the question once to each.

With the adviser a reply takes longer, because the lead waits for it, and it uses more of your limits: a plain question asks the adviser once, an order that changes something usually twice, and a discussion more often. The plan of a new project as a tree is made by the lead alone.

### What the two say to each other

Marshal carries the words of one model to the other, one after the other inside the same message:

1. **Guidance.** The adviser reads your message and the project, and tells the lead what matters. The lead waits for it. When it has nothing to add, it says so.
2. **The lead goes on.** It does what you asked, with the guidance in hand. If it thinks the guidance is wrong, or needs an answer first, it can write to the adviser instead. With **discuss with the adviser** it is told to do that every time and to change nothing yet. The adviser answers, and the lead begins.
3. **You decide, when they do not come together.** If they still do not agree before the work, it waits for one click: **Go the lead's way** or **Go the adviser's way**. Both are told what you chose. When the models have written down their ways, the question names both.
4. **A look at the result.** When the lead has changed a file or given orders to workers, the adviser looks at that. If it objects, the lead repairs it or says why not, and the adviser looks once more. If it agrees and names one small thing that is still missing, the lead does that too.

Your order stands above the advice, and both are told so. If the adviser says that something you ordered should not be done, or that it was left out on purpose, you are asked: **Do what I ordered**, or **Go the adviser's way** before the work and **Leave it as it is** after it. When the adviser says that something was not done, the question quotes it. You are also asked when the lead holds back by itself and nothing is done in the end.

When the two discussed your message and Marshal sees no change in the folder, the line **Marshal sees no change in the folder.** stands under the reply. That is as it should be for a question. If it was an order, it can still be open: send it again, or write what you want done.

The lead stands on the left and the adviser on the right. In a narrow window they stand one below the other, the lead first. A small line with a number stands over each part, such as **1 · Guidance for the lead** or **5 · Look at the result**, so you see in which order they spoke. Another one below tells how it ended, such as **The adviser objects.** or, when it only repeats what you have already decided about, **The adviser holds to what it said before you decided.** All of it stays when you open the conversation again later.

That the adviser agrees is its opinion, not a test. Work that was given to workers goes on after the reply; the adviser sees the orders, not yet what comes of them.

If the adviser cannot be reached or takes too long, its column says why and the lead goes on alone. When you forget a memory while a reply runs, Marshal keeps back what could still hold it, and a line says so.

Each reply has its own **Stop** button for as long as the discussion lasts, also while that model only waits. **■** on the Web or **Stop** in the terminal stops both. A Stop counts only for the reply it was shown with, never for the next one.

## Acting on an objection and swapping roles

Look below the latest reply from the second model.

- **Let the lead act on this** appears after a discussion only when the adviser's last word was an objection to the result. It passes that objection, and nothing else, to the lead to carry out under the lead’s permission mode. Under a reply that the adviser gave you alone, it passes on the whole reply.
- **Swap** exchanges roles for the next message once the lead finishes, if both models can advise. An Antigravity lead cannot swap.

If one of the two models fails or reaches its usage limit while the other is still available, Marshal says why and offers **Go on with \<model\> only**.
