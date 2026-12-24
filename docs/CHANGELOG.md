# Changelog

## 1.1.0

A new Console, one chat for every Marshal, and nothing granted without your answer.

### Changed

- Auto is locked in 1.1.0 and marked "Soon" in the terminal and on the Web. A project saved in Auto opens in Manual and says so once. An unfinished Auto run is closed without delivery, and Marshal names the branches and folders that hold its work. If you want such a run delivered, deliver it before you upgrade.
- In the terminal you no longer need to type commands. **Actions** in the bottom line shows what you can do now, the likeliest next steps are buttons above the message box, and Marshal's messages have buttons in place of commands. Typed commands still work.
- Marshal opens in the new Console, in the terminal and on the Web. `/view board`, or **More → Back to Board** on the Web, shows the Board. The terminal opens the Console again at the next start.
- Workers have no window of their own. **Ctrl+K**, then **Open worker <name>**, shows what a running worker prints, inside the Board.
- `q` and `/quit` only leave the terminal. The question names the work that keeps running, and nothing stops.
- The Marshal chat is always drawn by Marshal, on the left of the Board. The view in the provider's own window (`/view chat tmux`) is gone; a saved choice is ignored, and Activity says so once.
- Antigravity can still be the Marshal, now in the chat that Marshal draws. As the Marshal, Antigravity has so far run only with a stand-in engine and in one short live probe of its structured mode, not in a full real session. In a project with its own `.agents/hooks.json` it cannot be the Marshal, and Marshal says so.
- When the Codex account in use runs out and another one has room, Marshal asks whether to switch or to wait for the reset. It no longer switches by itself.
- A request that nobody answered is no longer granted by a timer. Marshal asks its chat again up to five times and then shows you one card. A memory nobody reviewed stays unreviewed and becomes a card after 20 minutes.
- Only you can change safety limits, checks, the work mode, provider switches and worker commands, wherever the request comes from. A refused setting says why.
- Worker commands and the worker test command can no longer be set to a system package manager or to a way of becoming root.
- Marshal uses its own copies of `CAPABILITIES.yaml`, `PACK-VERSION.yaml` and `RUNTIME-VERSION.yaml`. A copy you edited in the project is left alone and not used, and `marshal doctor` names it. A copy that does not parse no longer blocks the terminal; `marshal doctor` also names the line. For a missing or unreadable copy it gives the command that helps.
- Marshal no longer uses tmux. The installer asks for Git. If you have Claude Code or Codex, it also says when the Node.js 22 they need is missing. `marshal` keeps the project working in the background and opens in your terminal; closing the terminal stops nothing. If a Marshal of an older version is still running in the project, you choose whether to finish there or to stop it. See [Upgrading](upgrading.md#upgrading-to-110).
- `/claude`, `/codex`, `/agy` and `/opencode` open a conversation of your own that Marshal draws, not a window of the provider. `F11` leaves it running and returns to Marshal; the same command comes back to it. Name one more folder with `/claude new --add-dir <folder>`. Options of the provider that Marshal cannot pass on are refused, not ignored.
- `/takeover <worker>` stops the worker and goes on with its conversation yourself, in the worker's own folder. Where that conversation is not known, the worker keeps running until you add `new`. While your conversation is open, Marshal starts no worker on that task: **Continue** and a build tell you to finish or close it first. `/end` closes it, and the next worker starts with the files as you left them.
- Conversations of your own no longer get the briefing about other agents' work or Marshal's MCP tools.
- `/view side-by-side`, `/view follow` and `/view readonly` are gone with the provider windows they arranged. **Ctrl+K** no longer lists **Show the active worker pane**, **Show the Board and worker side by side** and **Focus the Board pane**.
- With Claude Code, the Marshal chat no longer loads the services connected to your claude.ai account or your personal tool servers, because their tools can use hundreds of thousands of tokens in one turn. It keeps Marshal's own tools and the servers in the project's `.mcp.json`. The new setting `claude-chat-services`, off by default, brings the others back. Your own `/claude` conversations keep the tool servers you have set up; over the ACP adapter they leave out the services of your claude.ai account. Workers, reviewers and checkers do not load them.
- For Claude Code, Marshal links the official setup page instead of showing a script piped into a shell.
- Marshal refuses an agent's request to run a command with `sudo`, `doas`, `sudoedit`, `su`, `pkexec` or `run0`, also inside longer shell lines, and no approval can allow it. If you need such a command, run it yourself in your own terminal. A Codex chat that keeps your own Codex approval settings refuses it too, through a temporary rules file in the project's `.codex/rules` that Marshal keeps out of Git and removes with the chat. Codex reads that file only in a project it trusts; where the rule does not hold, Marshal says so in Activity.
- Leaving Marshal prints the name of the conversation and whether work goes on in the background.
- `/codex doctor` answers in Marshal and names which of Codex's own checks need attention. Codex's full report is `/codex doctor --all`.
- A key pressed twice, or held down, no longer answers the next card before you could read it. A permission card names the other fields of the call.
- A check that could not run no longer blocks review, merge or delivery in the default edition; every screen says why it did not run, and it is never counted as passed. In the governed edition every approved check must still run.
- When an engine has no limit left, Marshal moves the work by itself only in Auto. In Manual a card asks you: move, wait for the reset, or stop.
- In the terminal Console a word you start to type goes into the message box, also when it was listening to keys. A numbered card takes its number, then `Enter`.
- `/marshal settings` in the terminal is a list you can search. The chosen row says where its value comes from, and `Enter` writes the command for you.
- On the Board, `y` asks before it builds, merges, closes or delivers; `Enter` a moment later does it.
- In the terminal, `Ctrl+K` opens **Actions**, a short list of what you can do now, and `?` a short list of keys. Typing in `Ctrl+K` still finds every command, and `/help all` lists every key.
- A card that waits for you stands right after the last message, in the terminal and on the Web, and shows its answers while you type.
- The terminal uses the same colours as the Web Console when it supports 24-bit colour.
- `/marshal continue` does the same as `/marshal resume`. When the work is finished and only waits for `/marshal close`, it says so and changes nothing.
- Saving a setting at its present value makes it your choice, and Undo returns to the default where the default was in force. `/marshal settings console-display reset` puts the status line back to its default.
- An installed engine without an account reads "not signed in".
- The architecture review has one row of controls. `?` shows how to move around the drawing and what the signs mean, and **More** holds the switches that are used rarely, the overview map among them.
- Settings in the Web Console starts with what is changed most: who builds, who reviews, how many at once, the checks, the commands allowed without a question and the work mode.
- Settings names at most three models that Marshal would not choose, and counts the rest. Where Marshal would choose another model or thinking level, the row says which and why.
- The thinking level is shown with the provider's own name, such as Antigravity's Extra.
- `marshal doctor` stays short when a setting was changed outside Marshal: it counts the choices Marshal has noted, and `--verbose` lists them.
- Marshal uses Claude's Fable only when you name it. Before, the Marshal chat, reviews, the final check and workers could start on it by themselves. They now use Opus, and workers the model in Settings. Activity names the engine and model of each review and final check.

### Added

- The Console, a quieter view with the conversation, one card for what waits on you and a status line.
- The Console's status line can be arranged, in the terminal and on the Web, with one saved layout for both. **Turn time**, off by default, shows how long the current turn has been running.
- **Advanced** adds pages for architecture, logs, tasks, reviews, limits, the computer and settings to the Console.
- On a project with no work yet, the Console names a missing program and gives the install command or link. Marshal does not install these programs itself.
- Claude Code and Codex run over the ACP adapters that the Agent Client Protocol organisation publishes. Marshal downloads an adapter at its first use into its own folder (`~/Library/Application Support/Marshal/adapters` on macOS, `~/.local/share/marshal/adapters` on Linux), never into a project and never with `sudo`, and takes newer versions from the ACP registry. The governed edition asks for one click before the first download.
- **Node.js 22 or newer with npm is now required for Claude Code and Codex.** The Marshal chat, planning, workers, reviews and your own conversations with them all run over the adapters, and Marshal's own direct connection to them is gone. Without Node.js, or when a first download fails, they do not start: the message says what is missing, a card offers the one step that helps, and work that waits is kept. Without a network Marshal starts at once with the adapters it has. Marshal names the file or folder of a mistake in your own Claude Code or Codex settings when it can. It does not run install scripts of the adapters' packages. Codex settings that would let it act without asking or without a sandbox are held tighter, and the conversation says so. The governed edition keeps its own connection.
- **Settings** shows the version of each adapter, updates or removes it and can hold it on the version tested with this Marshal. The line at the message box names the adapter's version. The adapters are not made by Anthropic or OpenAI, and Marshal is not affiliated with them; costs and terms are between you and the provider. See [ACP adapters](providers.md#acp-adapters), also for what such a conversation does not have.
- When an answer in your own conversation is cut off by a crash, a card asks whether to send your message again or leave it. The messages after it wait until you choose.
- In your own conversation with Claude Code, the card for a file change shows the change before you answer. The lines of its tools say the command or the file. When Claude Code changes the model by itself, for example in Plan, a line says so.
- The terminal and the Web Board show the same conversation with the Marshal. It goes on when you close the terminal and is opened again when the host restarts.
- A second terminal runs your commands and orders in the same Marshal and shows the results. It shows every card the Web Board shows, and an answer on one closes it on the other.
- Messages you write while the Marshal answers wait in order. In the Console you can edit them, remove them or send them now, and load earlier parts of the conversation. They are saved at once and go out also after you close the terminal. When you open another conversation, they stay held in the one you left, and `/view chat pending` lists them.
- `/sessions` lists this project's earlier conversations. You can search them, continue, pin or rename one, or start a new one.
- The message line lists Marshal's commands with `/`, finds project files with `@` and, in the terminal, brings back what you wrote earlier with `↑`.
- When the provider of the Marshal chat reaches its limit, messages that wait say until when and go out once after the reset. If the reset is not known, they stay until you send one.
- When Marshal cannot tell whether a message arrived, it asks you once, and never sends the message again by itself.
- Sign in without leaving Marshal: `g` runs the provider's own sign-in program in this terminal, and `marshal <provider> login` does it from a shell. The Web Board shows the command.
- In the Marshal chat you can stop a single answer, choose the model, thinking level and mode, use the provider's own commands and, on the Web, add pictures, where the provider offers them.
- A permission question from the Marshal chat shows in the terminal and on the Web Board. One answer is enough.
- The Web Board opens in its own window when Chrome, Edge, Brave or Chromium is installed, and in a browser tab otherwise. `marshal board --open` opens it from a shell.
- A finished task says how long it took, how many files and lines it changed and how many tokens the model wrote, for Claude and Antigravity also how fast.
- The diff of a task can be switched, on the Web and in the terminal (`/diff`, then `s`): the task, the working tree, the branch, a recent commit and, with Codex, the last turn of the chat.
- The Tasks page shows what each worker does now, like the Runs sheet.
- The browser tab says when something needs you, and **More → Notify me** in the Console turns on browser notifications.
- On the Web, the delivery card opens the changes of each merged task, and **Ask for changes** sends your reason to the Marshal.
- Desktop notices also work on the Mac. When the tool for them is missing, the Board says so once and names the install command.
- New setting `read-claude-limits`, on by default. Turned off, Marshal does not use your Claude sign-in to read your limits.
- The settings and `marshal doctor --verbose` say what Marshal would choose for a setting and why, and which values you set yourself. Nothing is applied by itself.
- `marshal doctor` shows the install command for a missing program on your system, or links its page.
- A hot computer starts fewer workers for Auto runs (half, never below 2) until it cools. In Manual, one Activity line tells you, and nothing is held back.
- In the Web Console, **Pin this value** keeps a setting as yours, and a value changed outside Marshal is marked. **Read Claude limits with my sign-in** can be switched there too.
- In Manual, the Console warns when the computer is hot, short of memory or busy.
- One card says how many memories imported from earlier chats wait for your review.
- On the Mac, the Host view shows the heat level.
- Marshal keeps measurements of checks, workers and limits on this computer only. No setting changes because of them.
- The project's background Marshal ends by itself about five minutes after its work is done, nothing waits for your answer, and every window and browser tab of the project is closed. One you start with `marshal serve` runs until you stop it. From 1.1.0 on, an older Marshal does not join a newer one and names both versions; 1.0.8 and earlier do not notice a newer one, see [Upgrading](upgrading.md#upgrading-to-110). When the background Marshal has another version than your window, the window says so, also for one started with `marshal serve`.
- The Console status line on the Web and in the terminal now shows measured Claude chat speed by default. Both Boards now show the last turn’s context size under **Tokens in context**. Task progress can show running workers and the total worker limit. An idle lane can show the last Claude or agy task's measured speed.
- Console Limits shows local reset times, countdowns and available Codex limit resets. After a reset, Marshal waits for a fresh reading before showing a new balance. Turn on **Who resets next** in the status line editor to see which limited account is due back first.
- When closed runs left worker records behind, a card says how many workers and how much space, and offers **Remove them**, **Keep** or **Show the list**. Marshal never removes them by itself.
- When the disk is almost full, that card comes up by itself, once, and says how much space removing the old records would free. It also asks about records you chose to keep before.
- A worker's lane says what the worker is doing and for how long, how far its own to-do list is, how many sub-agents it runs, when its provider tries again and when Codex changed the model. When a running command prints nothing for two minutes, the lane says that it may be waiting for input. Only what the provider reports is shown.
- The Web shows the live output of a worker: open a task under **Tasks** or **Runs** and press **Live output**.
- In the Web message box, `↑` in an empty box brings back earlier messages, a long paste is folded, and **Set aside** keeps an unsent message as a draft. A mistyped command is not sent the first time; Marshal asks whether you meant another one.
- The terminal's tab says what needs you (`● 2 need you · Marshal`) or that Marshal works, and gets its old title back when you leave.
- In iTerm2, WezTerm, Ghostty, Warp and kitty the terminal itself raises Marshal's notices, so a Mac needs no extra program. The `notifications` setting turns them off.
- The same state has the same mark and word on the Console home, in Auto, in Logs and in Limits.
- When both reviews of a hand-in came from the same engine and model, Marshal says so with the review. Each review still runs in a new session.
- When you change the Marshal's provider, the conversation goes on: the new provider gets the earlier turns, and the chat shows where it took over.
- The conversation keeps notes about model changes, warnings, new tries and shortening, together with the times, the model and the tokens of each turn.
- Long pastes are one line in the terminal's message box and go out whole. `Ctrl+G` opens your message in your own editor. A mistyped command answers "Did you mean …?", and `Enter` no longer takes a command that only resembles what you typed.
- A line at the terminal's message box shows the to-do list, sub-agents and background commands that the provider reports.
- The status line shows the branch with its changed files, added and removed lines and, through your own `gh`, its open pull request. The tokens open to what the last answer took: input, cache and output.
- In a conversation, in the terminal and on the Web, you can search, copy, and open the details of a turn.
- The Web Console says what finished while you were away, and its More menu lets you choose which browser notices you get.
- Marshal no longer chooses its engine in silence. When several engines are ready at the first start, the terminal Console asks which one is your Marshal. When exactly one is ready, Marshal takes it and says so, with the engines it left out and why. A signed-in Claude Code is no longer passed over because its sign-in was not known yet.
- In the terminal, `d` opens the changes of an order in a frame of their own, beside the conversation when the window has 100 columns or more.
- When the Marshal's engine has 10% or less of a limit left, a card offers to go on with another engine. Nothing changes until you choose.
- When a Manual run is delivered in the default edition, a card says so until you mark it as seen.
- A Claude conversation can be copied (`/claude fork <id>`, `/sessions copy`) and taken back to an earlier message (`/sessions back`). The first conversation stays as it is, and files are not changed. It needs Claude Code 2.0.73 or newer.
- When Codex asks you something with choices, the question is a card in the terminal and on the Web. Your choice or your own words reach Codex at once.
- Codex workers can use Marshal's project knowledge and show their to-do list on the Board.
- The Web Console changes the Marshal's model and effort without leaving the conversation, and **Go back…** under **Conversations** goes on from before an earlier message where the provider offers it.
- On the Web, the Host page shows how much memory and disk is in use, a component of the architecture names the goal that changed it last, and a task shows all its earlier reviews.
- On the Web, Settings chooses the Codex account for new Codex work.
- The Web has buttons for the final check and the delivery after the last merge, and in Manual **Stop running work** while a worker works.
- In the terminal Console, `@` lists project files and `?` lists the keys as soon as you type them on the empty line.
- What the Marshal tells you by itself during a run, such as that the run is paused or its closing report, is shown in the conversation, in the terminal and on the Web, and stays after a reload and a restart.
- Orders that Marshal carries out itself stand in the conversation with their answers, also after a restart. A message added to a running answer, and the report of a helper that worked in the background, are shown under that answer.
- In Manual, the card of a stopped build has a **Build** button.
- In the terminal a click answers what a key answers: the first set-up question, the cards (also with a reason or a note you write), the questions before a build, a merge, a stop or leaving, the lists of models, levels, modes and settings, waiting messages, the rows of the panels and the full-screen diff. A click counts half a second after an answer appears, so that it never hits a card you have not seen. To select text in the full-screen diff, hold Shift.
- The card of a finished order offers a review and a return with your note, and the card of a new goal in Manual offers the next steps.
- When several cards wait, one that holds up running work stands first. The card says how many wait, and a click shows the next.

### Fixed

- A double-click on **Open diff** on the Web no longer delivers.
- In the terminal, a click beside **Deny with a reason** no longer throws the written reason away, and a click on "model" in the engine list no longer saves a model you have not seen.
- **Return** on the card of a built Manual order no longer fails with "your project data isn't loaded".
- The Web says that a review is running while it runs and offers no merge until it ends. A run whose tasks were all reviewed no longer reads "accepted without a separate review", and its heading says "Done and reviewed, no final check."
- When the engine you chose cannot work at a later start, for example because it is out of limit, Marshal no longer switches to another one by itself. The terminal Console says why and asks who goes on.
- An engine that you install and choose at once is no longer called missing for half a minute.
- When a second terminal is refused a sign-in that is already open, only that terminal says so.
- Leaving a terminal no longer cancels the Manual step you ordered in it, and a changed work mode shows on the terminal and the Web within seconds.
- Approving a plan no longer waits for a busy disk.
- In Auto, **Restart this worker** on the Web works for workers that run without a window.
- `Escape` acts at once in the terminal, a broken paste no longer holds up the keyboard, and the terminal is put back to normal when Marshal is stopped.
- The terminal draws whole frames, without tearing, in iTerm2, WezTerm, Ghostty, kitty, Alacritty and the VS Code terminal, and inside tmux 3.7b or newer.
- The Board's one-use link no longer shows in the computer's process list, except for a moment with a snap, flatpak or unknown browser.
- `marshal architecture serve` respects `MARSHAL_WEB_OPEN=0`.
- The Web status line redraws only what changed, and its gauges move to a new value.
- The Web Board's movement is calmer and follows the system's Reduce motion setting.
- If Marshal crashes, its workers and the tools they started stop too. A worker that had already finished is named after the next start, with its last reply if Marshal had read it before the crash, marked as not checked, and a resumed Auto run uses its saved result.
- On a Mac, **Stop worker** on the Web works, and a tool that a worker left running stops with it. On Linux, programs that the chat's agent started in the background end with the agent.
- A decision reaches the Marshal once. After a restart, open decisions are asked again and answers from the old chat no longer count.
- An OpenCode worker starts only when it really uses the chosen model; otherwise the task stops and says so. Its hand-in lists refused permission requests, and Marshal waits for its sub-agents.
- The final check no longer judges a task you dropped; it looks only at the work that is in the run.
- In Manual, a final check that refuses the result or stops no longer blocks delivery: say “deliver the run” or type `/marshal close`, and the run's record says that the check did not accept the result or did not finish.
- In Manual, a merge refused for a failed check no longer marks the task as accepted, so the `/marshal build` it suggests works.
- In Manual, a hand-in built with `--skip-tests` or without a check can be reviewed; the reviewer is told that no check was run.
- The question on leaving the terminal names the Manual work that is still running, such as the review of order-1.
- A review cut off because Marshal was closed says so after the restart and offers the same review again instead of another provider.
- In Manual, the card of a hand-in whose check was not run also says that you can merge it as it is.
- When you change the goal or the plan while the finished work waits for Deliver, the same run continues on its merged work after you approve the changed plan once. It used to start a second run from your branch and leave the first one open for ever.
- Asking for a change to work that is already merged builds the change on top of that work, and a changed plan that would drop merged work is refused with the task's name.
- After a new goal replaces a run that was never delivered, that run is closed without delivery and Activity names the branch that keeps its merged work.
- `/marshal close` also finds an earlier Auto run that was left open and kept the work mode locked. It names the run, and a second `/marshal close` closes it without delivering. It also closes a run whose changed plan you have not approved.
- The change card says where each affected task is: not started, running, in review, accepted, merged, stopped or cancelled. It used to call merged tasks "already running".
- Pausing a run that is already paused answers that it is already paused, not "Stop requested."
- A delivered Auto run records that its final check passed on the delivered commit, so the Board can say so.
- After you stop a run while a worker builds, Continue starts the stopped task again in a fresh session and the goal goes on. It no longer ends in “previous task lane attempt is READY”. A stop uses up no automatic retry, the stopped worker's files stay in their folder, and a task that an earlier version left stuck this way starts with Retry.
- Continue also works when Stop came at the moment a task's worktree was being made. The task no longer stays blocked with “branch … already exists without its task worktree”. Marshal lets the worktree finish, and it repairs one that a crash or an earlier version left half made, as long as it holds nothing but the project's own files. A half-made folder is moved aside, not deleted, and a branch with commits is never touched.
- Stop no longer hangs when it comes at the moment Marshal asks a provider's CLI for its version.
- A run closed without delivery ticks only the stages that every task went through. It no longer shows build, review and merge as done.
- Closing a run without delivery names a branch only when that branch holds the work. If nothing was merged, Marshal says so and names the branch or folder that holds the unfinished work.
- In Manual, orders written behind “Save the goal: …” are no longer saved as part of the goal. “Save the goal: a tide command. Make one task for it and build it.” saves the goal, says what it saved, and passes the message on to the Marshal. If the goal and the orders cannot be told apart, the Marshal gets the whole message and nothing is saved.
- In Manual, “merge order-5” in the chat works while another task builds, like `/marshal merge order-5`. The same holds for building, reviewing, dropping or accepting a named task, and a refusal gives that command's own reason.
- In Manual, a merge is no longer refused because another task is under review. That review is repeated on the merged work.
- A task whose worker ended without a result no longer stays "dispatched" with nothing running: you can build it again, and tasks left that way by an earlier version are freed when you open the project. In the governed edition the new attempt asks for its own approval.
- An answer in the Web that comes too late says that the decision changed or was already answered.
- `/status` shows the open run instead of "none yet".
- A copied project no longer takes over the original's saved conversations and waiting messages. A moved project keeps its own.
- Marshal keeps up to 256 MiB of saved conversations per project. When that is nearly full, it removes the saved text of the oldest closed ones and tells you which; they stay in `/sessions` and go on from the provider's own history. A full store no longer refuses your answer to a waiting card.
- In Manual, merging, building or dropping one task is no longer refused with "conflict" because another task of the run changed at the same moment.
- A delivery that was cut off before your branch moved can be delivered again: in Manual merge the task again, in Auto continue the run. If Git left files half updated, Marshal names them and waits.
- `/codex doctor` no longer says that the doctor did not complete when one of its checks failed.
- Two orders whose workers finish together are both kept. Before, an order given while another one was building could send finished work back to "ready to build".
- A Codex reviewer can look things up in the project's knowledge.
- Long answers are shown whole in the terminal and on the Web Board; before, both stopped at 4,096 characters. An answer appears while it is written, also inside a long paragraph.
- The names of Marshal's own tools are no longer shown as "[REDACTED secret]".
- The terminal could show a worker's model as the Marshal's, and neither screen showed a model you had changed in the conversation. A newly opened window gave old messages the present time.
- When you change the work mode while the Marshal is answering, the conversation says that the answer was cut off.
- When Codex tries again by itself, your own conversation says "Codex tries again" and no longer shows an error.
- A waiting message stays with the conversation it was written for.
- A client that checks tool arguments before calling Marshal now names the missing key of the action it was given. A stage without `stage` was reported as a broken order.
- A question that waits for a key, such as "Press Ctrl+X again to stop", stays in the footer while a build reports.
- On a Mac, Marshal starts Git directly and less often, so the final check in Auto should take less time.
- `marshal doctor` in the governed edition says that it cannot run work on a Mac and that the default edition can.
- A setting refused on the Web says why, for example that a worker command cannot use `sudo`.
- **This conversation** on the Web names everything that is not known yet in one line.
- `Esc` stops the running answer wherever the line says TYPE, also after you reopened the window. The conversation then says "Stopped by you" instead of "Turn failed".
- A change of the work mode no longer takes away what you are typing in the terminal.
- `Ctrl+K`, **Continue** works in the terminal Console after a Stop, and the stopped worker starts again instead of "Marshal could not start a worker".
- In Auto, a Stop is no longer reported as a crash of the worker and uses up no automatic retry.
- Marshal shows in every window and on the Web when Codex or Claude is signed out, with the command that signs in. **Check again** (`r`) looks at once.
- With one account per engine, Marshal no longer names its folder.
- In Manual, `plan it`, `build it`, `run the final check` and `deliver the run` work in every terminal window, also for a run made of chat orders. `deliver the run` never ends a run without delivering it; it says why it cannot deliver.
- A final check that refuses the result is reported as refused, with its reasons, before and after you deliver over it.
- The Console no longer repeats a build or merge line that is no longer true.
- The answer to a command stays on the screen when the run changes because of it, and the first letter you type closes an open answer and is part of your message.
- Auto goes on with another provider when a worker reaches its limit in the middle of a build; before, the run stopped.
- A plan that Marshal refused is shown in every terminal window, not only on the Web, and the window says when it is your turn.
- A card whose answer Marshal refuses after a delay can be answered again.
- Undoing changed files is asked on the card, with a key to undo and a key to cancel. Without an answer the question ends after 30 seconds and nothing is undone.
- With several windows of a project open, a desktop notice appears once.
- Marshal no longer removes a task's folder while your own conversation is open in it: it asks you to finish or close it first.
- A worker that waits because its provider refused the sign-in is announced while it still runs.
- Waiting for a provider's limit stays on when you stop it and start it again at once.
- A line you type while no engine is installed stays in the message line, and Marshal says why it was not sent.
- **Stop** also ends a review that runs. **Continue** has the work reviewed again.
- In Auto, **Continue** on the Web after a Stop goes on to the review and the delivery.
- A question of the Marshal survives a restart: your answer opens the conversation again if needed and arrives once.
- After a crash, `/continue` takes on the Auto run that was cut off. A build you stopped still says so after a restart.
- A key never answers a card that lies under an open box: the first press shows the card.
- When you refuse a request and give a reason on the terminal Board, the reason reaches Codex, OpenCode and Antigravity with your next message.
- Marshal recognises more forms of a reached limit from Claude, Antigravity and OpenCode, and waits until the time they name.
- An architecture you accept before the plan is written no longer makes Marshal refuse that plan, and a second goal starts at its own requirements.
- When the background Marshal ends in the middle of a command, the window says that it is not known whether it was done.
- Text you type while Marshal is still opening, or while a new conversation opens, is kept.
- A project you moved opens with its conversation; the provider gets the earlier turns with your next message.
- `Page Up`, `Page Down` and the wheel scroll the conversation while you type.
- The provider's own commands and the lists of models, levels and modes work from every message line of the terminal Console.
- A question that waits for you is on the Board's top line, also after a delivery.
- Marshal says why a build failed or ran out of time, also after a restart, and quotes the point in the worker's answer that names the reason.
- On the Web, a card that waits for you is in full view above the message box, on a phone and a laptop too, and the page itself no longer scrolls with the conversation.
- On the Web, a returned task says why it was sent back, and the browser's Back returns to the view you came from.
- Package names with versions and ordinary words such as "key: value" are no longer hidden in a conversation.
- Marshal finds browsers in your own Applications folder and passes over one that may not open local pages.
- A machine without Git is told so, with the command that installs it.
- Messages that wait for a limit go out when the reset has just passed, not a day later.
- One limit asks once, and the chat no longer calls it a provider error.
- When no strong model is available, Marshal says why in plain words.
- After a Stop in the moment a worker starts, **Continue** starts the task again.
- An answer that waits for the Marshal is kept when you open a second window and the background Marshal then stops. An answer that the next Marshal does not take stays saved and goes to the one after it.
- Files and commands you allowed no longer appear as outside changes, and undo never offers to remove them.
- A note you started for Marshal in Auto is still there when you come back.
- In the terminal, `d` on the delivery card opens each task's changes.
- A run you closed no longer says that it waits for you, and a refused final check waits as one card, not two.
- The view of a waiting card names its choices without internal names.
- On the Web, a press on a button is no longer lost when the page redraws it at that moment. In the terminal, `Ctrl+K`, **Continue** works while the chat has the keys.
- **Restart this worker** works as often as you press it. The third time for one task used to end the worker and start none.
- A worker that fails when its automatic retries are used up brings one card that offers a fresh attempt, not two.
- `/status`, `/inspect task`, `/rollback history` and `/stop` answer correctly when an order is built and nothing runs.
- The status line presets on the Web no longer show a hint that covers the preset above, and on a phone the status line keeps the engine's name while a task runs.
- Steps Marshal takes by itself, such as going on after a limit resets or after a restart, or trying a stuck task again, no longer act in your name. The delivery to main and every card stay yours.
- A change of the goal you make on the Web goes on as yours.
- On the Web, the details of a task open also when one of its attempts took a minute or more.
- Marshal no longer crashes when it is closed in the moment after a Manual build was saved. It says that the work is kept.
- `/claude continue --fork-session` and `/claude resume --last --fork-session` work in a copy; before, new messages went into the original conversation.
- A Claude worker whose order or plan names no model starts on the model that Settings shows.
- In Auto, good work is no longer refused at the final check because one of its checks was skipped, for example `go test ./...` in a project where a package has no tests.
- When Marshal was killed in an Auto build before you accepted the architecture, the architecture is offered to you again, and delivery goes on after you accept it.
- "Deliver anyway" delivers, and so does an ordinary Auto delivery, when one of the checks did not run; before, both stopped and said that the project had changed.
- In Auto, a plan that names a model which the engine does not list goes on with one that it lists.
- "Open in browser" on the architecture card opens the review in the Web Console and not on the older Board page.
- In the terminal, A switches Advanced while a card waits for you; pages that would cover the card stay closed and say why.
- In the terminal, s stops or continues an Auto run also while a card waits; going on from a pause still needs Enter.
- In the terminal, file names after @ are offered before a conversation is open.
- `marshal doctor --verbose` lists the settings that you pinned.
- On the Web, a confirmation that expired no longer keeps other messages from being sent; the change can be previewed again.
- On the Web, a sent Auto note no longer comes back as unsent, a message you pull back is in the box again, and running times follow the clock of the computer that runs Marshal.
- In the terminal, the note you type for "Return order-1" goes to the task and not to the Marshal's chat.
- The Console says "Not sent" for a message that the provider refused.
- On the Web, a paused Auto run that needs a new plan shows its requirements card with its button.
- Another engine that goes on with a long conversation is told what is still saved of it, and you are told when older turns were left out.
- An answer to a question card that was refused before it was sent can be given again.
- In Manual, Stop takes back "Wait for the reset": nothing starts by itself after the reset, and the card asks you again.
- In the terminal, a number you type just as a question appears no longer answers it.
- Logs mark a refused merge, a stopped delivery and a refused result as failed.
- When a provider reaches its limit while a plan is being made, Manual keeps the task where it is and asks you; Auto moves it and says so.
- In Auto, the worker model you set in Settings is used also when the approved plan names another one; before, the run stopped.
- Marshal goes on with a conversation also when the last chat ended just after the provider had named it.

### Governed edition

- Governed edition: Claude Code can be the Marshal, and its permission questions come as cards.
- Governed edition: workers are kept away from the tmux server that Marshal was started from.
- Governed edition: a request to use your sign-in now stays open for the 90 seconds it names, and you can answer it wherever it is shown, also while a command runs or the project is still opening.
- Governed edition: a request nobody answered in time leaves the list with a line that says it expired, and the step that asked says the same instead of calling the engine signed out.
- Governed edition: when a running worker meets an expired Claude sign-in, the Board asks you to renew it.
- **Stop** also ends a check that runs. The task then says `check not run: stopped by you`.
- After Marshal ended unexpectedly three times in a row while it started the same task, it no longer starts that task by itself. The Board says so, and **Continue** tries again.
- `/marshal drop` in the governed edition's Manual mode says that a task is removed through an amended plan and names the command, instead of reading the words as a new goal.
- Governed edition: a worker's network request leaves the list when the worker ends, and answering it late no longer says "decided".
- Governed edition on Linux: when Codex cannot start its own sandbox or look up its server inside Marshal's boundary, Marshal says so in one sentence and names what works instead.
- Governed edition on Linux: an engine command that is a Node.js script whose files the boundary does not show, such as a Codex installed with npm in your home folder, is refused with the reason before Marshal asks for your sign-in, instead of "exit code 127".
- Governed edition: Home and the guide no longer mention chat orders or merging before a review, which that edition does not have.
- Governed edition: the question about using a sign-in comes to the front and can be answered in the Console. Marshal does not ask the same question again by itself.
- Governed edition: Claude workers show the model's speed, also in results saved before Marshal was closed.
- Governed edition: workers of Claude Code, OpenCode and Codex get the rules against `sudo` and `doas` too.
- Governed edition: a written plan asks for your approval in the terminal.
- Governed edition: `/marshal continue` is no longer read as a new goal, so a finished run can still be delivered.
- Governed edition: Marshal says why Antigravity cannot be the Marshal and why OpenCode's own sign-in cannot be used, and what to choose.
- Governed edition: leaving Marshal while it asks about a sign-in no longer leaves an empty terminal. The question stays unanswered.
- Governed edition: at the limit of attempts, **Restart this worker** leads to a card that asks you for one more.

### Known limits

- On macOS the default edition was tried with stand-in engines only. The automatic check on a Mac covers the installer's syntax, the terminal and a few internal parts, not a whole run.
- These were tried with stand-in engines only, not with a real provider: another provider taking over the conversation or a build, waiting for a reset, and `/takeover`.
- Marshal recognises secrets by their form. A password with no recognisable form or name beside it stays readable in a worker's saved output.
- Governed edition: on macOS Marshal can open for planning and review only, because its workers need Linux; this was not tried on a Mac. On Linux, Codex and OpenCode cannot complete work inside Marshal's boundary.
- Governed edition: Antigravity can be chosen as the Marshal, but its chat does not start there yet, because Marshal cannot confirm Antigravity inside its boundary. Marshal says so when you choose it.

## 1.0.8

Released 2026-12-22. Safer shutdown and two more masked secret forms.

- Closing Marshal now stops a check that is still running in the background and removes its temporary checkout first, instead of leaving it to write in your repository.
- Marshal now recognises two more secret forms and masks them: `curl -u user:password` and quoted database password assignments.

## 1.0.7

Released 2026-12-22. The installer finishes on macOS.

- The installer now finishes on macOS. In 1.0.6 it stopped after installing the binary, without checking Git and tmux.

## 1.0.6

Claude Code, Codex or Antigravity as the Marshal, a safer installer, and clearer reports from checks, reviews and the Board.

- The installer leaves Git and tmux installation to you. If either is missing, it explains why, prints the command to run and exits with status 1. It never runs sudo.
- Claude Code, Codex or Antigravity can be the Marshal. OpenCode remains available for worker tasks and hand-in reviews.
- On the Board, press Shift+X or Ctrl+X twice with a short pause to stop work. Any other key cancels the confirmation.
- When you name a reviewer in Manual chat, Marshal uses that provider for this review and confirms the choice once. This also works inside a longer order such as “review order-1 with Codex then merge it”, including a saved order that waits for the review.
- After the last Manual merge delivers the work, a final check request explains how to check the delivered commit, also when you ask in plain words in the terminal or the Web chat. A run closed without delivery says that your branch is unchanged instead.
- Home shows when Git needs your name and email before the first build.
- Home and Work on the Web Board count the same tasks: a task waiting for its merge counts as reviewing on both pages, and “sent back” counts tasks rather than return events.
- A chat notice that waited while you typed is dropped once it no longer matches the task, for example a merge instruction after you merged on the Board.
- On Home, the a key still prepares an architecture review again right after a work mode was chosen elsewhere.
- CI can be started by hand on any branch to test both editions.
- A check that exits successfully but reports skipped or no tests (for example a browser test skipped because no browser is installed) reads “not run” in the receipt and reports instead of passed. The merge stays your call.
- The Board redraws with less work while idle.
- Web Settings shows the work mode the run will actually use from the first paint.
- The terminal shows a selectable Web Board link when the browser or clipboard is unavailable. `marshal board` prints a private one-use URL. Marshal masks the key in logs, receipts and reports, including wrapped links.
- When the Board cannot start because an outer sandbox blocks it, the error says so and suggests starting Marshal from a regular terminal.

## 1.0.5

A lighter Marshal, steadier pause and resume, and clearer reasons when work stops, from use of 1.0.4.

- When a Manual build makes no changes and a check fails, both replies keep the worker’s reason for stopping even if an unrelated sentence wraps before “blocked by”.
- When a Manual build makes no changes and a check fails, both replies keep the blocker even when it follows a heading without punctuation in a long report.
- When a Manual build makes no changes and a check fails, both replies keep a standalone explanation such as “Blocked by a missing dependency” even when a long report also mentions an unrelated warning.
- When a Manual build makes no changes and a check fails, both replies keep the worker’s explanation even if the report also says “The parser refused empty input.”
- When a Manual build makes no changes and a check fails, both replies keep the full worker report if it fits. In longer reports, a direct blocker such as “Build blocked” takes priority over an unrelated first-person observation.
- When a Manual build makes no changes and a check fails, the reply now favors the worker’s explanation over an unrelated observation such as “The parser cannot accept empty input.”
- Continue on the Web Board works in a fresh project and records the request in the project audit log.
- After a failed check with no changes, Manual build replies keep the worker’s blocking sentence even when a long report ends with “I cannot build because the required fixture is absent.”
- A mistyped chat order such as `/marshal stop #oops` shows usage and leaves running work alone.
- When a Codex account runs low, Marshal checks whether another account's figures have aged since its last poll before switching.
- If a Manual build changes nothing and its check fails, the reply keeps the worker's reason even after a long report or when a required file is missing.
- The agy chat stays closed when every family has exhausted a limit, even if a shorter window still shows room.
- Finishing an agy worker while all families are spent no longer triggers another limit check before a family resets.
- Direct terminal sessions keep the provider executable separate from chat arguments. Only the configured sandbox can replace it.
- If you pause just before a worker starts, its task can resume on the same commit even after another task merges.
- A tool refusal during a Manual build ordered in chat appears once in Activity. The chat still receives the failure.
- When a fresh agy reading shows room after a provider limit, Marshal can use that model group again. A named model stays bound to its own group.
- In the governed edition, a passing task check no longer lets a Manual merge bypass required review.
- In the governed edition, an escalated task waits for your decision even when the Marshal chat proposes an automatic retry.
- Marshal masks secrets and removes hidden control characters from worker and reviewer errors on the Board, on the Web, in Activity and in chat.
- On Home, pressing `y` on a paused run now asks for confirmation. Press Enter a moment later to continue.
- The planner also requires a strong model unless you choose a specific one. If none is available, the Board explains why and how to continue.
- If both reviewers accept but the final checks refuse a task, the Board and Web show why and send the task back for rework.
- Automatic retries still stop at the fresh-session limit. After a provider or network failure, Marshal shows the exact build command to retry.
- Retrying interrupted work keeps the original checkout, uncommitted files and previous commit available for recovery.
- If a configured model disappears, Marshal names it and the account default that replaces it.
- Marshal warns when your chosen worker or model may be too weak and respects your choice.
- Editing the goal prevents work approved for an earlier revision from being marked complete.
- Withdrawing a final repair now saves its task status with the same checks as other tasks.
- Pressing Enter at the prompt to replace an older control centre now selects Yes.
- In the governed edition, the Ctrl+K actions list `/update` once instead of twice. Deciding from Ctrl+K on an architecture row you selected in the Inbox opens its card, even while the Marshal chat is asking you something.
- Editing a line of the requirements card on the Web Board works again instead of always answering that the card changed.
- A Marshal submission refused for its size shows once in Activity, not twice.
- Without a browser, the architecture card keeps one review link instead of replacing it by itself shortly after the Board starts.
- Allowing a reserved merge now continues the run to merge it, and is refused while the Marshal is busy instead of being kept for later.
- The Web Board explains the `/provider use` command in words instead of showing a raw `<name>` placeholder, and its Marshal model field accepts every model name the settings accept.
- In the default edition, you can move a task stopped at its rework limit to another worker with `/marshal reassign` (Move to …) instead of being refused because the run is paused.
- Stop starts the count of automatic retries again, as Continue does. After you press Stop, a task the Marshal had stopped retrying can be retried automatically again.
- `/marshal stop order-5` works again and stops the work as the Board's Stop does. `/marshal stop 3` still stops chat order 3. Anything else gets one line that names both forms.
- The Board names the Marshal model you configured for a Codex chat, not the model of the provider's newest session, which can be a worker's.
- On the Web Board's Architecture page, when the diagram cannot be drawn but an accepted revision exists, one line points to it again instead of an empty space.
- The Web Board says what the terminal says: the Marshal's model is marked "(default)" when a Codex chat runs on its default model, and Home counts hand-ins that are built and waiting for you and those that failed their check.
- **An open Marshal stays light on your computer.** Marshal no longer adds up the size of the Go build cache every five minutes, which took about a minute of one CPU core each time on a large cache. The Host view measures it when you open it, keeps the figure for six hours, and shows a very large cache as "large, over N GB" instead of counting every file.
- **Codex limits cost less to follow.** Marshal reads only the new lines of Codex's session logs, and skips a log that has not changed. The Codex account in use is followed as before. Your other Codex accounts are read every 12 minutes and no longer start `codex app-server` on their own. When the account in use runs low, Marshal refreshes the other accounts whose figures are old, so it can still switch to one with room. Accounts known to be used up until their reset are not asked. Pressing refresh on the Web Board still refreshes every account.
- **Antigravity (agy) limits are checked less often.** Marshal normally waits at least 12 minutes between usage reads. After an agy worker finishes, the next poll can refresh usage if the last read was at least two minutes ago. The model list keeps its separate 12-minute interval. It does not ask while agy is turned off for the project. When every agy model group is used up, it waits until the first one resets.
- **An open Web Board costs almost nothing while nothing changes.** It sends the Board again only when something on it changes, instead of about once a second; the computer's CPU, memory, disk and temperature figures come on their own, at most every 5 s. The page shows the same as before.
- A rebuild you order is refused with the reason and leaves the run as it was when its worker's provider is at its limit or has no model it can run now: the earlier hand-in can still be merged, and the run is no longer paused.
- In Manual, an architecture mismatch a reviewer reports is again kept out of the chat's review reply; it is recorded as Manual drift on the Web Board.
- On the classic screen (`/view classic`), `/quit` shows the quit question in the footer, as on the Board; before, the question was open but not shown.
- `/effort` and `/model` say when a provider cannot list its models (missing or not answering), instead of "your project data isn't loaded".
- When Marshal cannot verify the worker a drafted plan names, the refusal again names the `/harness verify` command that retries, instead of only the provider's error.
- Routing tasks around a provider ends with "choose Ctrl+K Continue or use the Web Continue button" instead of "continue to continue."
- On a narrow terminal (60 columns) the paused card's Decide pane shows what its keys are bound to on one line again, instead of cutting it off.
- When a worker is refused a tool after a long report, the build failure still quotes the worker's own reason instead of the start of the report.
- When no provider can plan yet, the launch screen that says so is decided while the opening screen still shows, so it no longer appears over Home a few seconds later and takes the keys you were typing.
- In `Ctrl+K`, typing "retry", the example the list itself suggests, finds the step under From you again (`y`), as it did before 0.9.4.
- When a second reviewer fails in Manual, its error is shown with secrets masked and hidden text-direction characters removed.
- On a terminal without Unicode, Home no longer cuts words off the From-you line where it says Enter.
- On a paused card you opened, `y` alone no longer runs the card's action: press `y`, then Enter a moment later, as the card says.
- A Manual merge delivered without a final check names the branch the work is on again, and says so when your checkout is on another branch or on none.
- When a Manual build's work is sent back, the reply again gives the full reason (such as naming the file in the order's files), where the worker's commit, branch and worktree are kept, and how to widen the task.
- Searching `Ctrl+K` for "say" lists "say to the Marshal" first again.
- A build refused because its provider is not checked yet says which provider and how to check it, also when the refusal comes from the control centre, instead of a generic "didn't work" line.
- `/marshal resume` and `/marshal pause` followed by extra words show their usage instead of running.
- An old limit reading of 0% no longer keeps a provider from planning: like the picker, only a current reading blocks it.
- If you removed the folder where a stopped Manual build kept its unfinished work, building the task again starts afresh from the run's current work instead of stopping.
- When the provider you gave a task cannot start because none of its models can be used, the refusal says so instead of claiming it has no limit left.
- The agy Marshal chat does not start while every agy model family is at its limit, and says why.
- When a build hands in no changes and its check fails, the reply also quotes the worker's own reason for stopping, as a refused build does.
- When Marshal cannot record a Manual build's hand-in, the reply names the cause (for example a Git lock or a missing Git identity), as the pause card does, instead of only saying it could not record it.
- A task the plan puts on a named agy model whose model group has no limit left is moved to another provider; it is no longer judged on the room of another agy model the plan did not name.
- Typing `/marshal approve` while an imported plan waits for your confirmation keeps that card's words about delivery.
- After you stop a run while one of its parallel tasks has not started its turn, Continue starts that task even when another task was merged meanwhile, instead of stopping with "lane admission found a mismatch".

