# v0.7.13

Found while Marshal built Marshal: the other providers. v0.7.12 was tagged but its files were never published; this release carries all of it.

- **A model list that could not be read is reported, not shown as empty.** When the provider's CLI could not be asked for its models (it did not start, or its answer was cut short), Marshal now says so instead of answering that the provider "listed no models".

- **Marshal uses the Codex account you start it with.** A `CODEX_HOME` given when Marshal starts is now used everywhere: for the Codex limit on the Board and the Web Board, for the decision whether Codex has limit left, for Codex workers and for a Codex planner. The Board names the account in use by its label. `/marshal settings codex-home <label>` chooses among the Codex homes the Team view lists. When the account in use is spent and another listed one has limit left, Marshal moves to it by itself and says so in the Activity (the governed edition never switches by itself).

- **Your choice of worker is kept.** A task you reassign to a provider is no longer moved to another provider silently. When the provider you chose cannot run (not installed, not signed in, or out of limit for the models it would use), the build is refused with the reason and your choices. A provider counts as out of limit only when the model group Marshal would use for it is spent: Antigravity with Gemini limit left is usable although its Claude and GPT group is spent.

- **Provider, model and effort per task.** `/marshal reassign <task> <provider> [model] [effort]` sets all three, and a chat order may name its worker ("build this with agy gemini-4-neon high"). The task card, the lane and the Activity show provider, model and effort, on the Board and on the Web Board. The defaults per provider are settings: `claude-worker-model`, `claude-worker-effort`, `codex-worker-model`, `codex-worker-effort`, `agy-worker-model`, `agy-worker-effort`, `opencode-worker-model`, `opencode-worker-effort`. The limit is checked for the model that is really started, and Codex and Antigravity workers are started with that model.

- **The Marshal's own model is a setting.** `marshal-model` and `marshal-effort` choose the model and effort the Marshal chat starts with; `[m]` on the Board shows and changes them for Claude Code. Before, the chat silently took the CLI's own default.

- **Manual: merging is plain.** A refused merge and a failed check now show the whole reason and the check's output, on the Board answer and in the Activity. A failed check at merge time no longer sends a finished hand-in back for rework. When another task merged first and touched the same file but the two changes merge without a conflict, Marshal merges the hand-in itself and keeps your review; only a real conflict asks for a rebuild. `/marshal edit <task> check <command>` changes the check of a task that is not merged yet, and the task's current check always runs before a merge. The Activity no longer says "checks passed" when the worker's check failed or did not run.

- **A rule you confirm during review binds.** Confirming a project-memory record while an architecture revision waits for Accept now gives you the revision again with that rule confirmed and binding, instead of saving it as "Suggested (not confirmed)". A rule whose record you later reject or correct is no longer shown as confirmed. The Web Board's Accept screen lists the architecture's rules, confirmed and suggested.

- **The limits headline is the tightest window.** The headline of a provider on the Board, the Web Board and the phone summary is now the lowest window among the model groups Marshal would use for it, and every spent window is named with its reset time.

- **Auto: the Marshal cannot change a task's model, effort or pinned provider by itself.** Such a change needs your order.

- Text kept from a failed check or from a provider's limit message no longer carries home paths or e-mail addresses.

## Upgrade

Nothing to do.
