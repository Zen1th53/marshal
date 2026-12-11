# v0.9.0

Marshal 0.9.0 is the first release that runs clean on the Mac from end to end. Marshal built it itself, and it was tried on a fresh clone of its own repository: the architecture, the Web Board and Auto mode on a large real project.

- **Auto mode plans on a fresh project.** A goal you give in Auto starts planning by itself, without asking you to accept an architecture first; acceptance is asked for when the work is delivered. When something does wait for you, the Board says what it is and which key clears it, and it no longer blames the provider.
- **The architecture reads the code's build tags.** Editions declared with `//go:build` lines are read from the files, editions and provider adapters show as their own parts, and a large repository gets 30 minutes for its draft. The diagram shows the connections of the part you select, with a switch for all of them.
- **The Web Board link reaches you, and only you.** When no browser can be opened, the one-time link is shown on the Board and in the chat, and `marshal board` prints a fresh one while Marshal runs. The link's secret is never written to a log, a used link is refused, and an unused one expires after five minutes.
- **The Web says what the Web can do.** Next steps are buttons on the page (Prepare tasks, Draft requirements and design), the Marshal's notes render as formatted text, and the goal box grows with what you type.
- **Limits tell the truth.** A limit window that has not started says "not started" instead of a reset time that moves. The Web lists every Codex account, as the terminal does. OpenCode shows one consistent statement.
- **`/model` sets the effort too.** `/model <provider> <model> <effort>` sets it for new tasks and passes it to the worker's CLI. `/marshal model` prints what is in use.
- **The worker you name is the worker you get.** Say "use codex gpt-6.2-sol medium workers" in a goal and Marshal checks that worker once and builds with it, on a fresh project too. "Do not use codex workers" binds nothing. When a worker really cannot run, Marshal says why and how to fix it. The Web shows the worker before you build and can reassign a task.
- **Asked once, told plainly.** Confirming the requirements in the chat also answers the final check. A check that already passes before any change gets a warning that it proves nothing. A used Web link is refused, signs out the page it opened, and says how to get a new one.
- **The model and effort you name reach the worker.** A goal that names a worker, model and effort binds every task of the run to them, in Auto too, and the Board shows "by codex gpt-6.2-sol medium".
- **A refusal says why, in full.** When delivery is held, the Board shows the whole reason and the Marshal gets it too. An obligation a review marked N/A is shown with its reason and can be accepted on purpose; it never passes on its own.
- **One key for the next step.** The architecture can be accepted in the terminal (a opens the summary, Enter accepts). A Board hint reminds you to press F11 when the chat has the keys. Untracked files that block delivery are named, with a key to try again.
- **Quit means quit.** `q` always asks first and Enter quits; only `d` leaves Marshal running. Typing in the chat while an answer box is open no longer jumps to the Board.
- **The same words after a restart.** Restored runs read exactly as live ones did, a failed check shows the worker's own reason, and the Codex planner no longer asks about hooks on every start.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept.