## 1.0.4

When a provider refuses a worker's tool, Marshal now says what was refused and how to allow it, from use of 1.0.3.

- **A refused tool is named, with the line that allows it.** A worker that is refused a tool and stops without changes no longer fails with only "stopped without changes". The build failure names the tool, what it tried and the setting that allows it, for example:

  ```text
  order-12 build failed: agy was not allowed to read ~/work/acme-specs/rules.txt (read_file), so it stopped without changes. To allow it: /marshal settings worker-read-dirs ~/work/acme-specs, then /marshal build order-12.
  ```

  It shows on the Board, the Web Board and in the task's note. Marshal collects every refusal from Antigravity (agy) workers (reading, writing, listing folders, commands and MCP tools) and from Claude Code workers (Read, Edit, Write, WebFetch, Bash and the rest). For a tool no setting can allow, the line says so. In the governed edition, Marshal runs the checks at hand-in.
- **A check the worker was not allowed to run is named.** If a worker handed in changes but was refused its check, the task's note says which check. Marshal's own check result still decides whether the check passed.
- **Troubleshooting has a new section,** "A worker was not allowed to …", with what to check before you copy a suggested setting.

## 1.0.3

Worker permissions you can extend, and clearer check failures, from use of 1.0.2.

- **Workers can read named folders and run named commands.** Two new settings let Claude Code and Antigravity (agy) workers read folders outside the task's worktree and run extra commands, in Auto and Manual. They apply to the next build, also in a run that is already open. Set them on either Board under Settings, or in chat:

  ```text
  /marshal settings worker-read-dirs ~/work/acme-specs
  /marshal settings worker-allow-commands php, node, npx
  ```

  Separate entries with commas. Folders are read only. Marshal refuses the home folder itself, the filesystem root, SSH and provider sign-in folders and Marshal's own state, and says why on the Board. Leave the value empty to clear it. Grant only programs you trust, because a granted command can run project code. Codex, OpenCode and the governed edition are unchanged. See "What workers may run and read" in the provider docs.
- **Your own Antigravity and Claude Code rules are kept.** Marshal merges its rules for an agy worker with the allows and denies in your `~/.gemini/antigravity-cli/settings.json`, and denies win. It does not change that file. For a Claude Code worker, the rules in the project's `.claude/settings.json` and `.claude/settings.local.json` now follow the task into its worktree.
- **A compound check runs as one command.** For a check such as `cd tools && node check.mjs`, the worker gets a single script command it is allowed to run, instead of being refused part of the chain.
- **"What failed" names the real error.** When a check fails, the Board and the merge refusal show the line that matters, such as `Error: Cannot find module 'is-number'` or a "command not found" line, instead of a stray `}` or a banner. A missing module or command also tells you that checks run in a clean checkout.
- **Installed dependencies are reused when the lockfile matches.** A check runs in a clean checkout of the hand-in. If the task's worktree or your main checkout already has `node_modules` (for npm, pnpm, yarn or bun) or `vendor` (for Composer) installed, with a byte-identical lockfile beside it, and Git ignores that folder, Marshal clones it into the check's checkout. The clone uses copy-on-write, so the original is never changed. A `[marshal] reused …` line in the check output says which folder was used. Marshal never installs dependencies for you. Add `npm ci` or the like to the check when the lockfile changed. See "Where checks run" in Getting started.

## 1.0.2

Fixes for the architecture page, from use of 1.0.0.

- **A comment on a selected area reaches the Marshal.** On the architecture review page, a Comment or a Change request about a selected area, part or connection is delivered to the Marshal chat with the names of what you selected; the chat's answer is shown on the page and the Board counts the request until it is answered. The "oversized entries" refusal on a project of a few hundred files is gone. A failed request keeps the text and the type you chose, and Retry sends them again. The form shows the 5000-character limit with a live count, and its hints appear only when you press Submit.
- **Accept stays accepted.** A comment sent after pressing Accept no longer turns the architecture back to waiting for your Accept.
- **"Draft the architecture" shows what it is doing.** Asked in the Manual chat, the draft shows on the Board with its elapsed time, and a failed draft says why and what to do next. A fresh project no longer shows a proposed revision or an Accept request before you asked for an architecture, and Accept is offered only when the review can be opened.
- **A chat that has ended is restarted or reported** on the Board instead of leaving a dead pane.

## 1.0.1

A fix for the load an open Marshal puts on the machine.

- **An idle Marshal uses almost no CPU.** A Marshal that is open and waiting no longer re-collects everything and repaints on timers. The Board is redrawn only when what it shows has changed, git and tmux are no longer started every second (one tmux connection is kept instead), provider session folders are read when they change, and the clock ticks without triggering collection. In a small finished project the idle Board went from several percent of a CPU core, with about 56 helper processes a minute, to about 1.4% and 7 a minute. While a build or a review is running the Board stays as fresh as before.

For about two minutes after start Marshal is still busy while it reads the project and the providers' session history.

## 1.0.0

Marshal 1.0.0 is the first stable release. It is the code of 0.9.16, which ran clean in Auto and Manual on macOS and Linux and upgraded a run started in 0.9.2.

- **Stable.** One goal goes from requirements through architecture, parallel build, independent review and a final check to delivery on your branch, in Auto or in Manual, on macOS and Linux.
- **Upgrades keep your work.** Projects, settings, memory and a run started in an older version continue after the upgrade, including a run closed in 0.9.2 while the architecture waited for Accept or while a task was building.
- **You can report a problem from inside Marshal.** The Web Board form, `marshal report --send` and `/report` show exactly what would be sent, remove secrets and paths, and send only when you say so.

Nothing changes for a project that already runs 0.9.16.

## 0.9.16

Report a problem from inside Marshal, and a 0.9.2 run closed mid-build delivers after the upgrade.

