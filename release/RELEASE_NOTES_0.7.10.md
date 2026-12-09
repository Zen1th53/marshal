# v0.7.10

- **Manual: a new task list never drops a task by itself.** `/marshal tasks` (or asking the planner to re-make the tasks) on a run that already has tasks keeps every old task; when the new list leaves out tasks that were never built, Marshal names them and says how to remove one with `/marshal drop <task>`.

- **Manual: stop a plan that is still being made.** "stop planning" in the chat or `/marshal stop` on the Board cancels the running plan, architecture or task-list step and answers plainly; nothing from it is saved. A second planning order while one runs now says how to cancel it instead of only "wait for it to finish".

- **A plan never gives a task to a provider that is out of limit** while another installed provider has limit left: Marshal reads the same limits the Team view shows (a 0% reading, or a limit the provider itself reported) and assigns the next provider; the plan's revision note says why. The Board's "building <task> with <provider>" now names the worker that really runs.

- **Manual: `/marshal close` on a run in which nothing was built closes it** without delivering (your branch is unchanged), instead of asking you to merge tasks that never ran. A close that must wait for a hand-in now names both ways forward: merge it, or drop it.

- **Manual: a dependency the planner guessed no longer traps a task.** `/marshal after <task> <task>...|none` (or "order-2 does not need order-1" in the chat) sets the tasks a task waits for; until now only a drop could remove one. A file you add to a task (by `/marshal files` or a return that names it) and your notes are told to the worker as overriding the planner's older "touch no other file" instructions, so the brief no longer contradicts what the hand-in is checked against.

- **`marshal doctor` warns before the first build when Git has no user.name or user.email** and prints the two commands that set them; the Board's readiness (`c`) shows the same row before the first build. Until now a Manual build was refused only at dispatch.

- **A finished build is never thrown away by Marshal's own time limit.** When a worker hands in before the 15-minute attempt limit, recording the hand-in and re-running its checks finish even if they pass the limit; the build is no longer reported as "took too long and was stopped" while the lane said "building". Stopping it yourself still stops it.

- **Workers run their own tests (default edition).** Claude and Antigravity workers may run the task's checks and ordinary build and test commands (go test, npm test, pytest, cargo test, make and the like) without anyone to approve them; Codex keeps its workspace sandbox but may write to the Go, npm and other user build caches. The allowed commands are builds, tests, formatters and read-only listing (no shell, network tool, `git push`, `rm`, `npx`, `node` or `find`). A command the worker's CLI refused shows at once in Activity and on the task row ("worker could not run: go test ./... (permission)"). A hand-in with no changes, or whose check the worker never ran, says so on the row instead of looking plainly built. The governed edition is unchanged.

- **Manual: change a task without starting over.** `/marshal files <task> <file>...` lets a task change more files (`-file` removes one), `/marshal criteria <task> <c1; c2>` replaces its acceptance criteria and `/marshal note <task> <text>` adds to its instructions; the same changes work as plain orders in the chat. A `/marshal return` whose reason names project files lets the task change them. A hand-in that was not kept says why and where the worker's commit, branch and worktree are; a dropped task no longer holds back the tasks that waited for it.

- **Smaller Manual fixes.** `/marshal stop` with nothing running says so and names `/marshal drop <task>` and `/marshal close`. A Board command that ends without an answer now says it finished and the task's state. A failed step names the step ("Build order-1 didn't work: ..."), not "/marshal", also when you pressed `y`. From you no longer offers `y merge` for a hand-in whose review is still running. The chat writes file names in backticks, so `__init__.py` keeps its underscores.

- **Task card.** `Enter` on a task row of the terminal Board's Run page now shows the whole task: instructions, acceptance criteria, check, rework asked for, branch, worktree and hand-in commit, the last step with its time, and the last review in the reviewer's words. Long cards scroll with `j`/`k`; `Esc` closes.
- **Long chat orders.** An order or plan request you give in the chat is carried whole up to 24,000 bytes, line breaks included (it was cut at about 4 KB, and a plan request had to be one line). Over the limit Marshal refuses it, names the limit and sends nothing.

- **Manual: the chat knows what you did on the Board.** Commands you type on the Board, with their answers, and every task state change reach the Marshal chat as one line each the next time it reads the run (`marshal_status` returns them as `board_events`, at most 20 with a count of earlier ones). The chat is told to read the run state before it answers how things stand, so it no longer says the run moved by itself or that you never ordered a step you gave on the Board.

- **A final check that does not accept the architecture says why.** When the independent architecture check finds a rule of the accepted architecture not met (for example "every public function has a docstring"), the run pauses with "The final check did not accept the result", the rule and the checker's reason, and the way out: fix the code, or change the rule in the architecture (press `a`). It no longer reads "could not be tied to the project's accepted design" with only a retry offered, which checked the same code again. A final check refused because a memory change left the accepted contract out of date says so: "The project contract changed after you confirmed a memory record: accept the updated architecture (press a)."
- **Confirming a memory record no longer strands an Accept.** Confirming a record while an architecture revision waited left the owner's Accept unapplied ("could not apply it yet"), the Board at "Architecture accepted · continuing" and main at the first commit. Marshal now carries the revision onto the current confirmed memory and applies the Accept; when the change alters a required rule, you are told in one line and the updated revision waits for your review at once.
- **Unconfirmed memory no longer becomes a binding rule.** An architecture rule that restates a memory record you have not confirmed is shown on the Accept screen as "Suggested (not confirmed)" and is not enforced by the final check until you confirm that record. A rule broken only by code the run did not change is reported as a pre-existing finding in Activity and no longer blocks delivery.
- **A key typed in the chat is not stored.** The chat tail kept for a provider switch, and the shared channel, replace a recognized secret (API keys, cloud and chat tokens, database URLs with a password) with `[REDACTED secret]`; before, some formats stayed verbatim in `.marshal/`.
- **The Marshal can propose a correction of a confirmed rule.** It saves the new rule naming the one it replaces; the Board and Web Board show it as a correction waiting for you, and your confirmation retires the old rule. Nothing changes until you confirm.
- **Memory view in plain words.** Earlier sessions Marshal imported and set aside itself are no longer counted as "rejected" in the Memory header; they are named as "earlier sessions kept as history". Records read "saved by the Marshal" or "confirmed by you" instead of "authority agent" and "authority operator".
- **Saved rules waiting for you are named calmly.** When nothing else waits, the Board's From you row reads "nothing urgent · N saved rules wait for your confirmation (3, then a)" instead of "nothing".
- **Your tmux servers are left alone.** When Marshal looked for an older control centre of the project it also listed the sessions of every tmux server in tmux's own socket folder, yours included, and could end a session there that carried Marshal's mark and the project's name. It now looks only in its own socket folders.

## Known

- A memory record confirmed while an architecture revision waits for Accept stays "Suggested (not confirmed)" in that revision; it binds from the next one.

## Upgrade

Nothing to do. In Manual, a new task list no longer removes older tasks that were never built: remove one with `/marshal drop <task>`.