- **Report a problem from inside Marshal.** In the Web Board, Settings → Report a problem is now a form: a summary, a Details field you can paste a log into, an optional contact, "Attach the generated report" and "This is a security problem". Preview shows the exact text that would leave your computer and how many secrets, paths and names were removed; Submit sends exactly that, once, and shows the report id with `Sent`, `The server refused: …` or `Saved on this computer, not sent` and the file. A report saved while offline is offered once at the next start. Nothing is sent without your click, and this is separate from telemetry and from automatic crash reports.
- **The same from the terminal.** `marshal report --send` shows the same preview, asks before sending and prints the same result; it works when the TUI cannot start. In the Board, `/report`, the action palette and `r` on a pause or error card open the form.
- **Secrets are removed, your words stay.** A key, token or password in pasted text becomes `[REDACTED]` and the rest of the line is kept; home paths are shortened. Credentials in an `Authorization` header are removed whatever the scheme or length. Every report gets its own id.
- **A run started in 0.9.2 and closed while a task was building delivers after the upgrade.** The final check no longer refuses delivery because an architecture drafted by the old version described Marshal's former sandbox, a fix task created by the final check can start, and a run already stopped by such a refusal recovers when you open it: the check runs again and the run goes on to Deliver.

## 0.9.15

Fixes for upgrades from 0.9.2 and for the problem report.

- **A run started in 0.9.2 finishes after the upgrade.** When the old version was closed while the architecture waited for Accept, the new one now shows the review with a working Accept in the Web Board, and the a key opens it. A run closed while tasks were building no longer circles through pauses: one y continues the task that left work behind, and the run delivers.
- **The problem report shows real provider data.** `marshal report` prints the version and sign-in state Marshal already knows for each provider instead of "version unknown, login unknown".
- **An ordinary quit is not a failure.** Quitting, detaching or restarting the control centre no longer adds a failure row to the report, and a TUI exit that is a failure keeps a short class of its cause, so different causes get different signatures. Raw error text is never stored.
- **A crash report that could not be delivered is shown once** in Web Settings and in `marshal report`, instead of vanishing.

## 0.9.14

Fixes from the 0.9.13 trials on Mac and Linux.

- **A paused run resumes in one step.** When a run waits for you, From you shows the most urgent thing first: a pause and its reason, an open question, requirements to confirm, and only then the architecture. y, Ctrl+K Continue and the Web Board's Continue each act on exactly the card you see.
- **Docs and test tasks follow the code they describe.** The plan makes a README or test task depend on the task whose change it documents, a rebuild starts from the run's current head, and a return caused only by a change another task delivers does not use up the task's rework allowance.
- **A broken plan check is fixed in the plan.** Marshal runs each task check once before publishing the plan and rejects shell, launch and Python errors. When a reviewer finds that the check itself is wrong, the plan is corrected for your approval, the hand-in is checked again, and the task's rework allowance is not used.
- **One chat order carries several steps to the end.** "Review A and B, then merge both, then build C" waits for each review verdict, merges the accepted tasks in order, reports the returned ones, and starts the build. This works the same in Claude, Codex, agy and opencode chats, and in a run upgraded from an older version. An order is taken only when Marshal can read your whole input.
- **A passing check is enough evidence.** When the check Marshal runs on a hand-in passes, a task is no longer returned only because the worker did not run that check itself.
- **A review returns work only against the task's own criteria.** A reviewer may return a task for a failed criterion, a failed check, a confirmed requirement it quotes, or a defect that makes the change unsafe. Any other finding is shown to you as a note on the accept and does not use up the task's rework allowance.
- **Accept the architecture from the Web Board.** The From you card leads straight to an Accept revision button under Architecture; if something blocks it, the reason is shown next to the disabled button.
- **"Review X, then merge it" runs to the end** in every form the Board suggests, including pronouns such as "it", "both" and "them".
- **A merge you name in chat is your merge.** In Manual, any chat message that names "merge <task>" carries your authority for exactly that merge, wherever it stands in the message and whichever provider runs the chat: "Merge T1, then build T2 and T3", "Explain the changes and merge a", "Merge a and b". A merge you did not name is still refused, and the refusal says what to type.
- **A new Codex home reaches a running control centre.** If you start Marshal with a different `CODEX_HOME` while the control centre is running, Marshal asks whether to restart it with the new home.
- **Quit leaves nothing behind.** After q and Quit, no Marshal, chat or helper process of that project keeps running, on Mac and Linux.
- **The chat uses the Codex home you started Marshal with.** When `CODEX_HOME` is set, the chat, builds and reviews use that account, and the limits bar shows it.
- **A plan may check with a test that fails first.** The check Marshal runs before publishing a plan accepts a check that fails because the task has not made its change yet: a test file the task creates, an exception from the code under test, a failing test. It still refuses a check that cannot start at all (shell syntax error, command not found), and names the line of your command.
- **A plan check fix after a review never deadlocks.** When a review asks for a corrected task check and you press Tell the planner, the corrected check is admitted in one step, the task stops showing as reviewing once its verdict is recorded, and in Auto the task is checked again. A fix that changes anything other than checks is refused and names the field.
- **A final check refusal is repaired inside the same Auto run.** When the final check withholds delivery and names what it does not accept, Auto adds one "Final check fix" task with those points, builds, reviews and merges it, and runs the final check again, at most twice. After that From you shows what is still refused and offers Deliver anyway or Stop. In Manual, say "Fix the final check points".
- **The architecture review opens for a big project.** A proposal with dozens of parts and hundreds of links opens in the Web Board and can be accepted. If the review cannot be built, the Architecture section says why next to the Accept button instead of staying on Loading.
- **The final check fix may change the files the refusal names.** The fix task's scope covers the files and components the final check points at, so a defect in a file the first tasks did not list can be repaired in the same run.
- **y closes a merged Manual run even when the chat is busy.** The Board keys for build, merge and close run the Marshal function directly. A provider dialog in the chat (for example a rate limit question) is shown as a From you line.
- **The final check always runs, whatever the size of the change.** When its material is too large, Marshal sends the changed parts and an outline of the rest, or checks the run in groups, instead of pausing with "too large".
- **The final check no longer pauses around midnight.** The check looked for its proof under the UTC day while Codex filed it under the local day, so for some hours each night a finished run paused with "the final check could not be tied to the project's accepted design". Both now use the same day.
- **After an upgrade a role repairs old provider checks itself.** A project opened by an older Marshal could wait with "No strong model for builder" although a strong model was signed in. The role now re-checks the providers before it waits, and a pause names every provider with its reason.

## 0.9.13

A fix for 0.9.12: please upgrade.

- **No empty environment values.** 0.9.12 started providers with some directory variables set to an empty value. Claude Code's updater could then write into your project folder and break the `claude` command in `~/.local/bin`. Marshal now leaves such a variable unset when it is not set in your own environment. If `claude` stopped working after 0.9.12, reinstall Claude Code or point `~/.local/bin/claude` back to its version under `~/.local/share/claude/versions/`, and remove any `claude/` folder 0.9.12 left in your project.
- **The independent reviewer is a strong model.** When Marshal picks a reviewer or builder itself, it never uses a free, flash or mini model; if only weak models are available, it says so on the Board.

## 0.9.12

The right account and model, and one chat order for several steps.

- **Workers use the Codex home Marshal uses.** Workers, reviewers, final checks and limit readers now get the Codex home (and HOME and Claude config) of the Marshal you started, even inside a tmux server started earlier without them; the header names the home really in use.
- **The tasks step picks a valid worker model.** Task drafts only use models the provider offers; when no planner or worker was chosen, Marshal picks a signed-in one and says which, and corrects an unsupported model itself.
- **One chat order merges several tasks.** "Merge a and b, then build c" runs each step in order with the usual checks; a refused step names the task and why, and the steps that do not depend on it still run.

## 0.9.11

Every review you ask for runs, and your Web answers are never lost.

- **Several review requests all run.** Ask for reviews of several tasks one after another and each one runs or waits its turn, then records its verdict; a review that cannot run says why on both Boards and in the task report, and that notice clears once a later review passes.
- **Your Web answer to a Marshal question is recorded.** Clicking an answer while the Marshal chat is busy saves it, the card shows it is waiting, and it is delivered once, to its own question, when the chat is free, even if a newer question arrived meanwhile. When the run is ready to deliver, the Deliver card comes first.

## 0.9.10

Refusals you can see everywhere, and a few quieter questions.

- **Refusals reach both Boards.** A refused or failed command shows its reason on the terminal Board and the Web Board, including failed limit refreshes, stale Web buttons and a terminal attached to another Board; a failed delivery between them is retried until it arrives.
- **Merge from the chat in Manual.** Your plain chat order to merge a named task merges it again.
- **A returned review shows the reason that returned it.** When the independent reviewer returns a task the first reviewer accepted, the notice and both Boards show the returning reviewer's reasons, and every return posts its notice.
- **No deadline question for small goals.** The requirements step asks about a deadline only when your goal mentions timing or your answers need it.

## 0.9.9

Auto finishes when a task has nothing to change, and you can drop or re-plan a task without losing work.

- **A task with nothing to change is not a failure.** The planner no longer makes tasks that change no code; checks of the existing code belong in the plan or the final check. When a worker hands in no changes and says why, the review judges that claim against the criteria and can accept it. A paused run names the right edition and offers to drop the task.
- **Drop a task in Auto too.** Your drop order from the chat, the Board task card or the Web works in Auto as in Manual: the work stays on its branch and the task no longer blocks merges or delivery.
- **An amended plan keeps the merged work.** Resuming a paused run with an amended plan keeps the run and its merged tasks and builds only the changed or new tasks. Removals wait for your approval. The paused card offers the action that resumes.
- **A task in a re-planned run can start.** A re-planned run's task gets its own lane checked against the approved base, and a refused start names the conflicting paths and scopes.
- **A refused Board command is shown.** A Board command that is refused or fails shows its reason on the Board instead of disappearing.

## 0.9.8

Nothing waits in silence, and the first launch is safe.

- **A waiting review says why.** When a review cannot start, for example because its provider is at its limit, Home and the task card on both Boards show the task, the review provider and why it waits, with the limit reset time when known. Choose another enabled provider with room and request the review again, or merge on your own checks when the task permits it.
- **The first launch cannot be answered by typing.** While the provider starts in the terminal chat, keys typed early are held back, so they can no longer pick an answer such as "No, exit" in a folder-trust prompt. A startup question the provider then asks takes your fresh answer, and messages wait until the chat is ready.
- **The Deliver card matches the header.** While the final check runs, both Boards show FINAL CHECK and keep the Deliver card hidden; the card appears with READY TO DELIVER.

## 0.9.7

Clearer answers from the Board, and agy limits read right.

- **y then Enter does what the card says.** On a paused card, `y` then Enter runs the card's own action, such as retrying the task; it no longer answers that there is no stopped work to continue.
- **agy limits per model group.** Antigravity reports its Gemini models and its Claude and GPT models as separate quotas. Marshal now reads each group, so agy is not shown "at its limit" while one group still has room.
- **A refused merge says so.** When a merge you ordered is refused (a conflict or an outdated base), the Board and Activity say the merge was refused and why, instead of calling it a returned review.
- **You can merge a checked hand-in the review returned.** When a hand-in passed its task check, **From you** still offers your merge after a review returns it, and shows the review's warning and first reason. Merge it from either chat, with `y` then Enter, `/marshal merge <task>`, or the task's merge action on the Web.
- **Full screen can always be left.** On the Web Architecture page the Exit full screen button stays visible in full screen, and `Esc` or `f` leaves it.

## 0.9.6

Less waiting, built by Marshal itself.

- **Choose who reviews.** A new `review-provider` setting (`any`, `codex`, `claude`, `opencode` or `agy`; on the Web Settings page and `/marshal settings review-provider`) picks the provider for reviews. `any` uses a provider with room; a provider you switched off is never used.
- **A carried rebuild finishes its merge.** When a rebuild carries earlier work onto a newer base and Git stops on a conflict, the worker is told which files conflict and to resolve and stage them; files with no conflict markers left are staged for it, and a retry hands in without you staging anything.
- **Evidence is redacted, not erased.** A worker's stored evidence keeps its text; only the secret parts are masked.
- **Board commands never wait in silence.** A merge, retry, build or review typed while another step runs is either run at once or shown as waiting for that step, and run after it; it is never dropped.
- **Retry says what to do.** `/marshal retry` on a task the review sent back now says it was returned and names `/marshal build order-N`.

## 0.9.5

Fixes from a fresh Mac trial of 0.9.4, built by Marshal itself.

- **The worker's effort is recorded.** Each worker's start effort (for example `medium`) is kept with its provider record and reaches the final check, so a goal that names an effort no longer holds delivery for want of proof. The task card shows it.
- **Continue works on the paused card.** On the terminal, `y` then `Enter` continues or retries a paused run; `Enter` no longer slips into the chat. Every hint and every Marshal sentence names the key that really works: `y`, `Ctrl+K` **Continue**, or the Web **Continue** button.
- **The Web Continue button does something.** When the final check pauses the run, **Continue** on the Web reruns the check just as `Ctrl+K` **Continue** does, or shows why it cannot. Each click is recorded.
- **A paused check is not undone by its own run.** The final check no longer stops with "the project changed" when only the Marshal's own goal revision changed.
- **Limits: the weekly reading survives.** A Codex account whose 5-hour window has passed keeps its real weekly reading on the Web header, Readiness and routing.
- **Decisions have number keys.** A Marshal question shows its choices as `1`, `2`, `3`, with no internal ids.
- **The Marshal asks you, never itself.** The Marshal cannot approve or resume on your behalf; when you type `decide` or `approve it` in the chat, it names the key or Web button that answers the waiting card.
- **Notes are saved during a hand-in check too.** A note, rebuild or new task sent while a worker's hand-in is checked is saved and applied after, like during a review or merge.
- **A reviewer can always read the hand-in.** Long hand-in claims are paged to the reviewer instead of left out, and a worker's claims are capped with a clear request to trim.

## 0.9.4

Built by Marshal itself: less waiting, and limits you can trust.

- **Your notes are never refused.** A note, a rebuild or a new task you send while a review, merge or check runs is saved at once and applied in order when that command finishes; the reply says so. Saved orders survive a restart and never merge, deliver or accept anything by themselves.
- **Limits tell the truth.** Each limit window is read on its own: a 5-hour window that has passed reads 100% left, but the weekly window keeps its real reading. The terminal, the Web and the routing all read the same numbers, and a Codex home without room hands work to another listed home that has room.
- **A rebuild carries the work.** When you send a task back or order it built again, the new attempt starts from its last hand-in on top of the current work, not from an empty copy.
- **Interrupted work retries once.** A task cut off by a worker crash, a lost session or the machine sleeping is retried once in a fresh session without asking, with one Activity line. An escalated task is never retried.
- **A stalled task recovers.** A stalled task that was returned or reassigned is retried once without asking, and Now shows what it waits for; when the retry is used up, you are asked as before.
- **One screen, few keys.** On the first terminal screen only the Home keys act; every other view, overlay and inspector is in `Ctrl+K`, and `/help` lists them.

## 0.9.3

Built by Marshal itself: fewer controls, and the work moves without waiting on you.

- **No budget.** Marshal has no budget any more: `/budget`, the token, money and wall-time goal limits, the 8-hour goal pause, the budget settings and the "spent / limit" lines are gone, in the terminal and on the Web. Old projects open as before; a stored limit is ignored. Your providers' own 5-hour and weekly limits are still respected.
- **A calmer Home.** The terminal Home shows the header with your 5-hour and weekly limits, Now, From you and one key line: `⏎ chat · w web · s say · ^X stop · q quit`, with the rest under `^K more`. `^X` shows only while work runs and still asks twice.
- **A merge refuses only on a real conflict.** When another task changed the same file, Marshal merges three-way instead of sending the work back as stale. It refuses only on a real Git conflict, naming the files, or when the merged result does not build in both editions.
- **Providers check themselves when used.** Home and the Web no longer ask you to check a provider. The first time a plan uses one, Marshal checks it once and writes one Activity line; a failed check stops only that task and asks you. A provider in its limit window is never called.
- **One card for the plan and for a crash.** Accepting the plan and answering "the run stopped unexpectedly" are From-you cards, the same on the terminal and the Web.
- **Manual is the chat on the Web too.** The Manual button row left the Web Home; the chat box does what the buttons did, and its hint shows two example sentences.
- **Fewer settings to look at.** Locked settings show as locked, the low-level rows are under Advanced, and the switches that weaken a check are Owner only. The model and its effort are one choice in `/model`.

## 0.9.2

Built by Marshal itself from the feature audit: fewer controls for you, and the rest done by Marshal in the background. Each of your decisions is one step.

- **One question at a time.** Everything that waits for you is one From-you card, the same on the terminal and the Web Board: Enter or `y` answers yes, `n` answers no, and the next card follows. Delivery to your branch is a button on the Web too, and Accept says what happens next.
- **One Stop, one Continue.** `Ctrl+X` twice on the terminal Board, or **Stop** on the Web Board, stops the work and keeps the worktrees, branches and hand-ins. Type `continue` or press **Continue** to pick it up. `q` only leaves.
- **The architecture is accepted on the Web.** The terminal card opens **Architecture** in the Web Board with `o` or Enter; over SSH, forward the port in the link shown on the card.
- **A first run without a quiz.** One screen shows each provider's sign-in state, the telemetry question and Auto or Manual. Marshal picks the planner itself from the signed-in providers (Claude Opus first, then Codex), and it no longer scans earlier sessions at launch.
- **Say it in the chat.** In Manual, sentences such as "plan it", "make the tasks" or "build order-12" do what the Manual buttons did, in the Web chat and in the terminal. `/goal`, `/help` and `/status` are one command each, and requirements are confirmed with "confirm all".
- **Limits that only tighten.** The Marshal may tighten a limit but never loosen one; a loosening becomes your card. A stuck check stops after 30 minutes, and a goal pauses and asks after 8 hours instead of running on.
- **Out of limit, back to work.** When a provider runs out of limit, Marshal moves the task to another provider you left on that has known room, or waits for the reset, and writes one Activity line. It never goes past a limit and never uses a provider you switched off.
- **Credentials stay closed.** Marshal never reads `~/.ssh`, `~/.aws`, `~/.gnupg`, cloud and container credentials or provider sign-in files by itself; a read becomes your card, and no answer means no.
- **Quiet by default.** A bell when something needs you or is done, "update available" as one line, `marshal doctor` shows only what fails, and the thermal cap applies itself.
- **Fewer commands.** `/mode`, `/ultra`, `/optimization` and the low-level reports are gone. The diff is one key, `d`. Memory lives in the Memory tab, notifications in Settings, and Settings is one page on the Web and one command, `/marshal settings`; the theme moved to **Settings → Advanced**.

## 0.9.1

Built by Marshal itself: the first safety fixes from the feature audit, which keeps the owner's few decisions in the owner's hands and makes each of them one step.

- **Delivery in Auto is one owner step.** An Auto run no longer moves your branch by itself. When the work is reviewed and the final check passes, one card asks "Deliver to `<branch>`" and shows what changed, whether it was reviewed, that the final check passed, and the branch tip you can go back to. Enter or `y` delivers; nothing else does.
- **A Deny holds.** When you deny a credential, it stays denied until you allow it again; a timeout or Escape still denies only that one request. Each automatic credential use writes one quiet Activity line, and "stop using the codex credential" in the chat stops it.
- **Nothing leaves the machine before you answer.** The installer no longer registers the installation. Telemetry is opt-in: Marshal registers once, after you answer Yes to "Enable anonymous telemetry?" at setup. No, Enter or no answer sends nothing. `MARSHAL_CLOUD_ENDPOINT=off` still saves an opt-out at install time.

## 0.9.0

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

## 0.8.17

Built by Marshal itself from the fifteenth and sixteenth first-user trials on the Mac.

- **Nothing cut on a smaller screen.** At 160 columns and below, the Board wraps a line onto more rows instead of cutting it; when it must cut, the prose gives way and the commands and the failure reason stay whole. The answer box no longer leaves pieces of the labels beside it.
- **The failing line has its place.** A failed Node or Python check shows the assertion with the test file and line, for example `AssertionError: 2 != 3 (test_wc.py:23)`, and a task you send back with a note from the chat is built again at once.
- **Owner words everywhere.** Next steps name where you gave the command, internal words such as `stale_base` and full run ids are gone from the Board and the Web Board, the home row shows each task's title, and the merge question reads "Merge order-4? Wait a moment, then ⏎ merges · any other key cancels".

## 0.8.16

Built by Marshal itself from the fourteenth and fifteenth first-user trials on the Mac.

- **The Marshal knows the task states without asking.** With a Claude planner, every message you send carries the current task states, read from a small file the running Marshal keeps up to date, so the Marshal no longer answers from memory that a merged task is still waiting.
- **Every line reads right.** Next steps name where you gave the command, a task's title changes only when the Marshal changes what the task does (never because of a note or a send-back reason), earlier runs show short distinct ids, worker notes show no raw markdown, and the quit question sits in the footer where you look.

## 0.8.15

Built by Marshal itself from the thirteenth and fourteenth first-user trials on the Mac.

- **The failing line, in Node too.** A failed check shows the assertion or error line (for example `AssertionError: 0 != 99` or `Expected values to be strictly equal: 1 !== 2`), never a runtime banner such as `Node.js v26.5.0`; temporary checkout paths are shown as the task's own paths.
- **One story of the session.** The Marshal names Marshal's own way after a conflict (`/marshal build order-N` once the other task is merged), and it is told when a merge was refused and why. The Board's home line counts the orders merged in this session, and the Run view names earlier runs by their tasks.
- **The owner's screen shows the owner's words:** instructions meant for the Marshal are no longer shown in Activity, and the planner picker reads the same limits as the top bar and keeps your planner choice.

## 0.8.14

Built by Marshal itself from the eleventh to thirteenth first-user trials on the Mac.

- **The row says who works on it.** Each task row and Web Board card shows the worker's CLI, model and effort, for example "by claude sonnet medium"; when you named none, it shows the one the build actually launched.
- **The line above the chat keeps the facts.** When space is short Marshal drops the advice first and keeps the task, the outcome and the reason line. It says "your check passed" everywhere, names where a command came from (the chat, the Board or the Web Board), and the status bar no longer shows "Stale" before its first read.
- **When the Marshal cannot start, Marshal says so.** The Board explains why and what to do, an order typed with `s` is kept and marked "Not sent" instead of disappearing, and quitting no longer prints a stray recovery line.

## 0.8.13

Built by Marshal itself from a tenth first-user trial on the Mac.

- **The reason is the failing line.** A failed check now shows the line that failed, for example `calc_test.go:7: Add(2, 3) = -1, want 5`, never a summary line such as `ok example.com/app 0.4s`. The line above the chat carries the verdict for built tasks too, and after a merge Marshal says "Its check passed again at merge."
- **`/marshal` works however fast you type.** A `/marshal …` line typed in the chat and sent with an immediate Enter is caught by Marshal; any other Enter goes straight to the chat CLI as before. The keys Marshal adds are removed when the chat closes or Marshal quits. The Marshal gets the tasks' current states with each of its tool replies, so it no longer guesses whether a task was merged.
- **Small words:** a failed task reads "failed its check · your call"; a drop says only what happened; Esc closes a Board answer even when keys go to the chat, and otherwise still reaches the chat CLI; long answers wrap inside their box.

## 0.8.12

Built by Marshal itself from a ninth first-user trial on the Mac.

- **One verdict per check.** Marshal's own run of a task's check is the verdict, and the line above the chat, the task row, the inbox, the merge answer and the Web Board say the same. If the worker could not run the check itself, that is shown only as a note. A check that is not a command reads the same at hand-in and at merge, and is not offered for merge.
- **The reason you can act on, where you are.** A failed Python check shows its last traceback line (for example the `AssertionError`) instead of "Traceback (most recent call last):". A merge refused on the Board also shows one line above the chat, and the Board answer closes with Esc or F11. The Marshal is told which tasks are merged, delivered or dropped. "Set up Marshal here?" takes a single y; the telemetry question still waits for Enter.
- **Merging never freezes the screen.** A merge runs its check in the background; Shift+X stops it. Check time limits agree at hand-in, at merge and after an edited check. Every task built together is named above the chat, with its check outcome.

## 0.8.11

Built by Marshal itself from an eighth first-user trial on the Mac, on a Python project.

- **Marshal says whether your check ran.** When a task is handed in, Marshal reads the result of the task's check and every place that shows the task (the line above the chat, the task row, the inbox and the Web Board card) says the same: "your check passed", "check failed: …" or "check not run: …". A task whose check failed is not offered for merge, and you are told how to go on (build it again, change the check, or drop it); `/marshal merge` still runs the check again and refuses if it fails. A command that does not exist reads "'<word>' is not a command"; a timeout or output over the limit is named as such, never as a failure.
- **A check is a command.** The Marshal writes a task's check as one shell command line, so it can be run; the docs explain what each outcome means.
- **The words match:** tasks built together are named one by one above the chat; merged tasks are counted, not runs; Claude's folder-trust question is named for what it is.

## 0.8.10

Built by Marshal itself from a seventh first-user trial on the Mac, on a Python project.

- **Checks that run the code, in any language.** When the Marshal writes a task's check it runs the code the project's own way (Python `python3 -B …`, Node `node --check` or your `npm test`), not just a text search. A check that only looks at text gets a plain hint on the task card, in the terminal and on the Web Board. Your own checks are never refused and never get the hint.
- **Safer worker permissions.** A task's check is allowed for its worker only as that exact command; a check with wildcards or shell joins (`*`, `;`, `&&`, `|`, `$(`) is not added to the worker's allow list at all. Workers and the planner chat run with `PYTHONDONTWRITEBYTECODE=1`, so no `__pycache__` is left in your tree.
- **Every result line is seen:** tasks built together share one line above the chat, and the command is never cut; a real permission or question dialog always counts in the inbox, while Claude's own folder-trust question does not; Activity shows the latest time; "N built · waiting for you"; "Work mode set to" clears after a few seconds; a failed limit read says which limit.

## 0.8.9

Built by Marshal itself from a sixth first-user trial on the Mac.

- **The chat shows results.** When a task you ordered in the chat is built or merged, one line appears in Marshal's strip above the chat, and it clears when it is no longer true. Marshal never types into your chat; the Marshal tells you where to look. A merge that waits for the run's other tasks says so ("it reaches your branch when the run's last task is merged").
- **A task that does not compile never reads as built or green.** No "built, merge it" line, an owner check that passes on code that does not compile says so, and the task card shows Marshal's own compile check as its own line only when Marshal really built that commit (never on a project Marshal does not build).
- **Dropping a task is not cancelling a run:** "order-N dropped · nothing delivered"; chat commands are no longer described as "on the Board"; no "inbox 1" on a fresh start; Claude's folder-trust question is named for what it is; "Who plans?" goes away once you have chosen.

## 0.8.8

v0.8.7 was tagged but never released: a release check stopped it on new Go standard-library vulnerabilities. Everything planned for v0.8.7 ships in v0.8.8.

- Built with Go 1.26.12, which fixes standard-library `net/http` vulnerabilities (GO-2026-7049, GO-2026-7051, GO-2026-7052).

## 0.8.7

Built by Marshal itself from a fifth first-user trial on the Mac.

- **An edited check runs.** When you change the check of a built task (`/marshal edit order-N check …`), Marshal runs your check on the task's result before offering the merge and shows the outcome. Your check replaces the old one. It runs with a time limit and without blocking other commands, and in the governed edition only inside its sandbox. Marshal's own compile gate stays in force whatever the check says.
- **Results appear without asking.** When a task you ordered in the chat is built, fails or is merged, Marshal shows one short line on the Board, and the Marshal knows that `/marshal` commands work in the chat. Marshal never types into or submits anything in your chat.
- **One word, one count:** the Run view, the Board and the top bar count the same tasks; a task waiting for your merge counts in the inbox; an owner drop reads "dropped" everywhere; task cards show one clean waiting line; no full stop after commands, no "0 tokens", no "starting the run" when idle; the agy limit reads the same on the top bar and in the planner picker.

## 0.8.6

Built by Marshal itself from a fourth first-user trial on the Mac.

- **Loading an update really restarts the control centre.** When you start a new Marshal while the old version's control centre runs and answer yes, the old one is stopped and has exited before the new one starts; if it cannot be stopped, Marshal says so instead of attaching to it.
- **Claude workers are no longer denied plain reads.** A Claude worker is told to run one command per call and read files with its Read tool, and `git -C` read commands are allowed in every spelling of the worktree path.
- **A task that does not compile reads as waiting for you:** its row says "does not compile · your call", it counts in the inbox everywhere, the merge refusal gives the full reason, and the answer box closes when the task is dropped.
- **Editing a task in Manual is your edit,** recorded as "edited by you", not as an automatically approved plan change.
- **Host and Run views on a Mac:** GPU and network numbers are shown, unknown values read "n/a" with the reason, a cancelled run reads "cancelled", and a delivery without a final check says "Delivered." with the settings hint once per project.

## 0.8.5

Built by Marshal itself, from defects found by first users trying Marshal on a Mac: three full trials, each taking orders from chat to a delivered branch.

- **Code that does not compile is never offered for merge.** In a Go project Marshal builds every hand-in itself (`go build ./...`), whatever the task's check says, and checks again at merge if the task was edited. A task that does not compile shows one line, "order-N does not compile: …", with the way to send it back or drop it. If the project did not build before the task either, or the build could not run (no `go`, offline, timeout), Marshal says so instead of refusing.
- **`/marshal …` typed in the chat runs as a Marshal command** and no longer reaches the planner CLI or sticks to your next order.
- **Quitting with nothing running quits.** `q` then Enter stops Marshal and leaves no process behind; while work runs, `q` still asks and offers to keep it running.
- **The chat starts clean.** Codex's update prompt no longer appears; its hooks question gets one plain line from Marshal, which never answers it for you.
- **No stray build outputs.** A binary a worker leaves in its worktree is not committed and is removed after the hand-in; Marshal's own checks write nothing into your project.
- **A provider is marked signed out only by its own CLI**, in every mode, and a new task in a long Manual run starts from the current integration branch instead of being refused as stale.
- **Plainer screens:** a failed build is two lines; a check the worker's CLI denied shows "not run", never "passed"; a normal merge says "Delivered" without alarm; the Board and the top bar agree; the Run view says when a run was merged without a separate review or was cancelled; a dropped task's worktree is removed (its branch is kept).
- **The Host view reads a Mac correctly:** available memory counts what macOS can reclaim, sampling no longer blocks for a second, and network, storage, pressure and the Apple GPU are shown; an unknown value is "n/a", never -1%.
- Claude workers may read files and run the project's build and check inside their worktree; Claude Code and Antigravity install hints carry their official link.

## 0.8.4

Built by Marshal itself: 26 tasks ordered in chat and built in parallel by Claude, Codex and agy workers, merged through Marshal in Manual mode.

- **Secrets and personal details are masked in what Marshal stores and shows.** One masker now covers worker output at hand-in, evidence files, the hosted terminal, Board text and Web Board diffs: tokens and passwords become `[redacted]`, e-mail addresses `<email>`, your home folder `~`. Relative paths stay as they are. A command that extends an approved check is masked after the approved part, quoted or not. Sign-in and limit detection still reads the raw text.
- **An accepted rule keeps the standing it was accepted with.** A rule the Architecture page showed as suggested stays suggested after Accept, and a binding rule stays binding even if the memory that restated it is later retired or changed. The Accept records what the page showed; restarts keep it.
- **A worker's own text no longer marks its provider as signed out.** A reviewer's finding that mentioned "401" or "unauthorized" could make Marshal refuse every Claude worker with "claude is not signed in" until restart. Only the CLI's own failure counts now, and a later successful answer clears the mark.
- **Settings:** `codex-home` accepts a path (absolute, `~` or `$HOME`) to an existing Codex home; one unreadable contract of another project no longer blocks all projects; the Web Board settings batch saves the other changes when one model becomes invalid during its preview.
- **First-run fixes found by a new user:** Esc closes the `/` palette; chat without a coding CLI names all four (claude, codex, agy, opencode); the memory warning follows the machine's size; hints name the key that works where they are shown; the inbox count matches the Inbox; `s` no longer lands in the input; quit and help texts say what happens; no temperature is shown without a sensor; install hints carry a link.
- **Smaller:** the Claude worker's allow list covers every spelling of the test command; a start-up status failure is one plain sentence; a model made invalid during its own preview is not submitted; the delivered-without-check notice reads plainly for an owner without a plan.

## 0.8.3

- **Marshal no longer stops at start-up when a channel entry contains a `---` line.** An entry that quoted front matter or a horizontal rule was taken as the end of the view's header once the view passed its size limit, and trimming then failed with "index out of range"; Marshal stopped every time it was started in that project. The header is now recognised first, and a view with nothing left to cut is kept as it is. Found by running v0.8.2 on Marshal's own repository.
- **A background refresh no longer fails on a runtime that has no store.** A refresh that ran while a workspace was closing could dereference a missing store; it now gets "no Marshal service" instead.

## 0.8.2

Built by Marshal itself, the fifth run in a row.

- **A worker can run the test command it is given.** The worker's brief now carries the runnable test command (the masked form is only for what the owner sees and what is stored), and the allow rules cover the command written with the full path, with `~` and with `$HOME`. An agy worker was denied its own test command before.
- **An agy worker hands in work instead of stopping at a denied command.** A Manual agy worker is now started in the CLI's default mode with read and write rules for its work folder; in `accept-edits` mode the CLI denied any command it had to run outside its own sandbox, even one an allow rule named, and that one denial ended the build. Known limit: a test command that lives outside the work folder is still blocked by the agy CLI's own sandbox; the worker reports that and delivers its change.
- **The "Delivered without a final check" notice wraps instead of being clipped** on a narrow terminal Board. Built by an agy worker.
- **An agy worker can look around, and one denial does not end the build.** `pwd` joins the read-only commands an agy worker may run (`cd`, `ls`, `cat`, `head`, `tail`, `wc`, `grep`, `diff`); the brief names the allowed command families, tells the worker to use its own file and search tools instead of `rg`, `find`, `sed` or `awk`, and to continue with file tools when a command is denied.
- **The worker's reply does not repeat private arguments.** A reply that quotes a denied command is masked (home folder as `~`, e-mails, `--token=` and `--email=` values) before it is stored or shown.
- **A browser page that is saving does not lose the model.** An invalid model field is left out of a settings batch and keeps its message.
- **The start-up status line is not an activity.** Setting the tmux status line is no longer recorded on the Board; a failure is one plain sentence.
- **"Delivered without a final check" says what to do next.**

## 0.8.1

Built by Marshal itself, the fourth run in a row.

- **A denied command is named.** When a headless worker is denied a command, the message names the program instead of "[private command]": the program's name, and for common tools (go, git, make, npm, cargo, python, docker, kubectl and the like) up to two sub-command words, for example `go test …`. No other argument is ever shown.
- **A waiting build survives a pause.** A build that was accepted and is waiting for a free worker stays queued when another build's time limit pauses the run, and starts when the run continues. The Board no longer counts a waiting build as a live worker.
- **Steadier tests.** Two more tests that failed on a loaded machine now wait for the real condition.

## 0.8.0

Marshal has been building Marshal since v0.7.15: this release is the third run in a row ordered, built in parallel and merged through Marshal itself.

- **Marshal starts every build you ordered.** When several tasks are ordered in one message, all of them are admitted up to the provider and overall limits, and a queued task starts by itself when its turn comes; before, only the first ones started and the rest waited for `/marshal build`.
- **A task's check does not open write forms.** For a Manual agy worker a task's check command is allowed exactly as written; the wildcard form that also let through arguments such as `--output=<file>` is gone. The worker test command keeps its arguments.
- **The Web Board's model field follows the same rule as the server.** Letters, digits, dot, dash, underscore, slash or colon, 1 to 80 characters, with the same message.
- **Steadier tests.** Three tests that failed on a loaded machine (the F11 overlay test and two architecture gate tests) now wait for the real condition.

## 0.7.16

Built by Marshal itself: seven tasks, built in parallel by Codex and agy workers, merged through Marshal in Manual mode.

- **A worker's brief names the whole write scope.** In Manual mode the brief states the task's full files list as what the worker may change; a narrower architecture line no longer contradicts it. When a worker ends without changes and says it was blocked by scope or permission, that sentence is shown as the reason.
- **Recording waits out a lock that was just left behind.** When a worker leaves an empty git lock seconds before it exits, Marshal waits (up to about 45 seconds) and records the work, instead of pausing the run and asking for a retry.
- **No home paths in what Marshal shows or stores about a build.** Timeout and return messages name the task's folder relative to the project; a stored hand-in no longer keeps launch arguments.
- **The saved test command is not echoed raw.** `worker-test-command` is shown with the home folder as `~` and values of `--token=` and `--email=` style arguments masked; a command starting with `~/` works for Codex workers.
- **agy workers may read git.** `git branch -a`, `git branch -r`, `git log`, `git show` and `git -C . diff|log` are allowed for a Manual agy worker; forms that write are not.
- **Waiting for subagents is not a finished build.** A worker whose last answer says it is still waiting for its subagents is returned, in the ordinary wordings too.
- **The model setting has a real syntax rule.** A model name is letters, digits, dot, dash, underscore, slash or colon, 1 to 80 characters.
- **"Last run" after generated tasks.** A run whose tasks came from `/marshal tasks <request>` stays visible as "Last run" after its final merge.

## 0.7.15

Built by Marshal itself: five tasks ordered, built in parallel by Codex workers, reviewed and merged through Marshal in Manual mode.

- **agy workers can work in Manual mode.** An agy worker gets the read and build commands it needs allowed up front and a brief it can finish in one turn; a worker that stops to wait for its subagents, or that was denied a command, is returned with the reason instead of being handed in as finished.
- **Your `y` lifts a pause.** On a Manual run paused by its time limit, `y` (or `continue` in the Web Board) lifts the pause. Limits you change in settings apply to the current run's next build, not only to the next run.
- **A new run shows only itself.** The Board and the Web Board show the tasks and progress of the current run; a finished run is labelled "Last run".
- **Workers know how to test.** `/marshal settings worker-test-command <command>` gives workers one command they may run to test their work, named in every brief. `/marshal settings worker-test-command ""` clears it.
- **The chat can stop a build.** In Manual mode the Marshal chat can stop a running build of a task, the same way as the Board; the stop is recorded as your order.

## 0.7.14

- **A leftover git lock no longer stops the run.** When a worker left an empty, stale `index.lock` in its work folder, Marshal could not record the finished work and paused the whole run. Marshal now removes such a lock (empty and older than 30 seconds, never a fresh or non-empty one) before recording.
- **Retry really retries.** After "could not record its work", `y`, `/marshal resume` and `/marshal build <task>` record the kept work again and move the task to review; before, they repeated the stored error and the run stayed paused.
- **Workers are told not to write with git.** Every worker brief now says that Marshal records the work.
- **No raw database error on a rebuild.** A rebuild after a retry could answer "UNIQUE constraint failed"; it now gets a fresh attempt and storage failures are said in plain words.
- **Codex account switching respects the model.** With a worker model chosen, Marshal switches only to a paid Codex account with limit left; if there is none it keeps the current account and says why.

## 0.7.13

- **A model list that could not be read is reported, not shown as empty.** When the provider's CLI could not be asked for its models (it did not start, or its answer was cut short), Marshal now says so instead of answering that the provider "listed no models".

- v0.7.12 was tagged but its files were never published; everything listed under 0.7.12 below ships in this release.

## 0.7.12

- **Marshal uses the Codex account you start it with.** A `CODEX_HOME` given when Marshal starts is now used everywhere: for the Codex limit on the Board and the Web Board, for the decision whether Codex has limit left, for Codex workers and for a Codex planner. The Board names the account in use by its label. `/marshal settings codex-home <label>` chooses among the Codex homes the Team view lists. When the account in use is spent and another listed one has limit left, Marshal moves to it by itself and says so in the Activity (the governed edition never switches by itself).

- **Your choice of worker is kept.** A task you reassign to a provider is no longer moved to another provider silently. When the provider you chose cannot run (not installed, not signed in, or out of limit for the models it would use), the build is refused with the reason and your choices. A provider counts as out of limit only when the model group Marshal would use for it is spent: Antigravity with Gemini limit left is usable although its Claude and GPT group is spent.

- **Provider, model and effort per task.** `/marshal reassign <task> <provider> [model] [effort]` sets all three, and a chat order may name its worker ("build this with agy gemini-4-neon high"). The task card, the lane and the Activity show provider, model and effort, on the Board and on the Web Board. The defaults per provider are settings: `claude-worker-model`, `claude-worker-effort`, `codex-worker-model`, `codex-worker-effort`, `agy-worker-model`, `agy-worker-effort`, `opencode-worker-model`, `opencode-worker-effort`. The limit is checked for the model that is really started, and Codex and Antigravity workers are started with that model.

- **The Marshal's own model is a setting.** `marshal-model` and `marshal-effort` choose the model and effort the Marshal chat starts with; `[m]` on the Board shows and changes them for Claude Code. Before, the chat silently took the CLI's own default.

- **Manual: merging is plain.** A refused merge and a failed check now show the whole reason and the check's output, on the Board answer and in the Activity. A failed check at merge time no longer sends a finished hand-in back for rework. When another task merged first and touched the same file but the two changes merge without a conflict, Marshal merges the hand-in itself and keeps your review; only a real conflict asks for a rebuild. `/marshal edit <task> check <command>` changes the check of a task that is not merged yet, and the task's current check always runs before a merge. The Activity no longer says "checks passed" when the worker's check failed or did not run.

- **A rule you confirm during review binds.** Confirming a project-memory record while an architecture revision waits for Accept now gives you the revision again with that rule confirmed and binding, instead of saving it as "Suggested (not confirmed)". A rule whose record you later reject or correct is no longer shown as confirmed. The Web Board's Accept screen lists the architecture's rules, confirmed and suggested.

- **The limits headline is the tightest window.** The headline of a provider on the Board, the Web Board and the phone summary is now the lowest window among the model groups Marshal would use for it, and every spent window is named with its reset time.

- **Auto: the Marshal cannot change a task's model, effort or pinned provider by itself.** Such a change needs your order.

- Text kept from a failed check or from a provider's limit message no longer carries home paths or e-mail addresses.

## 0.7.11

- **Manual: a build is no longer thrown away after 15 minutes.** A Manual build may now take 60 minutes, and you can change that with `/marshal settings manual-build-minutes <minutes>` (1 to 1440). Reviews, merges and checks keep their own limit. `MARSHAL_ROLE_TURN_TIMEOUT` now really reaches a Marshal started inside an already running tmux server.

- **Manual: a build that reaches its limit keeps its work.** Marshal tells you in one sentence which task stopped, at what limit, where its unfinished work is kept and how to go on. Building the task again continues in the same worktree, and the worker is told to finish that work instead of starting over; if another task merged changes meanwhile, Marshal brings them into that work first and leaves any conflict for the worker. In the governed edition the work stays in that folder for you to look at and the next build starts afresh. While a build runs, its line shows the time so far and the limit, for example "12m of 1h00m".

- **Manual is no longer one build at a time.** The tasks of one Manual run build at the same time, each in its own worktree and lane, even when their files overlap; a task merged later is still checked against what merged first. While a task builds, `/marshal merge`, `drop`, `reassign`, and editing the files, criteria, notes or order of another task run at once instead of waiting in the command queue. A command that needs the building task itself says so and names the stop key.

- **Manual: stop one build of several.** With several builds running, `Shift+X` and `/marshal stop` ask which one; `/marshal stop <task>` stops that task's build, also while it is still starting. A build's hand-in no longer clears a pause that another task or you set while it ran. Every running build has its own lane on the Board.

- **Manual: a command no longer fails because another task changed at the same moment.** A merge or reassign that met another task's hand-in now tries again by itself instead of answering "something changed at the same moment" or "took too long".

- **Manual: a task that was never built starts from the merged work.** After a merge, building a queued task whose files overlap it no longer stops with a "stale_base" message; unfinished work made on the old base is carried onto the merged work, never left for you to clean up by hand.

- **Settings: the Web Board no longer suggests a command that does not exist.** The role-turn-timeout row now says it is set with `MARSHAL_ROLE_TURN_TIMEOUT` before launch and points to `manual-build-minutes` for builds.

- **`/marshal stop` stops the running Manual build at once.** Typed on the Board while a build ran, it used to wait behind that build and then answer that nothing was running. The Board now names the stop key while a build runs.

## 0.7.10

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

## 0.7.9

- **Web Board fixes from the live trial.** Settings show an applied value at once (no flash of the old one), say why a row is locked and where it can be changed, and the Appearance block follows the filter. Header limits pick the tightest window for the headline, the phone summary and the Team badge (0% in any window reads "Limit reached"; a stale reading keeps every window and is labelled), and provider names are no longer cut. The architecture review keeps the "?" help, shows one Full screen button and marks Advanced view as on. Work says when the run waits for your Accept. Team cards no longer stretch beside an open Details and use plain labels. The goal box is on Home only. Memory search returns with the first record.
- **Tests cannot reach your tmux server.** Marshal's own test suite runs only on isolated tmux servers it creates, and Marshal refuses a server-wide tmux command aimed at a server it did not start.

## 0.7.8

- **Web Board Settings redesigned.** Settings are grouped into named sections with a section list, one compact row each (plain name, one line of meaning, current value in words, raw key small), the right control for each type (segmented choice, switch, select, number), a filter and a phone layout. A change shows "Changed" with its effect; one bar counts the changes and applies them after a review, through the same server preview and confirmation. Locked settings show why. The `ghost danger` buttons (for example Stop the run's workers) keep a visible border.
- **Web Board pages redesigned.** Every page is centred and starts with its title and one line of purpose. The phone header is compact: project, mode and state on one line, the From-you ask as one tappable line, and provider limits as one summary line that opens on tap; the theme choice moved into Settings (Appearance) and stays in the wide header. Limit windows read `5h`, `weekly` or `30d` everywhere, never minutes. **Team** shows one card per provider (2 by 2 on a wide screen, one column on a phone) with a plain health line (Ready, Needs sign-in, Limit reached and when it resets), small meters, and the technical facts behind **Details**. **Work** lists the task title first with its id small, the worker in words ("claude · worker 1") and a state chip with its time; the lane stays in the task details. **Stop workers…** opens a small box with the optional reason and a confirm. **Memory** searches from the top, opens the first record beside the list, says what memory is when there is none, uses plain states (Proposed, Awaiting your confirmation, Confirmed by you) and shows list then record on a phone. **Activity** names each kind in words with an icon and groups by day. **Home** says "Give Marshal a goal in the terminal chat" when there is no run, and shows the run summary right after what waits for you. In **Architecture** the diagram help sits behind a "?" and **Full screen** stands out.
- **Marshal does not study your project when it starts.** Opening Marshal no longer sizes, hashes or indexes a Git project, however large: the Board is usable at once and uses no CPU for it. The project index is built only when a function needs it (the architecture, the planner's project context read, a search or knowledge query), and the Board shows "Indexing this project" only while a build really runs. A search or knowledge query made before the index is ready says it is indexing, with progress, instead of answering as if the project were empty. The launch size check of a Git project is gone, so its "size check did not finish" notice is gone too; the size limits apply when a function reads the project files.


## 0.7.7

- **Architecture review.** A **Full screen** control (key `f`, `Esc` leaves) fills the whole window with the map and its toolbar, in the Web Board and on its own. A one-part or small drawing opens at a readable size, centred. History lists the revision waiting for your Accept instead of saying none exist. Limit windows read "30d" or "5h", not "43200m".

## 0.7.6

- **Marshal always opens.** A folder that is not a Git project opens the Board with a notice instead of a "too large to scan" screen; nothing in it is scanned, created or committed. In a Git project, a size check that does not finish at launch is a notice on the Board, not a refusal.
- **No repository is created at launch.** Opening Marshal in a folder with no Git repository no longer starts a repository there by itself. Run `git init` and make a first commit, or `marshal init`, when you want to plan and build in that folder.

## 0.7.5

- **Restart.** Quitting Marshal while an architecture revision waits for Accept no longer withdraws it: after the next start the same revision is offered again, the confirmed requirements stay, and the planner chat resumes (within 24 hours), also when the chat window ends first. A draft left by a closed run resumes as the next goal's plan pack; if its project context read is missing, the planner re-reads it ("Marshal is re-reading the project context..."). `a` on the Board opens the revision that waits for Accept, not the previously accepted one.
- **Large repositories.** A final check continues past the 10-second scan pass instead of stopping; hashes are kept between passes. A worker checkout's copy of the search index is removed when Marshal cleans up that checkout, and only that one (on a 32,000-file repository: 1.1 GB to 0 after delivery). Checkpoints share unchanged files with the previous one (Django, six checkpoints: 363 MB to 61 MB). The planner's architecture conformance tool always answers on large architectures: summary and counts, with lists cut and the count of what was left out stated.
- **Smaller fixes.** Auto no longer asks you to approve a build because the same approval was queued twice. An approval the planner answers in Auto is applied even when the run's state moved meanwhile, and the Auto run continues by itself (v0.7.4 needed y and Enter twice). With `MARSHAL_WEB_OPEN=0` the From-you line says "a shows the link · c on it copies". `MARSHAL_WEB_OPEN=0` reaches a Marshal started under an already running tmux server, and no reply says a browser was opened when it was kept closed. Home no longer says "planning the tasks" when no goal exists, and shows a pending Accept as your turn, and an answered prompt leaves the footer.

## 0.7.4

- **Large repositories.** Reading project files opens each folder once and reuses unchanged file hashes: on a 32,000-file repository the first read went from timing out at 10 s to about 4 s, and later reads take about 0.5 s. The search index went from 1.06 GB to 178 MB and its memory from 565 MB to 99 MB; it is saved in batches, and queries and planner turns no longer wait for the first index. Accepted architecture states share one 1 MB limit; states over 128 KiB were refused as "policy denied" when read. The architecture scan opens each folder once.
- **What you will notice.** The search index rebuilds once after upgrade. `references` returns one line per name and file. `MARSHAL_WEB_OPEN=0` also keeps the architecture tab closed. `/marshal <text>` before a goal says what to do and leaves no stale "planning failed" panel.

## 0.7.3

- **Close and Auto.** `/marshal close` always answers: while waiting for your Accept, while a worker builds, and when nothing is open. A second close closes without delivering. Auto says what it is waiting for and keeps building while delivery waits for your Accept. Activity records the Accept and the pick-up after an unexpected stop. Old decision cards no longer hide the live one, and a new goal retires the previous run's cards. Closing a run at its Accept withdraws that revision and records "closed · not delivered". One revision number is shown everywhere. The open requirements card survives a restart, and opening the architecture review is `a` everywhere. The Accept ask names the revision. Cross-review texts state the real rule: a fresh independent session, another provider preferred.
- **First run and doctor.** Without a coding CLI, the first run shows one install screen. `marshal doctor` says NOT SET UP before Marshal is set up in a project, reports NOT_INSTALLED for missing CLIs, checks tmux, and shows optional rows with `--verbose`.
- **Boards.** Activity lines wrap. Web confirmations fade and errors stay until dismissed. Work names the integration branch and the branch the run delivers to. Manual says after delivery to run your own checks. The quit question names what keeps running. A `/marshal` command typed in the chat points to F11. Architecture review fits a phone, opens at the top, counts review requests and hints beside Submit.
- **Other.** The MCP server exits with its Marshal session. README screenshots are refreshed and the installer options are documented.

## 0.7.2

- **Runs.** Default Auto drafts the architecture revision needed for delivery and continues after you accept it. Delivery still requires a passing final check. Auto starts eligible queued tasks as worker slots free up at hand-in. Manual keeps tasks for one goal in one run. Relaunching Marshal after a crash recovers the session, keeps uncommitted work in the interrupted build’s checkout, shows its path on the Board, pins the committed tip, and queues the task to rebuild.
- **Auto keeps going.** Tasks that edit the same file run one after another and both merge. When a reviewer or the final checker cannot run (out of credits, over its limit, or refused by its CLI), Marshal moves the check to another provider and says so in Activity. Accepting an architecture revision during the final check no longer pauses the run. After a crash, an Auto run continues by itself when Marshal is started again. `/marshal close` closes a paused run without delivering and keeps its work on the integration branch.
- **Terminal.** Uppercase and lowercase work-mode keys work during startup. Plan refusals show their reasons. Returned tasks stay visible and can be rebuilt with the feedback. The architecture command opens the accepted map after a goal finishes, and Marshal can reopen a moved project with its existing history.
- **Web Board.** Home and Work show what the planner is waiting for, which workers are active, and why tasks are queued. Actions show their results, and a fresh link restores access after a used link is refused.
- **Provider limits.** Claude subscription and OpenCode Go limits refresh while Marshal runs. Codex refreshes eligible accounts through its local app-server. The Boards explain unavailable or stale readings.
- **Architecture review.** Maps open at a readable scale, have better contrast in the light theme, and stay in sync as revisions are prepared and accepted.
- **Docs and install.** Updated the setup and workflow guides. Manual installation now shows how to verify the selected archive and install the binary on macOS or Linux.

## 0.7.1

### Changed

- Chat keeps internal memory requests out of the conversation and leaves ordinary chat out of memory proposals.
- Marshal drafts the architecture when you open it. Default Auto asks once before approving a plan that will run with reduced guarantees.
- The planner can see saved Manual tasks immediately. The terminal Board's Providers, Host and Run views are tidier.
- Hardened command, path and size handling based on code scanning and removed more unreachable code.

### Fixed

- Stopping a build shows it as stopped. Pressing `y` again no longer cancels a confirmation, and copying a link works inside tmux.
- `/marshal architecture` opens the accepted map after the goal is finished.
- The Web Board top bar no longer overlaps its controls, the architecture review shows a loading state, and opening a used link explains that it was already used.

## 0.7.0

### Changed

- The terminal Board and Web Board have new layouts and share a colour palette. Choose Light in the Web Board or use `/marshal settings display-theme light` in the terminal.
- Review, comment and accept from the Web Board's **Architecture** page. In the terminal, `a` opens the review, `o` opens it from the Architecture view or shows the waiting card on Home, and `c` copies the card's link when available.
- Eligible workers run in parallel within the global cap and per-provider caps. `/ultra`, `/mode ultra`, `ultra-execution` and `ultra-concurrency` are retired. The default edition exposes the caps in Settings.
- Manual builds, reviews, merges, final checks and delivery show an attempt's status and deadline. Stop an attempt with `Shift+X` or the Web Board's **Stop** button. Stopped and timed-out builds count toward the wall-time ceiling.
- Default Auto approves the imported plan and starts work while architecture review is pending. Delivery requires an accepted architecture and a passing final check.
- Removed unused learning and optimization machinery while retaining stored records. Use the Memory page or the project memory tools for current records.

### Fixed

- A review that finds no defect reports acceptance without an internal code.
- A refused rebuild leaves the previous hand-in ready to merge.
- Runs resume after task approval when the global cap is one.

## 0.6.9

### Fixed

- Codex could not start Marshal's tool server: Marshal answered Codex's first handshake request in the wrong shape. With Codex as the Marshal chat or as a worker, the Marshal tools were missing. Fixed, in every edition.
- In Manual (the default edition), the Marshal chat can report what the worker and the reviewer said about a task, and which build each belongs to, instead of saying that no verdict exists.
- A hand-in whose check did not pass is no longer announced as a failed task. The announcement says it was handed in, which check did not pass and with which exit code, and that the task is not complete yet.
- In Manual, asking to build a task that is already built and not yet reviewed no longer starts a second build. Say "build <task> again" to build it again.
- Auto and the governed edition are unchanged, apart from the handshake fix and the failed-check announcement, which apply to them too.

## 0.6.8

### Fixed

- In Manual (the default edition) a review is advice. When a reviewer returns a task, the task stays ready to merge and the reply says so. The reviewer's reasons are shown in full, deciding reason first, and asking for another build after such a review sends the reasons to the worker.
- Worker and reviewer explanations are no longer cut off mid-sentence: the limit is longer and they show on one line.
- The Board's Activity no longer shows text written for the model, and replies after you order a build say where the result will appear.
- Auto and the governed edition are unchanged.

## 0.6.7

### Fixed

- Manual build receipts show what stopped the worker when it explains why, and the exit codes Marshal saw for the approved checks it ran.
- Manual chat opens a fresh conversation with recent messages when the saved chat used Marshal's read-only settings or its settings are unknown. If a tool is unavailable or denied, the chat names it. Ask for a worker when you want one to take over.
- Codex task reviews use a model the signed-in account offers when Marshal can read the model list. Marshal can try another provider if the second reviewer is unavailable. In the default edition, a failed Manual review explains why it was skipped and leaves the work ready to merge. Use **Accept without review** if an older review left your task paused.
- In Manual, the architecture review page sends your comment to the open provider terminal. In the default edition you can accept the current architecture while feedback is open, and a late reply cannot change the revision you accepted.

## 0.6.6

### Added

- Limits show each account's plan and half-masked email (`dev…@example.com`) when available. Each signed-in Codex account has its own limits row. The header and readiness checks use the account workers run with.

### Fixed

- Large folders no longer freeze Marshal. Marshal chat finishes its setup before the provider starts and shows the reason if setup fails.
- An unanswered architecture request no longer leaves the review page stuck. Retry it or withdraw it to submit another request or accept the architecture. The Builder picker shows live provider limits.
- Limits show local reset times and dates, matching countdowns, whole percentages without decimals, and a stale mark on the terminal Home page. Readiness lists Antigravity's model families and marks disabled limits. Claude and OpenCode explain why figures are missing. Codex plan updates keep the age of the last limit reading accurate. Refresh limits reports the result for each account.

## 0.6.5

### Added

- Build a scrubbed local problem report with `marshal report`, `/report` in the terminal Board, or **Settings → Report a problem** in the Web Board. Review it before sharing it yourself.
- After the first crash, Marshal asks whether to send automatic crash reports. Choose **Always**, **This time**, or **Never**. Reports stay local when the cloud endpoint is off or `crash-reports` is set to `never`.

## 0.6.4

### Added

- **Limits:** live limits for every provider in the Web Board header, Team page and TUI, with source and age; a Refresh limits button; Codex exact limits on demand, at most every five minutes per home, shared across Marshal processes.
- **Provider checks:** version and sign-in state read automatically.

### Fixed

- Reset windows, per-model Codex buckets, signed-out providers, Team card reasons, and the TUI host sampler.
- **Manual:** make tasks works standalone; a stale architecture card offers a fresh draft; no unrequested reqs/design ticks.

## 0.6.3

### Fixed

- **Marshal start:** a file touched without a content change no longer stops the Marshal; fresh reads with retries; the full reason shows in Activity, F6 and the Web Board.
- **Codex stalls:** Marshal answers MCP discovery at once, skips the database writer on close and bounds every wait between Codex and the Board.
- **Update:** confirming installs the exact release shown, after its SHA-256 check, with telemetry on or off.

## 0.6.2

### Added

- **Web Board:** review evidence (verdict, reasons, checks, files, tinted diff) in the task drawer; System, Dark and Light themes.

### Changed

- **Web Board:** Home groups the conversation; Memory shows records beside details; Architecture hides idle controls and keeps status filters in one menu; the demo board and browser smoke cover the current pages.

## 0.6.1

### Fixed

- **Web Board:** the Review generated revision offer appears; the Architecture page loads on entry and refreshes after changes; confirmations are bound to the card you saw and read as plain questions with Cancel; every Manual task button works; an interrupted action no longer blocks the tab; Home drops the raw mode line; Work adds In review and Cancelled filters; labels say what each action does.

## 0.6.0

### Added

- **TypeScript and JavaScript module resolution.** Compiled architectures
  use the settings of the importing file's TypeScript or JavaScript
  project, including inherited settings and path aliases. Marshal reads
  workspace packages and pnpm links, including multi-document lockfiles.
  It applies package import and export conditions for each import or
  require site and reads supported literal Vitest settings.
- **Python import resolution.** Compiled architectures resolve imports
  through repository-backed package and namespace layouts. Marshal
  reads packaging and workspace settings, supported pytest paths, and
  literal search-path changes it can scope. It checks initializer
  bindings for `from … import …` and resolves supported literal import
  calls. Computed names and search paths it cannot establish are
  counted unknowns.
- **Marshal drafts the architecture's structure itself.** In the default
  edition, open the architecture review with the Marshal chat running.
  If the project has source and no architecture is accepted or waiting,
  Marshal drafts its structure from the working tree with no model.
  It groups source by directory into at most 90 parts and 48 KiB,
  extracts dependencies and labels each part **Not described**. You can
  accept the structure as it is. The Marshal is asked to name and
  describe the parts and may merge siblings. `marshal architecture
  create` prints a draft in either edition. In the default edition,
  `--register` makes it pending when none is accepted or waiting.
- **Marshal writes the next revision from the code.** In the default
  edition, `marshal architecture sync` uses the working tree with no
  model. It keeps the grouping, names and descriptions, updates observed
  dependencies and file counts, and keeps existing dependencies when
  unread source or an unresolved import could hide a use. It marks a
  formerly populated part as removed when it has no source or active
  children, adds parts for unowned source and marks stale anchors
  `needs review`. An anchor with that mark counts as
  `unverified_anchor`. A use that needs your approval is listed with its
  import sites. You can allow it with `--allow from:to` or return the
  change to the worker. `--register` makes a changed revision pending
  once it passes admission, all new uses are decided and no other
  draft is waiting. When the Web Board offers a revision, choose
  **Review generated revision**. If new uses need a decision, the
  actions are **List the new uses** and **Allow them and review
  generated revision**. You still accept the pending revision in the
  review. Sync can also adopt the exact rules for a legacy architecture.
- **The check reads both directions.** A proven unused dependency is
  listed as `unused_dependency` under **Out of date**. It leaves the
  status unchanged and blocks nothing. The Board shows the count.
  Marshal keeps a dependency off this list if unread source or an
  unknown import could hide a use. A part that had source when it was
  accepted and owns none now fails with `emptied_part`, even if a
  non-source file remains.
- **Symbol anchors.** A source anchor or a lifecycle source of a new
  architecture names code as `path#Symbol` (`path#Type.Method` for a
  method). It follows the symbol across line shifts, including supported
  multiline declarations. A renamed or deleted symbol is the failure
  `missing_anchor`. Marshal parses Go and scans TypeScript, JavaScript
  and Python with comments and strings masked.
- **Submit names unresolved references.** In a compiled draft, submit
  gives the reason for an unresolved source anchor or lifecycle source,
  including blank or repository-root anchors and missing files, lines or
  symbols. A lifecycle source must name a file, line or symbol. Submit
  checks path references written in backticks in the draft text. A quoted
  path under a declared location where nothing has been built yet is allowed.
  Anchors marked `needs review` are admitted as counted unknowns.
  Previously accepted architectures keep their earlier line-anchor rules.
- **Three figures show the grouping.** For a compiled architecture,
  the Board and `marshal architecture check` show how many parts own
  source, the share of source files in the largest part, and the share
  of resolved uses between directories that cross a part boundary.
- **Exact ownership for new architectures.** Each submitted draft
  uses the compiled rules. If two active parts list the same path,
  submit refuses the tie, naming the path and both parts. The most
  specific match owns the file. `dir/*` covers the files directly in
  a directory and `*` covers the repository root's own files. A direct-files
  selector cannot cover a child part's directory. Imports use the owners of
  the files resolved by each language's rules.
- **Unproven imports are counted.** The compiled check reports an
  unresolved import at its file and line with a reason. Reasons
  include `missing_target`, `dynamic_import`, an unverified search
  path, and a workspace entry whose build output is absent. If text the
  JavaScript scanner read as a literal may hide an import, the file
  is reported as unparsed. A check with unknowns is PARTIAL when no
  rule fails and DRIFTED when one does. VERIFIED requires zero failed
  and zero undecided rules.
- **Scope by evidence.** The compiled scope includes source under
  `build`, `dist`, `third_party`, `testdata` and dot-directories.
  It excludes Git's folder, Marshal's root state folder,
  `node_modules`, `__pycache__` and Go vendor trees. A compiled
  snapshot recognizes a Go vendor directory by an available regular
  `vendor/modules.txt` entry. A symlink marker does not exclude source.
- **Marshal writes an architecture's dependencies.** At submit Marshal
  reads the working tree and writes dependencies, import connections,
  source-file counts and a snapshot digest. The submit result reports
  added and dropped dependencies and counts undecided rules. On
  rechecking a compiled draft, Marshal keeps an existing dependency
  when unread source or an unresolved import could hide its use.
  Accept refuses the draft if its dependency pairs or file counts
  have changed, or if it fails the path or reference checks.
- **Connections a model states are kept apart.** HTTP, queue, database and
  subprocess connections are kind `runtime` and need no dependency. The
  Board and the review page label what Marshal read "Extracted from code"
  and a model's words "Stated by a model".
- **Planned dependencies.** `planned_dependencies` names a part the goal's
  work will use before the code does. It allows exactly that pair, and
  becomes a dependency when the import exists.
- **A dependency allows exactly the pair it names** in a compiled
  architecture. A dependency between two areas no longer allows the parts
  inside them.
- **Declared paths are checked.** A declared path that matches no
  file is reported as `missing_path` when the part has other files.
  A part with no files and no earlier source count is reported as
  unimplemented.
- **Architecture reads stay inside the repository.** Marshal follows
  relative links that resolve to regular files in the same tree.
  It reports broken or outside links, submodules, and indexed files
  unavailable in the working tree as unread, with the reason. Import
  extraction streams source files of up to 16 MiB. Larger source
  files are counted as unread.
- **Go module and build resolution.** Marshal uses the Go modules
  selected by requirements, workspace membership and applicable
  replacements. A local replacement uses the replaced module's
  import path even when the replacement declares a different module
  path. A replacement directory in the tree without a `go.mod` is
  reported as `go_module_mismatch`. A remote replacement makes the import
  external even when the tree has a module with the original name.
  A Go import is charged to owners of files that can build with the
  importer. Uses carry the importing file's build constraint. Unread or undecidable target
  constraints are counted as unknowns when they could affect the
  result. Malformed `//go:build` headers are reported as unparsed.
  An import-section parse error in a Go-tool-ignored directory such
  as `testdata` is listed as a note. Files whose names start with `_` or
  `.` stay in ownership scope and are skipped for import resolution.
- **`tools/archbench`**, a development tool that dumps what the architecture
  engine extracts from a repository so an outside scorer can compare it with
  an independent truth, with a small synthetic corpus held to exactly.

### Changed

- **An architecture accepted before this release is legacy.** It keeps the
  released ownership and scope rules, including shared paths. The check,
  the CLI and the Board show it as legacy. The next revision the Marshal
  submits is held to the exact rules.

### Fixed

- **Auto compares both trees when resolution can change.** For a
  compiled architecture, the full comparison runs when a change touches a
  resolver or scope input recorded in either tree, changes a Go build
  constraint, or adds, deletes or changes the type of any path. Inputs
  include `pytest.ini`, `pnpm-workspace.yaml`, `pnpm-lock.yaml`, `go.work`
  and the other files the resolvers read. Newly undeclared uses and new
  blocking unknowns (`unparsed`, `no_go_module`, `unread`) can return a
  change even in untouched files. The check includes source links whose
  targets changed or were edited and treats files newly in scope as added.
  It also catches parts that lose their last source file while a README or
  other non-source file remains.

## 0.5.0

### Added

- **Owner confirm for memory.** Memory that the Marshal or a worker saved
  stays agent authority until you confirm it. Confirm it on the Web Board
  **Memory** tab, with `a` in the **AWAITING YOUR CONFIRMATION** list of the
  Board's Memory view (`3`), or with `marshal memory confirm` at your own
  terminal. Only owner-confirmed memory can be required by the project
  contract. On the
  terminal Board, `a` first shows the whole record, scrolling when it is
  taller than the screen, and `Enter` confirms only after you have read it to
  the end. Task memory and private memory are not offered for
  confirmation and do not count as awaiting it.
- **A Memory tab on the Web Board.** It lists memory by category and state,
  searches it, and shows each record in full with where it came from. It
  confirms, edits, rejects and tombstones memory with a preview first. Each
  change is bound to the record's revision.
- **Memory categories**: decision, requirement, preference, architecture, done
  and note. The Marshal passes one as the `kind` parameter of its memory tools.
  The CLI takes `--category=`.
- **Editing memory** saves a new owner-confirmed record that supersedes the old
  one. Use the Web Board or `marshal memory edit`.
- **`marshal memory review-legacy`** lists durable agent memory by category,
  and `--confirm` confirms it in one pass within the mandatory budget.
- **Tombstone works on task memory**, as `marshal memory tombstone` did
  before, also when the task is gone.
- **The Board's Memory view lists the memory you confirmed** under
  **CONFIRMED BY YOU**, and its header counts it, so you can check it after a
  restart.
- **Confirm and edit say when a record will not bind workers.** Only
  decisions, requirements and preferences reach workers as binding memory; a
  confirmed note, done item or architecture record does not, and every
  surface says so and offers those categories.
- **`marshal architecture check`.** Checks a commit (`HEAD` by default)
  against the accepted architecture without a model provider. It prints
  VERIFIED, PARTIAL, DRIFTED or UNCHECKED and exits 0, 10, 11 or 12, so a
  rule that could not be decided never passes as verified. The accepted
  architecture is read from the project's local Marshal state; in a clone
  without that state the command says Marshal is not set up and exits 2.
  It is therefore a local check, not a CI gate. It opens that state
  read-only, so it never finishes an interrupted merge, and it refuses a bad
  `--commit` before opening anything.

### Changed

- **Limits.** A memory body may be 16 KiB, up from 4 KiB. One MCP proposal
  frame may be 64 KiB, up from 16 KiB. A contract inventory page holds 32
  records, up from 8. The contract can require 256 records.
- **The native-session briefing starts with the project memory you
  confirmed.** For a session episode it shows the start and the end inside a
  code block, so transcript text cannot pose as a briefing section; the
  provider, session ID and branch in each session heading are flattened to
  one line for the same reason. It skips rejected records and the Marshal's
  role-turn stubs. Marshal passes the briefing to Claude Code and Codex as a
  command-line argument, so while such a session runs other local accounts
  can read its confirmed memory with `ps`; see Memory and MCP. `/memory
  inject off` removes only that briefing: the Marshal chat's instructions,
  with a handoff's confirmed-memory titles, stay on the command line.
- **The provider-switch handoff lists confirmed project memory.**
- **Workers keep confirmed memory.** Owner-confirmed decisions,
  requirements and preferences are never dropped for optional recall,
  however many newer memory records exist. When the brief is too long, they
  are shortened to an ID list.
- **`memory status` reports real counts** by lifecycle, authority and
  category, and the share of the mandatory budget in use. It warns at 80%,
  and is not healthy at 100% or when a read fails.
- **The refusal for unconfirmed required memory says how to fix it:** ask
  the owner to confirm the record on the Web Board or the Board, or move the
  rule into `contract.invariants`.
- **`marshal memory confirm`, `edit`, `promote`, `review-legacy --confirm`
  and a `tombstone` of owner memory need an interactive terminal.** They show
  the whole text and ask for part of the ID to be typed; without a terminal
  they refuse and change nothing. The Marshal's protocol no longer names these
  commands. This stops careless and protocol-driven use only, not a
  determined agent: any program running as your OS user can open a
  pseudo-terminal and pass the check, and could also write the state database
  directly. The Board and the Web Board prove at most the same OS user; the
  real boundary is the OS account.
- **`marshal memory tombstone` needs `--reason`**, as the Web Board does, and
  its `--dry-run` reads the record and makes the same checks. A record that
  cannot be tombstoned is refused for that reason before any prompt.
- **`memory status` says `saved_candidates` and `mandatory_estimate`.** The
  share is an estimate from raw text bytes.
- **The governed edition puts confirmed decisions, requirements and
  preferences in the worker brief's binding section** instead of the
  ten-record optional list, and leaves ACL-restricted memory out of briefs.
- **An empty dependency list means no dependency.** New contract drafts mark
  their dependency lists as complete allow-lists, so a part with no
  dependency may use no other part. For a contract accepted earlier that
  declares no dependency, a task that adds a use of another part is returned;
  uses already in the code stay recorded findings and keep the whole-tree
  check PARTIAL until the next revision.
- **Every architecture revision must cover the project.** Coverage of the
  existing source is checked on each revision, not only the first. Source
  anchors that start with a path must name a file and lines that exist.
  Source in languages whose imports Marshal does not read (such as Rust,
  Java, C and C++) must belong to a part too.
- **The architecture check no longer passes what it cannot read.** In Auto,
  a hand-in is returned when the accepted architecture or the handed-in code
  cannot be read, instead of passing with no findings. A handed-in or merged
  file whose imports cannot be read (a comment, string or template literal
  that never ends) is returned too. A project with no accepted architecture
  yet still has nothing to check.
- **Every merge and the delivery are checked against the architecture.** In
  Auto, each staged merge and the delivered head are checked over the whole
  run, so two tasks that only together use a part they may not are caught
  before either is published. Only drift the run introduced counts; drift
  already in the code does not stop unrelated work. A failed delivery check
  stops before the target branch moves and says why.
- **An architecture with no dependencies no longer lets every import
  pass.** A task that adds a use of another part without a declared
  dependency is now returned even when an earlier architecture declares
  none. In such an architecture, uses already in the code stay recorded
  findings, so legacy code does not return every task that touches it. To
  only record new uses too while the architecture is revised, set
  `architecture-conformance` to `warn`.
- **Tasks keep their write limit.** A task that names no part may write only
  files no part owns, and a change that leaves a part with no file returns
  the task.
- **The Architecture view's badge follows the whole-tree check.** It reads
  **DRIFTED** exactly when `marshal architecture check` would (or Manual drift
  is open), so a legacy contract's undeclared uses keep it **PARTIAL**.
- **Manual drift is recorded, never blocking.** Manual work is checked
  against the accepted architecture only to record it: drift shows as
  findings and a **DRIFTED** badge on the Web Board's Architecture view, and
  is never returned, never stops a merge or delivery, and never goes into the
  chat or a review turn. Files outside a task's parts are a scope matter, not
  drift, so they never raise the badge. The badge reads **PARTIAL** when no
  drift is found, because the check is not a full verification, and
  **PENDING** when it could not run.
- **The final architecture review's line cites are checked.** A `file:line`
  cite that is not a line of the reviewed source refuses the review, and so
  does one that is malformed, such as `calc.py:0` or `calc.py:8-2`. A
  malformed line reference in a source anchor fails the revision too.
- **Go modules anywhere in the repository.** The hand-in, merge and delivery
  checks resolve Go imports by every `go.mod` in the checked commit, as the
  whole-tree check does, so a repository whose only `go.mod` is nested is
  checked too. A changed Go file that no `go.mod` covers, or a changed file
  too large to read, is returned in Auto and recorded in Manual. Editing
  `go.mod` without moving the module path no longer rereads every file.
- **One rule for which files need a part.** The checks of each task, merge
  and delivery hold new files to the same rule as the whole-tree check:
  tests and examples need a part like any other source; vendored,
  generated and fixture trees (`vendor`, `node_modules`, `testdata`,
  dot-directories and the like) do not, and a deliberately broken parser
  fixture there no longer returns the task.
- **Imports Marshal does not resolve are counted.** A TypeScript or
  JavaScript import through a `tsconfig` path alias or a base URL, and a
  Python import of a package under `src/` or `lib/`, keep the whole-tree check
  PARTIAL (`unresolved_import`) instead of passing as if they named nothing.
  They never return work.
- **A Manual review is never sent back for architecture.** Manual review
  turns carry no architecture verdict; a mismatch a reviewer reports anyway
  is recorded as Manual drift on the Web Board, not returned and not added
  to the chat reply.
- **An architecture accepted during a merge is respected.** If a new
  architecture is accepted after a merge was checked but before it is
  published, the merge publishes nothing and is checked again on the next
  try. Recovery also checks a journaled merge again before it publishes it.
- **Accept checks the project again.** A source file added, or a cited file
  removed, after an architecture was submitted refuses its activation at
  Accept; the Marshal then submits a revision.
- **A broken architecture store stops the Auto brief.** An accepted
  architecture that cannot be read is no longer treated as none: Auto work
  is not dispatched without it. A task that maps to no part still receives
  the project's invariants and prohibited changes.
- **Faster architecture views on large repositories.** The Board's
  whole-tree check is kept per commit and architecture, so an unchanged
  `HEAD` is not read again, file ownership is looked up by path instead of
  scanning every part, and files too large to check are skipped as they are
  read instead of being loaded whole.
- **Vue and Svelte files with some non-ASCII text no longer crash the check**,
  and a JavaScript side-effect import after a statement on the same line, or
  a Python `from . import module`, is now read as a use.
- **Large docs no longer fail a Marshal turn or a dispatch.** When the
  project's documentation is too large for one context packet, the Marshal's
  turn and the worker's brief go without it and are told to read the parts
  they need.
- **An interrupted merge is not published against a changed architecture.**
  If the accepted architecture changed before an interrupted merge was
  published, recovery publishes nothing and pauses the run like any other
  interrupted merge; every later merge is checked against the current
  architecture. A merge already published is acknowledged as it is.
- **A lost architecture record is reported.** When a merge or delivery cannot
  be bound to the accepted architecture, the merge or close record says why
  and the project keeps an event of it.

### Fixed

- **One confirmed memory can no longer blank all binding memory in a worker
  brief.** Memory text that hid protocol wording behind a line break, extra
  spaces or an invisible character was missed by the per-record check and
  then removed the whole owner-confirmed section. The check now reads the
  text as the brief prints it and hides only that entry, keeping its ID.
  Recalled memory is checked the same way.
- **The architecture check no longer passes code it did not read.**
  - Code in a `build`, `dist`, `third_party` or dot-directory has its
    imports read at hand-in, merge and delivery, and the whole-tree check
    counts that source and stays PARTIAL instead of VERIFIED.
  - A JSX closing tag, `/>` or a division after `}` no longer hides the rest
    of the line. When text read as a regular expression or a string may
    still hide an import, the file is undecided.
  - A committed symbolic link is reported as unread, not read as a file
    with no imports.
  - A `tsconfig` base URL, a path alias in a nested `tsconfig`, a workspace
    package name and a Python package below a sub-directory keep the check
    PARTIAL. A Python import continued with a backslash is read.
  - Very long identifiers no longer slow the check down.
- **A Python import of a standard-library module is no longer drift.** An
  absolute Python import counts as a use of a part only when the commit
  holds that module, a regular package, or a folder of Python files below the
  top level. An import of a top-level folder that only holds Python files is
  undecided.
- **A changed file with a non-ASCII name is checked.** Hand-ins listed it in
  Git's quoted form, so its imports and the task's file limit were skipped.
  A `.gitattributes` that sets a merge driver in a folder with such a name is
  now found as well.
- **`marshal architecture check` says what VERIFIED covers.** It no longer
  prints "Every rule passed"; it says imports are read from source text, as
  the Board's badge does, and it counts skipped source.
- **An architecture review cite into a large file** is resolved by counting
  lines as the file is read, not by loading it whole.
- **`marshal memory promote` makes the confirm checks.** It refused nothing
  that confirm refuses: memory past what one plan carries, task or private
  memory. It now confirms the candidate or verified record, with the same
  notice and audit event.
- **`marshal memory review-legacy --confirm` says the contract is out of
  date only when it is.** It said so after every confirm, also in a project
  with no accepted contract.
- **An import in a comment or a string is no longer a use of another part.**
  The architecture check masks comments and string literals before it reads
  JavaScript, TypeScript, Vue, Svelte and Python imports, and reads Go
  imports with Go's own parser. Multi-line imports are now found too.
- **The whole-project architecture check no longer stops at 4,000 files.**
  Every file is checked. A file it cannot read or parse makes the result
  PARTIAL instead of being skipped.
- **A fabricated file-line citation is not evidence.** The architecture
  reviewer's `path:line` citations count only when that file and line exist
  in the reviewed commit.
- **A worker's architecture slice is never cut mid-way.** It is always one
  valid JSON document. A large slice leaves out whole descriptive sections
  and names them. An Auto task whose rules alone do not fit is refused with
  `TASK_SCOPE_TOO_BROAD` so it can be split.
- **A task's required project context carries the task's own parts.** It
  includes the parts the task works in and the parts they may use, and only
  names the rest, instead of repeating the whole contract.
- **Decisions the Marshal saved could never become binding.** They stayed
  agent authority, and the project contract refused to require them. The
  owner can now confirm them.
- **A Web memory edit no longer keeps its text in the settings journal.** The
  journal records the record binding and a digest of the text; the text goes
  through the memory firewall only. The page no longer keeps the draft in
  browser storage either.
- **An agent could confirm its own memory** by running the CLI command the
  protocol named. The protocol no longer names it, and the command now
  refuses without a terminal. An agent that opens a pseudo-terminal of its
  own still passes; see the entry on the terminal check above.
- **A worker's first prompt could carry imported session history** in its
  project knowledge. Workers no longer receive it there.
- **A provider-switch handoff with a long goal dropped confirmed memory
  without a word.** It now keeps a pointer to `memory_recall`, and lists
  confirmed memory saved from the CLI too.
- **Owner rationale and reasons are screened for secrets as typed**, so a
  `key = value` split over two lines is no longer stored as is.
- **Rejecting a pending candidate keeps your reason**, and a retry returns the
  first answer.
- **Confirm and edit refuse private and ACL-restricted memory**, which the
  contract could not require.
- **Remember holds the 256-byte title and 16 KiB body limits** on the CLI as
  Edit does.
- **`memory_recall` finds a generated memory ID exactly.**
- **A Web memory change that applied just before the Board stopped** no
  longer blocks the next change.
- **Agent memory in a worker brief could pose as owner memory.** A
  multi-line title or body kept its line breaks and could open a section
  that looked like the binding owner-confirmed one. Each entry is now one
  line, and a quoted owner-confirmed heading is replaced, also when
  invisible characters, Unicode dashes or Unicode spaces split its words.
- **`marshal memory list`, `review-legacy`, `candidates`, `show` and
  `recall` printed agent-written titles raw**, escape sequences and line
  breaks included. They now print each row on one line without control
  characters. The terminal prompt of the owner commands prints the ID and
  title on one line too, and drops escape sequences, bidi overrides and
  zero-width characters from the body.
- **An imported session branch with a line break** is no longer kept.
- **A message kept for a provider switch stays on one line.** The handoff a
  Marshal chat starts with on another provider keeps each of the last
  messages on one line and drops control characters, so a message with a
  carriage return or a Unicode line break cannot open a section that looks
  like the owner-confirmed project memory.

## 0.4.13

### Fixed

- **A test of a function no longer fails the architecture check when the
  function shares its file.** In Auto, a task that only added the test of a
  new function was returned twice and the run paused, because the module's
  file was read as belonging to the first part that names it. A file that
  several parts name now belongs to each of them, so a link to any one of
  them allows the use. A use with no link to any of them is still returned.
- **A return by the architecture check says what is not allowed and what
  to do.** The reason names the file, the use and the missing link, and
  says that rewriting cannot fix a link the architecture does not have.
  A run that stops after such returns says so on the Board ("the
  architecture check returned task … 2 times: …") instead of only
  "reached its rework limit", and its first next step is to tell the
  Marshal.
- **Each architecture revision gets its own review link.** The revision 2 card
  had kept the revision 1 review, which prevented acceptance in that release.
  Each revision now has its own review and link.
- **The architecture card shows review preparation progress.** The card
  prepares its review whenever it opens, including after requirements. It shows
  progress, explains preparation failures and tries again.
- **The Marshal chat opens empty.** Marshal used to send "Hello." into a new
  chat as if you had typed it, with Claude Code, Codex and OpenCode
  (Antigravity opened without it). It now sends nothing: the chat waits for your first
  message, in Auto and in Manual, on a first start, a restart and a resumed
  conversation. The Marshal's briefing still reaches it through the
  provider's own instruction channel.
- **In Auto the Marshal chat keeps up with the run.** The chat could go on
  saying that no worker had started and that a plan decision was waiting for
  you while the Board showed workers running, and it said nothing when the
  run paused. The Marshal is now told when the run starts and when it
  pauses and why, and says so in the chat. The receipt for a plan approval
  no longer reads as "waits for the person's decision" when the plan was
  approved automatically. A run that pauses again for the same reason after
  the Marshal resumed it tells the Marshal to stop resuming and come to you,
  also when the pause counts its returns ("2 times", then "3 times"). In
  Manual nothing is typed into your chat, as before.
- **Reopening Marshal puts the keys back in the chat.** After leaving with
  `q` and Enter, the next `marshal` showed the chat but sent what you typed
  to the Board, which drops it. The keys now return to the open chat.
- **Home no longer asks you to check a provider you did not choose.** With
  Codex chosen as the Marshal, "From you" could ask for a Claude check, then
  for each other installed provider in turn. It now offers the check only
  for the provider you chose; a worker order that really needs another
  provider checked still says so.
- **Every question on the Board shows its keys.** In a 90-column pane
  "Stop everything?" was cut before the key that confirms it. Each quit,
  stop, retry and `y` question now names its keys first, and on the home, a
  page and a focused card a long line wraps onto up to three rows instead of
  being cut. A wrong key on the stop question says which keys do stop.
- **A review is not a stall.** While the Marshal reviewed or checked a task
  whose worker had finished, the Board said "NOT RUNNING · 0 workers" and
  advised a stop and resume for minutes. The header and Now name the step
  ("REVIEWING · top-words in review" in place of "0 workers"), the task row
  says when a result is being checked, and the stall hint waits until no
  Marshal-owned step runs.
- **Manual: nothing is asked after a merged order.** The Board kept "the run
  is done: choose what is next" on From you; a closed Manual run is now shown
  as done and From you says nothing (Auto and the governed edition keep
  their "what next?" card). A memory the Marshal offers to keep is marked
  optional in Manual.
- **Activity shows the latest event.** The home's Activity line showed the
  oldest remembered event (the setup note) through build and merge, and the
  Run page listed the oldest six.
- **Long home lines are read whole.** The Manual next-step line was cut at 72
  characters, the Execution line used internal words, and a paused run's
  footer named an Enter that opens the chat on the home. They are written out
  in plain words.
- **The line after a detach names the command that works.** It said bare
  `marshal` even when that name leads to another installed copy; it now names
  the program you started (its full path when `PATH` leads elsewhere) and
  says to run it in the project folder.
- **Requirements are confirmed once.** After "confirm all" typed in the
  Marshal chat, the Board still showed the same card and its key sent the
  confirmation again. A confirmation in the chat now closes the card.
- **A Manual order is delivered to the branch you are on.** It went to the
  branch that was checked out when the project was set up, while the reply
  said "the work is on your branch"; on a branch with commits of its own
  every build was refused. The order now belongs to the branch your checkout
  is on when you give it, and the reply names that branch (and says so when
  your checkout has moved elsewhere since).
- **A Manual order survives an amend, a rebase or a pull --rebase.** A built
  and merged order could never be delivered once the branch no longer held
  the commit it started from. Its work is now put on top of the branch as it
  is; only a real conflict stops it, and none of the replaced commits comes
  back. Asking to build a task that is already merged says what is left
  instead of "dispatch is paused".
- **A Manual order without files may add new top-level files and folders.**
  A new `Dockerfile` or package folder was returned as out of scope, and the
  reply did not say why. The order now covers the whole project. The one
  thing left out, in any folder, is what configures agents and tools
  (`CLAUDE.md`, `AGENTS.md`, `.mcp.json`, hook and CI folders and the like):
  name such a file in the order to have it changed. A returned hand-in now
  says why in the build reply. Folders with non-ASCII names are in scope too.
- **A Manual merge stopped by a file of yours says which file.** The reply
  carried Auto's "Press Enter to try again" and Git's raw output; it now
  names the files in the way in a plain sentence, also when asked again.
- **"Allow for this session" in the Manual chat covers what you saw.** One
  `A` on a file write allowed every later write anywhere, one fetch every
  host, and `/bin/sh -c`, `env`, `find` or `go run` every later payload. A
  grant now covers a file tool inside the project only (never agent or tool
  configuration), a fetch on that host only, and a plain command by its
  name and subcommand; wrappers and interpreters in any spelling ask each
  time, and so does every Git command that is not a read (`git clean`,
  `git restore`, `git pull`, `git -C … push` included).
- **Typing on the Board cannot run a card.** A sentence that starts with
  `o` focused a waiting card, and an Enter a moment later ran it; "ok"
  dropped a waiting change. The focus that `o` opened now closes when more
  text follows, and the paused card's Enter and the change card's Enter and
  `k` ask first and take a deliberate Enter as the answer.
- **The second `Ctrl+X` must be deliberate.** A held key or a double tap
  stopped every worker, and the question stayed armed without limit. The
  second press now counts only a moment after the first, within ten seconds
  and while the question is still shown; a click answers "keep".
- **Manual: requests from the architecture page are not typed into your
  chat.** A browser Accept, a request from the page and the request for the
  project summary were typed into the provider's own terminal as if you had
  written them. They now wait in the Marshal's inbox, and Activity says the
  Marshal takes them up when you next speak to it. Auto still forwards them.
- **An OpenCode Marshal chat is kept off Marshal's own state.** Like the
  other providers' chats, it is now denied `sqlite3`, `tmux` and Marshal's
  database, knowledge, backups and architecture folders. Nothing in your
  project is denied, in Manual or Auto.
- **The trust-screen helper acts only on the trust screen.** Text shown in
  an agent window that mentioned trust and quoted "No, exit" could make
  Marshal press an arrow key on another menu. It now moves the highlight
  only on the trust question's own menu.
- **Repairing the state folder never follows a link.** On Linux kernels
  before 6.6 the repair changed an entry's mode by name; an entry swapped
  for a link in that moment could change a file outside the folder. It now
  changes the entry through its own descriptor or leaves and names it.
- **The governed edition no longer suggests accepting a task without
  review**, which that edition refuses.

## 0.4.12

### Fixed

- **A Manual task built again keeps the work already merged.** After a
  merge refused it (another task changed the same file), a review sent it
  back, or it moved to another worker, its new build resumed its old copy:
  the change looked like it deleted the merged work and the merge failed
  again. It now starts from the run's merged work.
- **A Manual merge that sends a task back says why.** It answered "the run
  on the Board says why" with nothing there, or failed outright for a
  hand-in nobody reviewed; it now names the reason (for example the file
  another task also changed) and the next step.
- **Asking the Marshal chat for tasks only plans them.** It could turn the
  request into orders that started building at once.
- **One `y` builds again after a Git identity pause.** Once `user.name` and
  `user.email` are set, `y` on the Board builds the task; it used to resume
  the run first and need a second `y`.
- **Accepted Marshal proposals are no longer recorded as rejected.** An
  order or function the Marshal chat ran in Manual mode, and a committed
  memory or contract decision, could show as rejected in the proposal
  record after a restart.
- **The Marshal runs the model you chose on Claude Code and Codex
  everywhere.** A model chosen with `/model select` (or `/claude model`,
  `/codex model`) reached the chat you open, but not a chat Marshal started
  or restarted by itself, nor the Marshal's own review and planning turns,
  which ran the provider's default. They now run the chosen model too.
- **An OpenCode Marshal chat gets its model, its Marshal tools and its
  instructions.** OpenCode 2.x joined its shared background service, which
  ignores the launch's configuration: the chat ran another model and had no
  Marshal tools. It now runs on its own server. Marshal also reads OpenCode
  2.4's new session export again, so the chat's conversation is kept.
- **Switching the Marshal back keeps the conversation.** Switching the
  Marshal to another provider and back resumes the earlier conversation of
  that provider, and a provider that takes over is told the last messages
  in its hidden instructions, never as your message.
- **Claude Code's first "trust this folder" screen no longer has "No, exit"
  ready.** In the default edition Marshal moves the highlight to "Yes" in the
  windows it opens; you still confirm with Enter.
- **`marshal mcp status` no longer probes port 8080.** Another program may
  own that port, and the status then reported its answer as Marshal's. It now
  lists the provider connections and probes an HTTP server only at the
  address you give with `--endpoint`.
- **Plain words typed on the Board no longer stop or change anything.** Every
  letter on the Board is a key, so a sentence typed while the Board had the
  keys acted on its first letter: "quick question?" quit Marshal and closed the
  Marshal chat, "make the architecture" changed the Marshal, a sentence
  starting with `y` did the From-you step, a digit opened a view. Every
  letter and digit on the Board now waits a moment; when more typing
  follows, no key acts and the Board says how to write to the Marshal (`s`,
  then type). A sentence typed straight after `s` keeps its `s`. A single
  key works as before, a moment later; `Esc` or `Backspace` in that moment
  takes it back.
- **A slow first letter no longer acts on the Board either.** A sentence
  whose first letter came slowly ("q", a pause, "uick question?") could still
  quit, `y` then more text merged or resumed, and typing in the "Who
  plans?" or the first-run picker chose a Marshal ("ok", Enter; "2 more").
  A sentence starting with a space opened the action palette and its Enter
  ran the entry its words matched; `w` on the paused card set the run to
  resume. Now `q` always asks (with nothing open, `Enter` a moment later
  quits), `y` and `w` on the paused card ask before their step (`Enter` a
  moment later does it), `Space` opens the palette a moment after it is
  pressed (`Ctrl+K` at once), and in a picker a digit only moves to its row
  and `Enter` chooses; typing there chooses nothing.
- **The Board pane shows only this project's Board.** Every project shares
  one tmux server, and some tmux commands named this project's session by a
  name another session could match, or asked the server for "the current
  pane", which is whichever terminal was used last: another project's Board
  could appear in this one. Those targets now name this project's session
  exactly, and a pane is used as the Board's only when it is in this
  project's session.
- **A question about a step goes when the step does.** When From you moved
  on to the next step, a question `y` asked about the old one stayed open in
  the footer; it now clears.
- **Worker counts agree.** The Run page counted every task the run still
  called dispatched, so a worker whose window was gone showed there while
  the header said fewer workers; both now count the live workers.
- **The doctor names what others can still write after a repair.** Opening
  Marshal tightened the state folder but never looked inside task checkouts
  and checkpoints, so entries there could stay writable by other users while
  the doctor said nothing. Now the write bits of others are taken off task
  checkouts too (their other modes stay), and the doctor names anything
  still writable that Marshal keeps as it is (a checkpoint's modes are part
  of its digest; a hard-linked file may live outside the folder).
- **`q` asks before ending an open run.** While a run is open, even when it
  only waits for you (a task to review or merge, a Manual run between
  orders), `q` asks first: `Enter` or `d` detaches, `s` then `Enter` stops
  everything, `Esc` stays.
- **`Ctrl+X` in the Marshal chat belongs to the chat.** It is OpenCode's own
  leader key, and pressing it (or `Alt+X`) in the chat or a worker window
  stopped every worker at once. Those keys now stay in the window they are
  typed in. On the Board, `Ctrl+X` asks first; a second `Ctrl+X` stops all
  workers.
- **Manual mode no longer says the run stopped when a review sends a task
  back.** A returned task is your turn (From you offers to build it again),
  not a stopped or stalled run. After a restart the Marshal is no longer told
  to resume a review by itself.
- **A refusal while a step runs no longer suggests `/marshal stop`.** It now
  says to wait (`/marshal status`); the Marshal read the old hint as its next
  step and stopped work nobody asked to stop.
- **The Manual tasks stage saves its task list.** It failed every time with
  "invalid architecture part" when no architecture was accepted. A name in
  a task's architecture parts that is not a part id is now dropped, and the
  planner is told what that field holds.
- **A step started from the Marshal chat that fails later says why.** The
  reason now goes to `.marshal/logs/tui-errors.log` and the Activity instead
  of the step just going quiet. Nothing is typed into your Manual chat.
- **The final check on agy can read its evidence.** It failed every time with
  "read_file permission denied", so finished work never reached `main`. agy
  now gets the evidence folder as Claude already did.
- **A missing Git identity is reported once.** The pause names both
  `user.name` and `user.email` when both are missing. In Manual mode a build
  ordered after you set them (in the chat or with `/marshal build`) starts
  the build; no separate resume is needed.
- **The Manual architecture card no longer promises automatic work.**
  Accepting records the architecture; nothing starts before your next order.
- **An Antigravity Marshal knows its Marshal tools are attached.** It no
  longer refuses the first order saying the tools are missing.
- **The chat title keeps the slash in an OpenCode model name**
  (`opencode/deepseek-v4.1-flash-free`).
- **From you names the next merge after the first one.** After a merge in a
  Manual run, accepted tasks waiting to merge showed "From you: nothing".
- **Board times are in local time.** The Run view no longer mixes UTC and
  local times.
- **Switching from Manual to Auto never leaves the free chat running
  unconfined.** A chat whose MCP connection was down, or that was restarting
  or still starting, was not restarted; a launch in flight during the switch
  could keep the Manual settings; and a chat whose pane could not be closed
  kept running free. Every such chat is now restarted, and one that cannot be
  stopped gets no more messages and is watched by the plan-only guard until it
  starts again.
- **Codex in Manual keeps your own approval and sandbox settings (default
  edition).** The Manual Marshal chat started Codex with `approval_policy` set
  to on-request and `sandbox_mode` to workspace-write, overriding your
  `~/.codex/config.toml`. It now adds neither, so it asks and runs exactly as
  `codex` does when you start it yourself. Auto and the governed edition are
  unchanged.
- **The docked chat's A answer works outside a run in Manual (default
  edition).** It was recorded as "allowed once", so every later tool call
  asked again. It now allows the tool (a shell command by its first two words)
  for the rest of the chat session, like the provider's own "always allow".
  A Git commit, push or history change, and a command that chains or wraps
  others, still ask each time: an earlier "allow for run" no longer lets
  later commits through without you. Grants end when the chat restarts.
- **Manual no longer types setting changes into the chat (default
  edition).** A changed setting or execution preference started a model turn
  you did not type (in the provider's terminal such a turn counts as yours). It
  now goes only to the Activity and the Marshal's inbox; no runtime notice
  reaches a Manual chat. Requests from the architecture page are still
  forwarded.
- **A Manual build with an unchecked worker provider says so (default
  edition).** The build still starts with no check first, and the Activity
  now names the provider that runs unchecked and how to check it.
- **An order without files leaves tool configuration alone (default
  edition).** Its default scope no longer takes `.mcp.json`, `opencode.json`,
  `.vscode`, `.husky`, `.githooks`, `.envrc` and similar files that the next
  chat, editor or Git hook loads and runs; name them in the order to change
  them.
- **A Manual order builds after your branch moved (default edition).** A
  build asked for after your own commit, or after another order delivered,
  was refused with "approved delivery base changed"; this hit an order not yet
  built, a rebuild, and the later tasks of a `/marshal tasks` run. It now
  starts, and the merge brings your branch in. Only a branch that no longer
  holds the order's starting commit is refused, in plain words. Auto and the
  governed edition keep the check.
- **Editing CLAUDE.md, a CI workflow or `.claude/` settings no longer blocks
  Manual orders (default edition).** Every open order's build, merge and close
  stopped with "governing files changed unexpectedly" until the file was put
  back, and the integrity monitor raised an alert. In Manual these files are
  yours to change; Auto and the governed edition keep the check.
- **In Manual the Marshal chat is as free as the provider's own CLI (default
  edition).** It no longer starts read-only: Claude keeps its shell and its own
  permission prompts, Codex runs in the project with its own approval
  prompts, and OpenCode and agy keep theirs. Plain orders ("fix this line",
  "run the tests", "commit", "push") are done by the chat itself; a worker,
  task or MARSHAL function is used only when you ask for one. A commit or edit
  you allow is no longer refused for being outside a run. Auto mode and the
  governed edition stay confined as before.
- **Manual no longer types instructions into the chat (default edition).**
  The plan-only guard does not watch in Manual (no "do not implement" notice,
  no keep/undo card), decision requests wait in the Board inbox instead of the
  chat, a reopened run with a hand-in no longer sends a JSON "resume" nudge,
  and closing a run shows only the What next card. A close without the final
  check is no longer called "verified".
- **Your next step in the same docked-chat turn is no longer refused.** A
  notice that arrives while your own turn runs now waits for it to end, so a
  "merge and close, then check" request no longer stops halfway with an
  owner-authority refusal.
- **Ctrl+C clears what you typed before it stops a running command.** With
  text in the composer or an overlay open, Ctrl+C clears or closes that; only
  the next press stops the running build, review or merge, and Activity says
  so.
- **A chat review that takes a while no longer fails in the Marshal.** A step
  you order in the Marshal chat (build, review, merge, plan and so on) now
  answers before its tool call times out: the Marshal hears that the step
  still runs instead of a connection error, and the step carries on.
- **An order whose build could not start is not added twice.** Its task is
  saved, so the order now counts as done: the Marshal is told why the build
  did not start and to build that task, instead of ordering it again.
- **OpenCode as the Marshal can review and plan.** Every review, planning,
  task-draft and architecture turn failed with "unsupported Marshal MCP
  provider" before OpenCode started. They now run with Marshal's read-only
  tools. Which providers may review, verify or run the final check is
  unchanged.
- **The Marshal reviews on the model it chats on.** The model you chose for an
  OpenCode Marshal, and Gemini 4 Neon for an agy Marshal, now also run its
  review, planning and draft turns, not the CLI's own default.
- **An architecture ordered in the chat gained a decision card.** That release
  offered terminal acceptance with `o`, then `Enter`, and `Enter` again a
  moment later.
- **The former terminal Accept was bound to the displayed review.** A revision,
  builder or design change between the two Enter presses caused a refusal.
  The accepted design digest came from the first Enter. The card offered
  acceptance once a review was open.
- **The Blocked screen no longer suggests a recursive `chmod`.** For the
  `.marshal` permissions it now prints `chmod 700 .marshal`. A recursive
  `chmod` changed the saved checkpoints and made every rollback fail.
- **A file Marshal cannot change no longer blocks the project.** An entry in
  `.marshal` owned by another account (for example from an earlier `sudo` run)
  or hard-linked, that nobody else can write, now makes the permissions check
  DEGRADED with a fix that works, instead of blocking every launch.
  `marshal doctor` also names parts of `.marshal` it could not inspect, fails
  when the folder's own mode is not exactly `0700`, and a socket left `0777`
  is restored to `0600`.
- **agy as the Marshal: one limit rule everywhere.** When a Gemini reading
  taken after agy's cooldown shows room, the Board and the launch check no
  longer call agy limited while the picker offers it. A cached reading now
  keeps the time it was read, so an old reading cannot outweigh a newer limit.
  With no figures, agy is not offered as the Marshal while Gemini 4 is spent.
  When agy offers no Gemini 4 Neon model, the Activity says the chat runs
  agy's own default model, and the chat does not start while every agy model
  family is at its limit.
- **Re-enabling telemetry while offline keeps the old opt-out.** It is sent at
  a later start, on its own, to the Cloud that registered the old identity.
- **Choosing the work mode on a new project.** The first Shift+A or Shift+M
  now sets the mode at once, even while the "Who plans?" picker is open.
- **The chat starts in the mode you chose.** On a new project the Marshal chat
  waits for the work-mode choice and starts briefed for it. Choosing or
  changing the mode restarts a running chat with the new briefing; the change
  is no longer typed into the chat as if you had written it.
- **Manual orders reach your branch without an architecture.** In Manual mode
  (default edition) an order can be built, reviewed against its own
  acceptance criteria, merged and delivered without an accepted architecture
  or project contract. Reviews no longer stop with a pending-context code or
  an empty result.
- **A build that cannot start says why.** When anything stops the build, the
  Marshal is told the reason and what fixes it, and the Board names it under
  From you, with `y` doing the fix. While a Manual run
  waits for you, the Board says YOUR TURN and names the next step (build,
  review, merge or close) instead of "nothing" or "unknown".
- **The architecture card shows the review link as text.** This release also
  introduced terminal acceptance, superseded by Web Board-only acceptance.
- **The Marshal is no longer asked to decide the architecture.** Only you
  accept it, so the request is no longer typed into the Marshal chat as a raw
  "Decision request", is not sent again and again, and is never recorded as
  "declined" when you declined nothing. Your Accept applies it directly.
- **A decision is not pasted into the chat again and again.** When the
  Marshal has not answered a request yet, it gets a one-line reminder under
  the same id instead of a new copy of the whole request (the last try
  repeats the request in full, under that same id).
- **`o` always acts on the Board.** It opens the card of the Inbox row you
  selected, and with no card it says so; it no longer types "o" into the say
  line. *From you* offers "o decides here" only when there is a card to decide.
- **No more "That card is gone; Esc goes back."** When a card you were
  looking at is settled elsewhere, the Board goes back to Home by itself.
- **OpenCode and Antigravity open as the Marshal in their own interface.** In
  the default edition their Marshal chat no longer fails with "read-only launch
  settings failed"; it starts under the provider's own permission modes.
  In Auto, unlike Codex and Claude Code, Marshal does not make these two
  read-only: their edits and shell commands follow the provider's own
  settings, and the plan-only guard shows any project change afterwards as a
  decision to keep or undo. The governed edition keeps its read-only
  requirement.
- **Antigravity can lead while one model family is spent.** agy's limits are
  per family. The pickers now judge agy by Gemini, the family its Marshal runs
  (Gemini 4 Neon, high effort, medium when high is not offered), and label the
  row with the family. agy is no longer shown out of limit because "Claude and
  GPT" is spent.
- **A refused choice says why.** Choosing an out-of-limit provider in the
  launch picker or the `m` picker keeps the picker open with the reason and the
  reset time, and the key line no longer offers to keep that provider.
- **OpenCode runs the model you chose.** OpenCode's terminal interface takes no
  `--model` flag, so the model now goes in OpenCode's per-launch configuration.
  `MARSHAL_OPENCODE_MODEL` now reaches the Board that `marshal` starts.
- **The working Marshal is not "not checked yet".** Once the Marshal's chat
  has answered on a provider, Home and `marshal doctor` no longer call that
  provider unchecked (OpenCode: in the default edition, once it has called a
  MARSHAL tool). A final check that waits only for a provider you have not
  checked yet is now a setup step (DEGRADED), not a failure that stops the
  Board from opening.
- **An older provider cooldown no longer hides agy's Gemini room.** A newer
  Gemini reading with room keeps agy choosable as the Marshal; a newer
  cooldown is shown as agy's own limit and reset, not as Gemini's.
- **Loose permissions on `.marshal` are fully repaired.** After a recursive
  `chmod` made the state folder readable by others, opening Marshal restored
  only the folder and its database, so the Marshal's tools failed to connect
  and the architecture card disappeared. Marshal now makes its own state in
  `.marshal` private again (task checkouts and checkpoints keep their modes),
  without following links or touching other users' files, and says in
  Activity what it restored. `marshal doctor` checks
  the whole folder and names what is open to others, instead of passing.
- **Stop everything stops everything.** `q` then `s` could leave the Marshal,
  its chat and a provider window you opened (such as `F9` OpenCode) running.
  They now all close.
- **Quit says what is really running.** `q` says "Work is still running" only
  when a worker or command runs. An open provider window you started is named
  as such, and a run whose tasks only wait no longer counts as work.
- **No stale "Detached" line.** After a detach and a return, the Board's footer
  no longer shows the old detach message; Activity notes the detach once.
- **Board keys act on the Board.** A letter is never typed into the line to the
  Marshal unless `s` opened it. `o`, `q` and `w` work from the views too, and a
  key that does nothing where you are says so.
- **`w` leaves no spare Web Board link.** `w` showed a second one-use link in
  the footer on every press, one that stayed valid until used. It now makes
  only the link your browser opens; the footer names `/marshal web copy` for
  another screen, and shows the link only when the browser could not take it.
- **The `.marshal` permissions notice prints names safely.** A file name in
  `.marshal` holding a terminal escape, a carriage return, a direction
  override or bytes that are not UTF-8 is shown quoted with escapes and cut
  when long, in the Board's notice and in `marshal doctor`; the notice no
  longer offers a `sudo` command to paste.
- **A sentence typed on the Board stops nothing.** Text typed or pasted while
  the line to the Marshal is closed ran letter by letter as Board keys: `q`
  quit or asked, the next `s` stopped everything, `x` stopped a paused run.
  Now only a single, deliberate key press acts: typed text is dropped and
  cancels any question a key asked, and `y` and `q` do nothing when a letter
  follows at once; so do `a`, `w`, `m`, `t`, `g`, a letter answering the
  Marshal's question and `x` releasing a hold. Every stop and accept takes
  only `Enter` as its answer, pressed a moment later: stop everything is `q`,
  `s`, `Enter`; stop the run is `x`, `Enter` (a second `x` no longer stops
  it); an inbox allow or deny is `a` or `d`, then `Enter`; the guard's undo is
  `u`, `Enter`; and the palette's quit and stop-all-workers ask first. An
  `Enter` that comes too soon says so instead of a bare "Not accepted", and
  the prompts say to wait a moment. The `Enter` that ends a word typed on
  the Board is typed too: "do" then `Enter` no longer focuses the paused
  card with its `o` and runs the card's action. `j` and `k` pressed quickly
  are navigation, not typing, and never keep the Board's keys locked. A
  key that acts a moment after you press it no longer acts after `Esc`, an
  arrow, a click or a change of view. With the Marshal chat open, `q` asks
  before it ends the chat. `/` still opens the command line when a command
  is typed in one go.
- **Enter on a page row shows the row.** On the Run, Inbox and Readiness pages,
  Enter shows the selected task, worker, approval or check in full instead of
  moving the keys to the chat unseen.
- **Readiness rows select one at a time, and `v` checks.** Rows that share a
  label (one Workers row per provider) were all selected at once; `v` now
  checks the provider on the selected row, as the row says.
- **Telemetry opt-outs are kept.** `MARSHAL_CLOUD_ENDPOINT=off` and
  `MARSHAL_NO_UPDATE_CHECK` set when you run `marshal` now reach the control
  centre inside tmux, even when a tmux server was already running. Installing
  with `MARSHAL_CLOUD_ENDPOINT=off` now saves telemetry as disabled, so later
  starts stay off. Turning telemetry off no longer sends an installation that
  was never registered, and an opt-out that could not reach the Cloud is sent
  at a later start instead of being lost.
- **The Board's Docs link opens the docs index** (`/docs/`) instead of a page
  without styles.

### Changed

- **Manual worker orders no longer wait for each other (default edition).**
  Each order the Marshal chat places is its own run, so the next order is
  taken while earlier ones build, wait for you or were never reviewed, and
  their builds run side by side. A review, merge or other function on one
  order does not wait for another order's build or review either. Before, an
  order was refused until the previous one was reviewed or accepted, or while
  a build ran. `/marshal stop` still stops them all. A step asked for on an
  order whose own build or review still runs answers at once that it is still
  running. A Marshal switch asked for during a review waits for it.
- **Merge puts an order on your branch (default edition).** `/marshal merge
  <task>` (or "merge order-1" in the chat) accepts a hand-in nobody reviewed,
  records that acceptance as one without review, and delivers the run at once:
  review and `/marshal close` are optional. The delivery lands on your branch
  as it is now, even when it moved since the order started (your own commits,
  another order delivered first) or has uncommitted changes Git can keep; a
  branch that changed the same files stops it, says so and changes nothing;
  merging the task again retries it.
  The Board's **From you** line names the merge as a built order's next step,
  and the Web Board offers **Integrate** on a hand-in.
- **Orders may be plain language (default edition).** Only what to do is
  required. A missing title, acceptance criterion or check is filled in; an
  order without files may change any top-level file or folder the project
  tracks except governance, CI and agent instruction files; an order without
  a check builds without running one instead of an invented check.
- **No provider check before an order's build (default edition).** A worker
  provider MARSHAL never checked no longer costs a model call before the
  build, nor refuses it: the build starts in reduced mode, as the provider's
  own CLI would, and the decision record says so. The governed edition and
  Auto mode keep their checks and gates.
- **Plain-word Manual results.** Build, review, merge, check and close answer
  with what happened and the next step, never a bare code.
- **Help lists the Manual keys.** `?` lists Shift+A / Shift+M and the Manual
  commands; `/marshal` in Manual lists `/marshal close` and `y`, and the
  Marshal suggests only commands that exist.
- **No browser tab opens by itself.** The Board no longer opens the Web Board
  in your browser at start (turn it on with `/marshal settings web-auto-open
  on` or `MARSHAL_WEB_OPEN=1`), and when the Marshal prepares the
  architecture it no longer opens it either: `a` opens it, `o` accepts it.
  `w` opens the Web Board.
- **Choose OpenCode's model from Marshal.** `/model select opencode <model>`
  saves the model for the project after checking that OpenCode offers it.
  `/opencode models` marks the free models and shows the model in use, and both
  pickers show it on the OpenCode row.
- **"Tasks" in OpenCode go through Marshal.** In the Marshal chat and in
  OpenCode sessions opened from the Board, OpenCode's own subagents are off
  for that launch unless your own OpenCode configuration allows them. A plain
  OpenCode session is told that Marshal's functions run in the Marshal chat.
- **Fewer telemetry contacts.** `marshal version`, `help`, `status`, `doctor`,
  `update`, `legal` and the MCP server that providers start no longer report a
  start. The Cloud client uses `HTTPS_PROXY`/`HTTP_PROXY` when set and never
  follows a redirect.
- **Workers get clearer task instructions.** Each worker is told to run the
  task's checks itself before it finishes and not to call the task done while
  one fails. It is told to stop and say what blocks it instead of guessing, to
  stay inside its own worktree and away from secrets, and to end with a short
  report: files changed, checks run, how each criterion is met, and what is
  not done.
- **Rework starts from the real failure.** When a task comes back, its worker
  now sees the output of the checks that failed on the last attempt, not only
  the reviewer's summary.
- **Reviews look for defects.** Reviewers check every criterion against the
  diff and the check results, and each reason for returning work names the
  file and line or the check, what is wrong, and which criterion it breaks.
- **Plans name what workers need.** The Marshal is told that a worker sees
  only its own task, so each task must say where the code lives, which
  contract it keeps, and use the project's own build, test and lint commands
  as its checks.

## 0.4.11

### Added

- **Manual work mode.** A new project asks once: Shift+A for Auto, Shift+M for
  Manual (or the Auto/Manual buttons on the Web Board's Home). In Manual,
  nothing starts on its own: every stage waits for you. The governed edition
  still requires review and a passing final check.
- **Give orders in the Marshal chat (Manual, default edition).** The chat works
  like a normal coding assistant: say what you want, as many times as you
  like. A code change becomes one approved task and a worker starts on it at
  once; a second order joins the same run. Asking for one MARSHAL function
  (requirements and design, architecture, tasks, build, review, merge, final
  check, close) runs just that function, with no earlier stage needed.
- **Several workers on one provider and model.** Two or three OpenCode agents
  can run on the same model at once, sharing one sign-in while each keeps its
  own session, state and socket.
- **Mouse, keyboard and touch in every architecture diagram**, on the review
  page and the Web Board: wheel scrolls, Shift+wheel scrolls sideways,
  Ctrl/⌘+wheel or a pinch zooms (25%–400%), drag pans, and −, +, Fit and 100%
  buttons. Click an element to light it and its connections and see its
  details; Esc or a click on empty space clears it.

### Fixed

- Workers no longer refuse a scoped task because no architecture is recorded.
- A build that changed nothing is reported as such, with the worker's reason,
  instead of "Build finished".
- An unchecked provider is named in plain words, with how to check it, instead
  of `CONST_ALLOWED ()`.
- A running build shows as running: worker count, busy lane, task building.
- Long Manual stages and their replies are no longer cut off by the two-minute
  command limit.
- Errors show their plain cause on screen, not only in the log.
- The first architecture review ignores Git-ignored runtime folders, includes
  untracked source, and names any unreadable folder that blocks it.
- Architecture errors show the real cause instead of "no runtime is attached".
- The structured chat can open architecture reviews and receive your browser
  acceptance; questions it writes to the proposal folder reach the Board.
- Marshal restores owner-only permissions on its own state folder and database,
  so a recursive permission change no longer stops the chat's tools from
  connecting.
- The planner never asks you to change permissions or use sudo or pkexec.
- The terminal Board's process ends when its tmux pane or session goes away.
- OpenCode: retry-after headers are honoured, a partial hand-in no longer pauses
  the run, and failures keep their classification without raw provider output.

### Changed

- The Marshal chat opens in the provider's own interface (Claude, Codex, …) by
  default; `/view chat native` selects the structured chat.

## 0.4.10

### Changed

- **The default edition no longer wraps coding agents in Marshal's own OS
  sandbox.** Codex, Claude, Antigravity and OpenCode each run inside their own
  sandbox and permission modes. The Codex planner writes only to its plan and
  proposal directories. Codex workers start in the task worktree and run in
  Codex's `workspace-write` mode. Claude workers use `acceptEdits`. The governed
  edition keeps Marshal's confinement.

### Fixed

- **Codex works as the Marshal on macOS.** Codex used to fail at start with
  `sandbox_apply: Operation not permitted`, because macOS refuses a sandbox
  inside a sandbox.
- **A crashing Marshal chat no longer restarts forever.** After three fast exits
  the chat stops, shows the last error, and offers a retry. The header no longer
  says `live` for a dead chat.
- **A message is no longer lost when the chat fails.** Marshal keeps it pending
  and restores it when the input is empty.
- **Enter on the Board opens the Marshal chat**, as its label says. F11 focuses
  an open chat, or opens a dead one again.
- **`marshal serve` binds with a long home directory path.** Marshal falls back
  to a short private socket directory and reports the host as running only once
  the socket is bound.
- **`marshal doctor` reports the real RAM on macOS** and shows the real error
  when a Git or worktree probe fails. A missing bubblewrap no longer lowers the
  verdict on macOS.

## 0.4.9

### Fixed

- **Coding agents reach their APIs again on macOS.** The worker sandbox denied
  every outbound Unix socket except Marshal's own, and macOS resolves host names
  through the mDNSResponder socket, so the Marshal chat and every worker failed
  with `Can't reach the API server (ENOTFOUND)`. That one system resolver socket
  is now allowed; workers cannot replace it, and every other Unix socket stays
  denied.

## 0.4.8

Richer architecture drafts, Technical/Logic/Hybrid architecture review with
findings on the drawing, and fixes found by starting Marshal on a new project.

### Added

- **Technical, Logic and Hybrid modes in architecture review.** The acceptance
  page now matches the Web Board's Architecture workspace: **Technical** opens
  by default in the roomy diagram, **Logic** shows actor lanes and state
  machines, and **Hybrid** links lifecycle steps to their blocks. **Accept**
  stays in the Technical view of the proposal being accepted.
- **Findings on the architecture drawing.** Severity-coloured badges mark
  findings on blocks, connections and areas and open an anchored popup with
  redacted evidence. Blocks carry a function-status dot, and the roomy view adds
  zoom controls (`Ctrl`/`Cmd` + wheel) and a minimap.
- **Project work-mode setting.** Each project stores a `work-mode` setting
  (`auto`), locked while a goal, draft, run or standalone worker can still
  progress. Existing projects stay on `auto` with no schema change.

### Changed

- **The Marshal drafts architectures with areas, logic and lifecycles.** Before,
  it drafted only components and connections, so the owner was asked to accept
  the old style of architecture. Lifecycle and logic changes now show in the
  review, history and comparison before Accept. Old contracts keep their digests.
- **The roomy layout is the default for every review link.** **Classic layout**
  stays available from the page or with `?layout=classic`.

### Fixed

- **The first architecture review opens on a new project.** `marshal
  architecture serve --proposal` no longer stops with
  `REQUIRED_CONTEXT_REVIEW_PENDING` when no architecture has been accepted yet,
  and makes no model call when the page needs no translation.
- **Worker setup failures are recorded as failed runs**, and their reservations
  are released.
- **Runtime state tracked by Git is refused.** Marshal stops before reading
  project state when Git tracks files in its runtime directory, and refuses a
  symlinked `.git` entry.
- **Task names cannot collide with integration worktrees.** A task named
  `integration` (in any case, with or without a revision prefix) is refused.
- **`marshal memory list` hides withdrawn records**, an invalid `--kind` lists
  the valid kinds, and the help and recall docs match the commands.

## 0.4.7

### Fixed

- **The Marshal can submit its decisions again.** The Marshal's own MCP relay was
  missing from the worker socket allowlist, so a decision such as denying a memory
  request failed with `connect: permission denied`. Each relay socket is now granted
  to the confined provider it serves while it is open; requests still need the
  relay's private capability.

## 0.4.6

### Fixed

- **Coding agents reach their APIs again on Linux.** Since 0.4.4, workers and the
  Marshal chat ran without network access, so every provider failed with a DNS or
  connection error. Workers now share the host network while host Unix sockets stay
  confined, and name resolution works inside the worker boundary.
- **The Marshal chat no longer gets stuck behind an unconfirmed message.** On resume,
  a saved message the provider already received is closed automatically. A new
  message goes through even when an earlier one is uncertain; the earlier one is
  not resent, and the chat says so in one line.
- **Runtime requests to the Marshal are shown as a short line,** not raw JSON.
- **Greetings and one-word replies are no longer saved as memory candidates.**
- **`marshal update` works when the GitHub API limit is used up.** It reads the
  latest release from the release page instead of stopping.

## 0.4.5

### Fixed

- **The installer no longer depends on the GitHub API.** When the anonymous API
  limit is used up, the installer reads the latest release from the release page.
- **`marshal doctor` reports bubblewrap correctly.** The namespace probe no longer
  runs nested inside the worker boundary.

### Changed

- **`marshal serve` says it is running** and how to open the Board, attach and stop.

## 0.4.4

### Changed

- **Detached execution host.** `marshal serve` owns the project lifecycle independently of any terminal: it admits runs, keeps recovery polling, and serves the Web Board while detached. `marshal tui --serve-host` attaches to that host as a client; closing the TUI leaves the host and Board running, and Board decisions continue. Operator socket mutations and one-use Board links are enabled only after the runtime worker-socket exclusion proof passes; until then observation stays available but mutations and links are refused. The legacy in-TUI runtime remains the default; `--execution-host` selects a shared execution host inside that legacy mode.
- **Readiness reflects the checks.** Before the first probe the Board says checking;
  missing access, unavailable tools and unknown capacity show a reason instead of ready.
- **Updates ask first.** Installation shows the current and target versions and needs
  confirmation. Unsafe or incompatible releases are refused; a failed installation
  leaves the existing binary in place. Running sessions keep their original build.
- **First launch explains setup before changing the repository.** The prompt shows
  the files and commit, the workers' starting point, host execution and telemetry.
  Declining leaves the repository unchanged; unattended setup needs explicit consent.
- **Detach and quit are distinct.** Leaving an active Board offers detach by default
  or stop everything. Detach and closing the terminal leave work running; reopen
  the project to return.
- **Task states follow an enforced transition table.** Invalid moves are refused
  rather than silently skipping review or reopening completed work.
- **Web card actions identify the decision.** Buttons carry a typed action bound
  to the card shown; stale or repeated decisions are refused.
- **Architecture findings sit on the diagram.** Parts, connections and areas open
  in-place popovers with severity, status, source and file evidence. Filter by
  severity or show only problem places, without leaving the drawing.
- **A consistent Board style.** Navigation, cards, tables and controls share the
  same visual language across the Web Board, including narrow screens.
- **Structured chat comes first.** Qualified providers use structured messages and
  correlated replies, with terminal paste as fallback. Pending messages survive
  restart without automatically resending an uncertain delivery.
- **Any qualified provider can perform the final check.** A different implementing
  family is preferred; a fresh session, observed model identity and evidence bound
  to the exact commit are required. Pin a family with `final-provider`, or keep
  `any`. If no provider qualifies, the run pauses with the reason.
- **Roomier architecture review.** The browser review opens with more space for
  nested parts and routed connections, keeping labels readable.

### Fixed

- **Recovery across interrupted merges and closes.** Crash-recovery tests cover
  interruptions around durable merge and close steps, including an advanced target
  branch and a partially updated checkout. Recovery checks recorded evidence
  before completing the operation or refusing unsafe continuation.
- **More stable tests.** Terminal and worker-launch tests wait for observable
  readiness rather than relying on fixed delays.

## 0.4.2

### Fixed
- An architecture draft that left `contract.project` out was refused as "the project changed while this was being read", so the Marshal re-read and resubmitted in a loop that could never pass (seen live: fifteen identical retries). A draft without `contract.project` is now bound to the project it was sent from, and one naming another project is refused with the exact value it must carry.

## 0.4.1

### Changed
- Every plan, Standard and ULTRA, gets an independent cross-review of each hand-in and a final independent check: by another provider when one is free, otherwise by a fresh session of the same one. When no reviewer or checker is available the run pauses with the reason.
- The accepted architecture is carried into the work: each worker's brief includes its part of the architecture, every review must say whether the code conforms (or list file:part mismatches), and a new source file added outside every part sends the task back (default edition).
- The independent design review runs from Marshal itself (MCP `marshal_design_review`), not from the Marshal's own shell.
- The README leads with the Web Board and what you get.

### Fixed
- Every Codex review failed at once, so runs stopped after the first hand-in: the review schema was not valid in strict mode. A test now checks every model output schema.
- A reopened project showed "No run yet"; it now shows the last finished run read-only.
- A review left pending by a restart now resumes, and a run in review that does not move becomes a needs-you item.
- Web Board: the requirement lines show on the card; a question the Marshal asked in chat, or its answer to your change request, wins over the architecture card; the Now timer restarts when the state changes; a stopped run shows its cause.
- Architecture view: every part sits inside its column, and every column has a label; a revised architecture keeps its revision number.
- A provider is reported signed out only on that provider's own evidence (Claude Code inside a Codex sandbox was reported as signed out).
- A refused live contract recovery is logged once, not on every poll.
- Telemetry from an installation the cloud no longer knows is refused with 404, so the client registers again (server side, deployed).

## 0.4.0

### Changed
- The terminal Board is one short home screen: the project and state, **Now** (what is happening), **From you** (nothing, or the one thing that needs you) and **Web** (where the Web Board is), with the keys `⏎ chat`, `w web`, `s say to the Marshal`, `q quit`. The plan, lanes, tasks, workers, activity, steps, requests, readiness checklist and the cards' details are on the Web Board, which is now the full interface.
- `Enter` always opens the Marshal chat. A safe step (retry a stuck task, move it and continue, resume, confirm the requirements) gets `y`, named on the From-you line; a second `y` within two seconds does nothing. A decision with authority (allow or deny, a gate, the plan, the architecture, changed files, a change of goal, stopping the run) is made on the Web Board: the line says `open the web to decide (w)`.
- The Web Board starts with the Board and opens in the browser where there is a display (`MARSHAL_WEB_OPEN=0` keeps it closed). Each open (at start, `w`, `/marshal web`) uses a fresh one-use link. The link is never on the home screen; the footer shows it only where no browser can be opened (no display, or `/marshal web` could not open it).
- *From you* says when the Marshal asked you something in its chat and waits (`⏎ open chat`), on the Board and on the Web Board.
- `/task-model <task>` changes the model a task runs on (it was `w` on a task row).
- A reviewer or the final check is independent when it is another agent with a fresh context: a separate session started clean, with no shared conversation and no worker's session resumed. It need not be a different provider. Marshal prefers a provider that did none of the run's tasks; otherwise the same provider (for example Claude Code) checks in a new session, and the evidence records the session and the fallback. A checker that reuses a worker's session, or the Marshal's own, is refused. No provider is kept off worker tasks any more, and a run whose tasks Claude Code did no longer pauses with "Claude Code did this run's tasks, so it cannot check them".

### Fixed
- Keys typed while the first-run Marshal picker is open go to the picker, not to text left in the composer.
- macOS: workers' Marshal MCP server (`marshal mcp relay`) exited at once with "MCP relay already active: operation not supported", so a worker's Marshal MCP server never started. The relay now locks its private directory where a FIFO cannot be locked, and handles macOS FIFO EOF and write behaviour.
- macOS: `marshal update install` refused with "release binaries are built for Linux"; it now installs the darwin release archive, verified against `checksums.txt` as before.
- macOS: with `marshal daemon` running, every command that talks to it (`marshal status`, `tasks`, `events`, `logs`, …) was refused ("local socket peer authentication refused"). The runtime socket now reads the peer's UID with `LOCAL_PEERCRED`.
- macOS: workers started from the Board failed at once with "worker terminal transport unavailable on this platform", so no task could run on a Mac. The worker terminal now works on macOS, and the pause no longer claims the computer needs Linux amd64 when the cause is something else.
- Accepting the architecture in the browser was refused with "Open the Marshal chat in your terminal" when Marshal was started from inside a Claude Code session: the Marshal chat inherited that session's markers, so its transcript was not saved and its session was unknown. The chat now drops them, a live chat is bound by its proposal connection, and the refusal says what is actually missing.
- After a browser Accept the Marshal was never told: the note went to `.marshal/inbox/marshal.md` while the Marshal was briefed to read its provider's file. The briefing now names the runtime inbox, and the wake-up says where to read.
- A message pasted into a Claude Code chat whose input box was taller than the pane stayed unsent, and blocked every later notice. Marshal now recognises a clipped input box and submits its own paste, or tells you when it cannot.
- A worker that finished its task was recorded as a crash and run up to seven times when Git had no `user.name`/`user.email`: the commit failed after the model was done and the cause was lost. The run now pauses before any worker starts and says how to set the identity, the real cause reaches the Board's Raw error, and a hand-in failure is not retried as a crash.
- macOS: the Marshal was offered agy as a worker, then the plan was refused without a reason and the run sat at STARTING. agy is no longer offered where it cannot take tasks, and a refused plan now gives the Marshal a specific, safe reason, wakes it, and shows FIXING PLAN on the Board (YOUR TURN after 10 minutes without a fix).
- A plan imported without an approval waited forever, while Activity claimed "the tasks start now". Marshal now wakes the Marshal to approve an imported plan, Activity only says the tasks start when they do, and a run that does not move for 5 minutes becomes a needs-you item with the reason.
- A crash risk while reading provider help: help pages were read in parallel and written to a map the reader was still using.
- Commands that arrive while another one runs wait in a queue (up to 8) instead of being refused; Ctrl+C clears the queue.

### Security
- Host workers get an allowlisted environment: the basics, proxy and CA settings, the Go toolchain, Git identity, `XDG_*` and the providers' own variables. `TMUX*`, `GITHUB_TOKEN`, `AWS_SECRET*`, `SSH_PRIVATE*` and `DOCKER_AUTH*` never reach a worker, and everything else is dropped. Side effects: owner-started sessions lose `SSH_AUTH_SOCK` and `AWS_*`, Claude through Bedrock does not authenticate on host workers, and toolchain settings other than Go's (`JAVA_HOME`, `CARGO_HOME`, pyenv) are dropped.

### Removed
- The classic Board is removed, and so are the Board v2 terminal panes, the task inspector and the docked inspector column: `MARSHAL_BOARD=classic` no longer does anything. The home screen draws at any size down to about 40 × 10. Beside the chat the Board is given at least 60 columns (from a 101-column window), up from 56.

## 0.3.8

### Added
- Web Board: owner actions from the browser. The page puts what is happening and the card's main button at the top (for example **Move to claude**, **Retry T03**), at most two more buttons, and a **Tell the Marshal…** box; everything else is under Details. Each button presses the card's own key on the Board (`POST /api/act`: bearer token, exact Origin, JSON only, one-use token bound to the card shown); every action writes its Activity line "From the web: …". With no card, **Retry <task>** (the Board's `r`) and **Stop all workers** (`Ctrl+X`), each with two clicks.

### Fixed
- A run whose execution parent is still paused stops with a plain reason (`execution_paused`) instead of re-dispatching a task hundreds of times until the stall check; Enter resumes the parent and the run. A stall with no escalated task can be resumed, and the card's raw error shows the recorded cause.
- The mock test harness is registered only by the test engine; the production engine no longer offers it.

### Changed
- Smaller codebase: about 25,000 lines of code that no shipped build reached were removed (unlinked packages, test-only wrappers, dead files and methods), 40 tables that nothing read or wrote are no longer created in new databases (existing databases are unchanged), and duplicated logic was merged (one run phase, one owner-card order, one browser opener, one serve loop). MCP and A2A report the real build version instead of 0.2.0; `marshal architecture serve` opens the browser on macOS.

## 0.3.7

### Added
- Architecture review: one click opens a part's sub-architecture; marking and asking about any element (package, file, declaration, connection) on every level, including code-derived levels, with server-side path validation; derived requests never change the contract or block Accept.

### Fixed
- Reassigned and failed-over tasks with dependencies open their next lane from the current integration head (the retired binding no longer pins the old base); foreign bindings and plain reworks at another base stay refused.
- `/marshal resume` names `/resume` while the run waits on an operator pause.

## 0.3.6

### Added
- Web Board: a read-only, live, local (127.0.0.1, token, Host check) web page of the Board; `w`, the palette entry or `/marshal web`.
- Architecture review Advanced view: nested sub-architectures at any depth with breadcrumb and Back, edge ports, and code-derived levels marked "not reviewed".

### Changed
- Architecture review: zoom/pan/minimap, role-named bands, bundled directed curves, labels on hover, focus panel, search.

## 0.3.5

### Added
- Board v2, the new control centre: titled panes on one grid, with readiness, planning, command centre, decision card, paused card, Marshal chat strip and split screens; two columns from 120 columns, stacked below. `MARSHAL_BOARD=classic` keeps the classic Board for one release.
- Readiness checks name their reason (agy not signed in; the Marshal's provider is marked "in use"); the paused card recovers a run with one key; the Space palette lists the eight core actions first.
- Every owner card is a Board v2 decision card (no classic fallback); Esc defers a waiting decision.
- Marshal steps pane, fed by a bounded step log `.marshal/marshal/steps.jsonl` (kind and a few words per Marshal tool call, never prompt or submitted text).
- Readiness: `y`/`t`/`?` answer the usage counts notice; `g` opens agy in a tmux window to sign in, and the Board checks agy again when it closes.

### Changed
- The Marshal chat pane is titled MARSHAL CHAT and keeps the title against the provider's own title sequences.
- Repeated activity is folded into one line.
- The MCP tool list sent with every Marshal turn is smaller.
- Every key the Board draws acts as labelled; a card's key bar shows the card's keys; the `f` faster-model hint and the `p`, `l`, `v` default hints are removed.
- Panes take their content height; the chat input state is read from the chat monitor ("input clear"), unknown until looked at.

### Fixed
- Decisions sent to a Claude Code Marshal no longer stay unsent as `[Pasted text #N]` and expire; a restarted Board submits its predecessor's paste, and owner text is never submitted.
- A resumed or restarted Marshal chat is bound to the run again; open requests carry over.
- The telemetry client registers again once when the server no longer knows the installation.
- An owner's browser Accept of the architecture covers that exact contract (id, revision, digest, reviewed inventory, expected version) across Marshal chat restarts; the Board reads the same accepted record as the Marshal; a stuck Accept is applied when the runtime opens (`PROJECT_CONTRACT_OWNER_ACCEPTANCE_APPLIED`, or `..._NOT_APPLIED` with the reason).

## 0.3.4

### Changed
- The project architecture is never put into the Marshal's briefing; the Marshal reads it from Marshal's store through MCP, page by page when it is large. The briefing is about 10 KiB smaller (the authority rules were sent twice).
- No provider is pinned to a CLI version and no model list is built in: Marshal reads each operation from the installed CLI's own help and each model list from the CLI itself, and re-reads them when the CLI is updated.
- One provider registry for names, home directories, limits and models.

### Fixed
- Contexts larger than ~12 KiB can be read through MCP (they were refused).
- A new lane's knowledge index starts from an existing one (about 2.5× faster); Codex probes are cached per installed binary.

## 0.3.3

First published release of the 0.3.2 changes (v0.3.2 was tagged but not published: a governed-edition test failed), plus:

### Fixed
- A worker keeps its lease while it is being prepared (project index, probes), not only once its process runs; slow hosts no longer lose every attempt after five minutes.
- A Codex model named explicitly is checked against the installed Codex's live catalog before the task is claimed.

## 0.3.2

### Added
- Lanes and the run header follow real worker heartbeats: a live worker shows with its elapsed time and last signal; a worker silent for two minutes shows as lost, and a run with no live worker no longer says "running".
- The owner sees when the Marshal tries to accept the architecture for them (Marshal refuses it) and when it approves a plan itself in ultra mode.

### Changed
- Workers use any model the installed Codex offers instead of a fixed list, and fall back to the owner's default.
- tmux calls tolerate slow hosts (longer deadlines, one retry for read-only commands); a slow terminal no longer fails a worker as a provider problem.

### Fixed
- The Codex Marshal starts after the project architecture grows; a failed Marshal start says why.
- The Marshal chat cannot read or write Marshal's state database (agy, Codex, Claude); agy's sandboxed shell works with Marshal's own rules again.
- Infrastructure retries no longer exhaust a task's lane attempts ("task lane rework out of range").

## 0.3.1

First published release of the 0.3.0 changes below (v0.3.0 was tagged but not published: a help screen test failed in the governed edition).

### Fixed
- Telemetry: only release builds report; development builds and tests never register, and tests on macOS no longer opt the developer's own machine out of telemetry.
- The governed edition's help lists the `a` and `r` keys.

## 0.3.0

### Added
- One living project architecture: each goal is drawn as dashed changes (new, changed, removed) on the current architecture, with labelled connections, requirement coverage, "Only this goal's changes", a History panel and built / differs marks. Press `a` on the Board to open it any time.
- The Board home shows the goal the Marshal works on and its planning step, says what the Marshal chat waits for, and shows startup progress; reviewer commands are described in plain words.
- Warnings when a provider limit window drops below 20%, and a limit check before a plan runs.

### Changed
- A switched Marshal continues the active goal.
- Workers use the owner's `CODEX_HOME` and `CLAUDE_CONFIG_DIR`; plans split per requirement; Codex plans at high effort.
- agy: Marshal's own files need no prompt, no automatic first turn, and `ssh`/`scp`/remote `rsync`/`sudo` ask.
- The Board's first frame no longer waits for the project index; squash-merged branches are recognised.

### Fixed
- A task interrupted by a Marshal restart is closed by Marshal and runs again, instead of the run stopping with "its workspace didn't match the approved plan".
- A run left waiting with a returned task gets a "retry and resume" entry on the Board; `r` retries a stuck task and never types into the composer; the Codex Marshal reaches its own tools through its sandbox; an older control centre on another tmux socket is found and can be replaced.
- A Board message never joins the owner's half-typed chat input; a network drop resends once; long messages are sent; choices work in every chat; answered proposals are not replayed.
- A first open killed halfway recovers on the next start.
- Sign-in failures are not quota; a live worker keeps its lease; lease and tool-link failures are named; failures show their real cause (architecture footer, EGM, quota stop, worker stderr).

## 0.2.19

First published release of the 0.2.18 changes below (v0.2.18 was tagged but not published).

### Added
- The Board's agy row shows agy's own figures: % left and reset time of each quota group (Gemini, Claude and GPT, Gemini 4 Argon; 5-hour and weekly), from `agy -p /usage`.

### Changed
- agy selectors follow new model families without a Marshal update: an unknown Gemini family is taken as the newest, any family word (`neon`, `argon`, …) is a selector, and an Orchestrator's planner is read from its display name (`auto` is now the Neon Orchestrator, `best` is Gemini 4 Neon).

### Fixed
- Tests can turn off the Board's background `agy models` listing (`MARSHAL_NO_USAGE_PROBES`).

## 0.2.18

### Added
- The installer sets the machine up (PATH, Git and tmux, coding agents) and registers the anonymous install count right away (`marshal telemetry register`).
- Antigravity model selectors (`auto`, `best`, `fast`, `plan`, families) resolved against the live `agy models` offer; `/model select agy <selector>`.
- Antigravity as a full Marshal: Marshal's MCP tools and proposal lease through a session-only `.agents/mcp_config.json`, with Marshal tools allowed for the session.
- Claude limits from Claude Code's `rate_limit_event`; agy limits as available and spent model families.

### Changed
- No provider version list: any version that passes its check is used, and a provider that updates itself is re-verified automatically.

### Fixed
- macOS: the Marshal's proposal file reaches the Board, so the architecture opens.
- A platform that cannot run governed workers (macOS, Linux arm64) is named at once, with no retries or provider cooldown.
- An architecture the browser cannot draw is refused on submit with the rule.
- A due decision waits while the Marshal is mid-turn instead of being re-issued.
- After an update, Marshal offers to restart the control centre that runs the previous version.
- `v` / `/harness verify agy` work on every platform, verify the lead provider first and name the model; `marshal agy` skips the planner picker.

## 0.2.17

### Fixed
- A mid-run plan change keeps merged and accepted work that it does not change, and keeps the run's budget (no more "budget contract defines no MaxTasks limit"); refusals show the `/marshal amend <task-id> <change>` format.
- A Marshal hold stops dispatch in the right run, is not released by the Marshal's own amendments, can be pinned until the owner releases it (survives restart), and is recorded in the inbox.
- Marshal starts inside another tmux session; stale usage readings no longer block the provider picker; refused requirements cards name the line and rule.

## 0.2.16

### Fixed
- A new revision of an accepted architecture opens in the browser review and can be accepted; a revision missing the fields needed to replace the current one is refused when sent, naming them.
- A refused plan names the project read the Marshal is missing; proposals left over from an ended run are closed.

## 0.2.15

### Fixed
- Opening the architecture before the Marshal sent its project summary says so plainly and asks the Marshal for it; a refused summary tells the Marshal exactly why; a Marshal-saved memory no longer blocks the architecture silently.
- A plan change the Marshal decides is applied once; a too-long reason says so (500-byte limit); `/marshal use-plan` no longer stops with "its workspace didn't match the approved plan"; the rework-limit stop says how to continue; a review refusal names the review.
- When the final check does not accept a run, the Board names the rejected criteria and the reasons.

## 0.2.14

The Claude Code restrictions below describe this historical release. Current final checks accept any qualified configured provider in a fresh session; the owner can pin a family with `final-provider`. See [provider policy](how-it-works.md).

### Fixed
- ULTRA runs whose tasks are done by Antigravity or Claude finish their final check and deliver; the independent checker is now a provider that can name its model (Claude Code) instead of Codex, which always stopped with "REQUIRED_CONTEXT_REVIEW_PENDING". The check itself is unchanged.
- With no independent checker available the run stops before spending a model turn and says to install Claude Code or wait for its limit, then press Enter.
- Final-check stops read in plain words with Enter to retry, also for stops recorded by earlier versions.
- The Board header turns "paused" and back as soon as you pause or resume.
- No false "Verifying Antigravity failed" after "Antigravity verified"; earlier Codex work still loads when another project's Codex session file cannot be read.

### Known limit
- Only Claude Code can be the final ULTRA checker in this build; it must be installed and not be one of the run's workers.

## 0.2.13

### Fixed
- A run paused while a task was working now finishes and delivers; in 0.2.12 it stopped at the final check with nothing delivered. A run that stays paused waits before the final check instead of stopping, "Resume all" resumes a task paused mid-turn, and a run 0.2.12 left stopped continues on Enter.
- The Board header says "paused" while you hold the run.
- An internal verification stop reads "Marshal could not finish checking the run" with Enter to retry, instead of the raw error.
- After planning, Activity says the Marshal approved the plan and the tasks start; no mention of a popup. The busy-Marshal retry note is plain.
- More Marshal tool results in the chat start with a plain line (status, tasks, agents, memory, verification).
- The installer and quick start say `cd /path/to/your/repository && marshal`.

## 0.2.12

### Fixed
- The palette (Space / Ctrl+K) lists only your actions: the Board's keys plus pause all, resume all, doctor and quit; internal menus and do-nothing chords are gone, and no two actions share a key.
- Pause and resume work from the palette for every run of the session; while paused the Marshal starts no new task. A deadlock between pausing and the running engine is fixed.
- Pausing while tasks are working no longer breaks the run: a task that had not started waits, a working task finishes its step, and after resume the Marshal carries on and the run completes. A pause or resume that cannot act names the task or says "one part of the run" instead of an internal id.
- One vitals row across the whole terminal on every screen (in Marshal's own tmux session also above the chat and workers, with a second row for the docked panes' titles); the launch picker, opening and Blocked screen show it too.
- The chat's top row shows the Marshal model, its live limit and a clickable `[m] switch`; narrow widths shorten it in a fixed order and keep the percent left and `[m]`.
- Vitals give way in a fixed order at narrow widths; an unreadable limit always reads "limit unknown" ("?" when narrow); normal vitals text is no longer black; low disk means less than 10 GB or 5% of the disk free, whichever is smaller, everywhere.
- No "Marshal — approval authority" subtitle in the status line, splash or startup output.
- The Board shows MCP (F6) only when it failed; counts read "1 task" / "2 tasks"; it says "planning" while the Marshal plans, also after a restart; views 5, 6 and 7 are off until there is a run and say why; sent-back tasks have their own column; `w` is in the hint bar, which always keeps `?`; Activity shows the Marshal's decisions in plain words; the Providers view lists installed providers.
- The Marshal chat opens with "Hello." / "Hello again."; Marshal's notes start with `[Marshal]` (for example "[Marshal] The run closed: 3 of 4 tasks verified and merged to main."); the Marshal's tool results start with a plain line; Codex tips are off.
- The Marshal names the real controls: Ctrl+X stops all workers, pause and resume are in the palette, the architecture opens on `y`; the shipped build no longer tells it to ask for A in a popup.
- Opening Marshal in an existing repository sets the project up; `marshal doctor` and `marshal status` speak plainly; `/egress`, `/provider`, `/mcp` and `/optimization` answer in plain words; sign-in permission messages say what happens; `marshal verify` names the provider; a task that could not start is tried once more; `/status` and the help footer say whether anonymous telemetry is on.

### Changed
- User docs no longer say you approve the plan or review commands first: the Marshal approves the plan; your acceptance of the architecture is the one gate.

## 0.2.11

### Fixed
- Architecture prep no longer shows a failed project-memory call: any page size is accepted (a larger one reads as the largest page).
- The Marshal can look a task up by the short name the Board shows (for example `greet`) in the current or last run; a shared name lists the choices.
- The "Started a new Git repository" line is also the first Activity line in the TUI, so it is not lost when the TUI opens.

## 0.2.10

### Fixed
- The run-closed notice reaches the Marshal chat (in 0.2.9 it could stay at "sending" and block later messages).
- A self-closing run verifies its result once instead of twice; the final check takes about half as long.
- Left-out secret files are listed in `.gitignore` in Marshal's first commit; `.p12`/`.pfx` added to the default `.gitignore`.
- The start-repository line names both commits; the launch scan ignores Marshal's own files.
- The Marshal says the architecture opens on `y`; no failed context call during intake.
- `marshal doctor`: vendor named once; resource pressure shown as WARN with its reason.

## 0.2.9

### Fixed
- `marshal` and `marshal init` in a folder inside a home-folder Git repository, or in no repository at all, start a separate Git repository in that folder with a first commit (using your own Git identity) and carry on; the first commit gets a default `.gitignore` when the folder has none, never includes secret-looking files (`.env*`, `*.pem`, `*.key`, `id_rsa*`, `*.p12`, `credentials*.json`) and the printed line says how many files were committed and which were left out; the home repository is never touched. Without a Git identity Marshal stops and shows the two `git config --global` commands.
- `marshal setup` no longer reports READY for a folder inside the home folder's repository; it says why and what to do.
- `marshal doctor` without a project prints one reason and one line for the checks that need a project instead of seventeen FAIL lines; the JSON report is unchanged.
- Running Marshal in the home folder or `/` gives a plain message saying to make a project folder and run marshal there.
- The Marshal is told when a run closes and tells you what was delivered.
- No run or operation IDs in commits Marshal makes; `marshal init` names the files it committed; branches of sent-back attempts are removed when a run finishes.
- A second window on the same project no longer fails at launch with "files are damaged" (state check now waits for the other window's database lock).
- Readable requirements card; "a, b" file lists; "final check" says why; usage age shown only when over 30 minutes, the same in vitals and pickers; the Marshal's own chat is not imported as memory; the terminal server starts from `/`.

## 0.2.8

### Fixed
- The Codex and Claude Code Marshal chats start unable to write project files (only `.marshal/` plan files); with OpenCode or Antigravity the Board says when the Marshal changed files and recommends undo.
- A finished run is delivered when the target checkout has uncommitted changes by telling you to stash or undo them, instead of a git instruction; caches like `__pycache__` are ignored; a stopped run shows its real reason.
- Merged run worktrees and branches are cleaned up on close.
- Answered cards close and never take a later `Enter`; `y` on the architecture card gives feedback; the header says "reviewing"; the vitals row keeps the picker's limit reading.

## 0.2.7

v0.2.6 was tagged but never released: a release check stopped it on a Go standard-library vulnerability. Everything planned for 0.2.6 ships here, built with Go 1.26.11.

### Fixed
- Marshal starts on macOS and on Linux without bubblewrap; `marshal setup status` says how work runs instead of reporting a missing sandbox.
- `install.sh` works on macOS (no GNU-only `install -D`).
- The Architecture view, key help and `/egress`, `/sandbox`, `/provider` no longer claim a network broker, credential leases or owner plan approval; the rules line shows the real telemetry state.
- Telemetry registration succeeds on slower connections (900 ms per request).
- A worker still changing files is no longer taken for stalled when its worktree check is slow.
- The Board shows a task as working while its worker runs, a review is no longer shown as stalled, finished tasks stop their clock, and the inbox count matches what is listed.
- A finished run no longer takes an amendment that would re-queue delivered work; the "what next?" card shows beside the chat.
- Usage limits read "% left" everywhere; a limit Marshal cannot read says "limit unknown".
- Built with Go 1.26.11, which fixes a standard-library `net/http` vulnerability (GO-2026-6859).
- Quitting ends Marshal's own tmux session (chat included) and returns you to the shell; each worker uses one window.
- `marshal status` and `marshal tasks` work while the TUI is open; `marshal doctor` marks absent optional plugins as optional.
- Marshal's tool errors to the Marshal are plain sentences; Activity lines and worker commits carry no internal IDs.

### Added
- A project check at every start, with safe fixes and a Blocked screen (`r` checks again).
- A short opening animation instead of the "how a run starts" text.
- A "Who plans?" picker at launch with live usage limits, remembered per project; `m` changes the Marshal later, at a safe point during a run.
- Earlier Claude and Codex sessions for the project load at launch; a launch scan of the project is handed to the Marshal.
- One-key question cards, a requirements card, a mid-run change card (hold affected tasks, apply or keep), a "what next?" card when a run closes, and a "Welcome back" line on resume.
- A usage-limit and machine vitals row on every view; limits on the chat pane and in the Providers view.
- Tasks reroute to the provider with the most limit left; a card when every provider is at its limit.
- Architecture page: click a part to see its files and choose its builder; the plan follows the choice. A revision bar highlights changed parts, and a Design panel shows the design review.
- `Space` / `Ctrl+K` opens one actions palette; `r` retries a stuck task; `w` chooses the model for a task.
- Disk warning at 10 GB or 5% free, whichever is smaller.
- The footer hint bar shows only the actions available now, and each can be clicked; palette rows and help lines can be clicked too. A click never decides: it opens the confirmation.

### Changed
- The architecture is accepted only with the Accept button in the browser (`y` on the gate opens it); typing `accept architecture` in the chat no longer accepts.
- The Marshal approves its own plan (no plan gate); its default execution rights are `read-only`; the plan can mark single tasks strict.
- The Architecture view (`8`) is one status line with `[o]` open; `m` opens the Marshal picker, `F11` moves between chat and Board; `Ctrl+P` is replaced by `Space` / `Ctrl+K`.
- Plain words across the Board, Activity, inbox and errors, with no run or plan IDs; `/status` matches the Board.

### Removed
- The `Ctrl+N` navigation menu, the empty `ev` column, the Memory view's "BY EDITION" panel and the `/ultra` switch.

### Documentation
- README and docs describe the shipped flow and settings defaults; Windows via WSL2; a new lifecycle demo; a setup prompt for coding agents.

## 0.2.5

### Added
- macOS release binaries (darwin amd64 and Apple Silicon arm64); the one-line install works on macOS with no extra step.
- Startup warns, and `marshal doctor` reports, when no supported coding tool (claude/codex/opencode/agy) is installed.

### Documentation
- Telemetry docs show the exact wire format (endpoints, example JSON, every field sent).

## 0.2.4

### Fixed
- Telemetry reports `app_start` at launch on slow connections instead of deferring it a heartbeat interval; per-attempt and offline bounds are unchanged.

## 0.2.3

### Fixed
- Check builds default to `~/.cache/marshal/build` instead of `/tmp`.
- Runtime messages to the Marshal chat no longer get stuck unsent.
- OpenCode harness verification from the Board uses `MARSHAL_OPENCODE_MODEL`.
- Every running lane shows its own live output.

## 0.2.2

### Added
- Live worker output per running lane on the Board.
- Inline task diff in the inspector (`D`), with accept and rework.
- Terminal bell and desktop notifications for NEEDS YOU and run close/stop (`/notify on|off|status`).
- Provider quota in the Board header when the provider records it locally.

### Fixed
- `marshal/` branch prefix (older runs continue), honest Security view and doctor, 112 KiB context packets.

## 0.2.1

First published release of the new Marshal line.

### Fixed
- Marshal role turns time out (default 15 minutes, `MARSHAL_ROLE_TURN_TIMEOUT`) instead of leaving a run in REVIEWING; `/marshal resume` retries.
- The Board flags project files changed outside a run while the Marshal plans, with `[u] undo` and `[K] keep`.
- Built with Go 1.26.10 (standard-library vulnerability fixes).

## 0.2.0

Public release of Marshal: a free, open-source local multi-agent coding orchestrator under AGPL-3.0-only (with commercial licensing options).

### Added
- **Multi-Agent Orchestration Lifecycle**: End-to-end orchestration pipeline from goal intake to verified code closed to `main`.
  - Architecture drafting and interactive operator acceptance gates.
  - Plan decomposition into discrete tasks with verifiable acceptance criteria.
  - Worktree-isolated worker execution preventing branch conflicts.
  - Cross-provider review ensuring no agent grades its own work.
  - Independent verifier validating integrated test suites before closure.
- **The Board (TUI)**: Terminal command center built with tmux.
  - Real-time views for tasks, active worker lanes, activity stream, and docked conversation pane.
  - Focus switching with `F11` and `Alt+←` / `Alt+→`.
  - One-touch operator input with `s` (say) to message the Marshal directly.
  - Harness verification with `v` across providers.
  - Header `NEEDS YOU` gates for operator authorization of architecture and plans.
  - Comprehensive task Inspector with action row buttons (`[a]` approve, `[d]` deny, `[r]` rework, `[x]` cancel, `[o]` open worker pane).
- **Supported Agent Providers**:
  - Anthropic Claude Code (`claude`).
  - OpenAI Codex (`codex`).
  - OpenCode (`opencode`).
  - Google Antigravity (`agy` / `antigravity`).
- **Memory & Model Context Protocol (MCP)**:
  - Local MCP server supporting HTTP loopback (`marshal mcp serve --listen 127.0.0.1:8080`) and stdio (`marshal mcp serve --stdio`).
  - Persistent candidate-reviewed project memory in `.marshal/state.db`.
  - Candidate review interface on the Board (key `3`) and CLI (`marshal memory ...`).
- **Anonymous Telemetry**:
  - Anonymous, opt-out telemetry sent to `https://marshal.blackhat.uz`.
  - Transmits only random installation ID, public key, version, OS/architecture, active mode, and timestamps.
  - Explicit opt-out via `marshal telemetry disable` or `MARSHAL_CLOUD_ENDPOINT=off`.
- **Packaging & Diagnostics**:
  - One-line installer script `install.sh` for Linux amd64 and arm64 with SHA-256 checksum verification.
  - Diagnostic command `marshal doctor` with `--probe-providers` and `--deep` options.
  - Standardized `.marshal/` runtime directory structure with automatic Git exclusion via `.git/info/exclude`.
