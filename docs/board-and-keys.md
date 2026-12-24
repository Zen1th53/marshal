# The Board and Keyboard Shortcuts

The Board is Marshal's control centre. Marshal opens in the [Console](console.md), a quieter view of the same project; `/view board` in the terminal and **More → Back to Board** on the Web show the Board. In the terminal it is one short **home screen**: what is happening, the one thing needed from you, and five keys. The Web Board, in your browser, is the full interface: the plan, lanes, tasks, workers, activity, the Marshal's steps and requests, the readiness checklist, and every card with its buttons.

`marshal` opens in your terminal. On the Board, the Marshal chat opens on the left and the Board stays on the right: both are one screen drawn by Marshal, whichever provider is the Marshal. The Web Board starts with the Board, but no browser tab opens by itself: press `w` to open it.

Settings has one door: the **Settings** page on the Web Board and `/marshal settings` in the terminal. Apart from the one-time Auto/Manual question when a project starts, nothing from Settings sits on either Home. Choose **Light** under **Settings → Advanced → Theme** on the Web Board; the header carries no theme control. To use the light theme in
the terminal, set `/marshal settings display-theme light` and reopen the Board.

---

## The home screen

```text
 MARSHAL · demo · Auto                     ● RUNNING · 3 building · 1 reviewing · inbox 0 · 5h 80% · weekly 60% · 14:05
 ───────────────────────────────────────────────────────────────────────────────────────────────────────────────

 Now        3 building · 1 reviewing · 9 queued (4/12 done)

 From you   nothing

                         ⏎ chat   w web   s say   ^X stop   q quit                                      ^K more
 <status or composer>
```

The home shows only the header, a faint rule, **Now**, **From you** and one key line on the second-last row; the status or composer row is last. Home has five keys: `Enter`, `w`, `s`, `Ctrl+X` and `q`; `^K more` opens the palette, which has everything else. Only `MARSHAL` and the **From you** text have a colour.

Auto is locked in 1.1.0 and comes back soon. What this page says about Auto describes it when it is open.

- **Top line**: `MARSHAL · <project> · Auto` (or `Manual`; `choose mode` before a mode is chosen) on the left. On the right: the state with its mark (`○ READY`, `● RUNNING`, `◆ YOUR TURN`, `PAUSED` …), the building and reviewing counts while a run is on, the inbox, the Marshal's `5h` and `weekly` limits (percent left, left out while unknown) and the clock. When it does not fit, parts drop from the right: the clock first, then `weekly`, then `5h`.
- **Now**: one line. During a run: the tasks building, reviewing and queued, with `(done/total done)`; before one: `waiting for a goal`, or what the Marshal is doing.
- **From you**: `nothing` (with the next thing you will be asked), or the one thing that needs you:
  - a recovery step, such as moving a task and continuing, resuming, waiting, or confirming requirements. On a paused run, press `y` or `Enter` to take the action named on the card. Outside a pause, `y` offers the recovery step when a task is stuck, and `s` types a correction when requirements are on screen;
  - one owner decision card at a time, as one line plus its keys line (`⏎ or y merge n not now`); the key line then reads `⏎ yes   n no   s say   q quit` (with `^X stop` while workers build or review). Permission requests, setting raises, credential reads, delivery confirmations and task approvals show the same title on Web and terminal; the Web Board shows every detail. Press `Enter` or `y` for the first choice, or `n` for the second. On a delivery card `y` asks first, and `Enter` a moment later delivers. On Web Home, click either button. After you answer, the next waiting card appears here.
  - the Auto/Manual question of a new project, the usage-counts question and the first-run sign-in rows show here too, not as extra rows.
  - in the governed edition, a drafted plan is one `Approve plan` card (`⏎ or y Approve the plan n Not now`; on Web Home, **Approve the plan** or **Not now**). It approves exactly the plan revision it shows, and the Web card lists the plan's tasks. If the plan changed first, nothing is approved and the card says so. `n` sets it aside until **Show plan approval** brings it back. `/marshal approve` stays as the typed alias. In default Auto, initial planning usually proceeds automatically. A plan that reduces guarantees or an amendment needed to resume a paused run asks for your approval.
  - the one-time crash-report question, asked at the first crash: `Send crash reports?` (`⏎ or y Always send n Never send`; on Web Home, **Always send** or **Never send**). Nothing is sent until you answer. The answer is kept, so it is not asked again; `/marshal settings crash-reports always|never|ask` changes it later.
  - records and saved output of workers whose runs are closed: `Remove old worker records?`, with how many workers and how much space (`y Remove them · n Keep · l Show the list`; on the Web Board, the same three buttons). Marshal looks for them once at each start, asks only while no run is open, and removes nothing unless you choose it. When the disk is almost full (the same limit as the disk warning), it looks again and the card comes back by itself, also for records you chose to keep, and says how much space removing them frees. It asks this once until the disk has twice that limit free again, and only when the records are on the full disk. On the terminal, `y` asks for `Enter` first, and `Enter` alone never removes. **Keep** is remembered for exactly those records, until the disk is almost full. A line in Activity says what was removed or kept.
  - for a plan review or paused run, **Ctrl+K**, then `decide` opens its details. For architecture acceptance, **Ctrl+K**, then `architecture` opens the review in the Web Board.
  - in Auto, pending architecture acceptance can appear as `Accept the architecture (rev N) · building continues; delivery waits for your Accept` while tasks build. Choose **Open Architecture in the Web Board** on the Web Home **From you** card to reach **Accept revision N** above the review diagram. The terminal palette's **architecture** action leads to the same review. With automatic browser opening disabled, open the Architecture link shown in the terminal.
  - after the final check in default Auto, both Boards change to **READY TO DELIVER** and show one `Deliver to <branch>` card. Press `Enter` on the terminal card, or `y` and then `Enter` a moment later, or **Deliver** on Web Home. Press `n` or click **Not now** to set the card aside while the verified work waits for you. When the other cards are cleared, **Show delivery actions** brings back the choices on Home. In the terminal, press `Enter` or `y` when that action appears.
  - the Marshal asked you something in its chat and waits: `⏎ open chat`;
  - anonymous usage counts that you turned on and Marshal has not yet told you about: `y`, then `Enter`, keeps them on; `t` turns them off (docs/telemetry.md lists every field);
  - a provider is not signed in: `g` runs its own sign-in program in this terminal and comes back to the Board when it ends; the Web Board shows the command to type;
  - the Codex account in use has no limit left and another listed account has room: one card lists the other accounts with their room and reset time and asks **Switch** or **Wait for reset**. Marshal never switches the account by itself, and work already running keeps its account;
  - a request to read, reach the network or use a provider sign-in that the Marshal did not answer: Marshal asks it again up to five times and then waits for you. An unanswered request is never granted;
  - a memory that waited 20 minutes for the Marshal's review: it is kept only if you say so. Memories imported from earlier chats share one card that [opens their list](memory-and-mcp.md#memories-that-wait-for-a-review).
- Decisions belong to their run or goal. When a run closes and the next goal's run starts, or you give a new goal, the old run's "what next?" card, the earlier goal's question and its requirements card leave the Board, the Inbox and the Web Home, so **Ctrl+K**, then `decide`, opens the decision that waits now. A question the Marshal asks after the new run started stays.
- The Marshal asks about a deadline only when the goal or your earlier answers make timing relevant and a deadline still needs clarification. For example, a one-flag change with no timing constraint has seven requirements lines. Both Boards show a deadline line only when it applies, and **Confirm all** covers the lines shown.
- A card answers to a key only after it was on the screen for half a second, so a key pressed twice does not answer the next card.
- On a **Marshal asks** card, press the number beside your answer. The terminal decision pane and Web Home number answers in order, starting with `1`. On Web Home you can also click the numbered answer. Both cards show the question and answers without the internal question ID. Your answer is saved immediately and sent once when the chat that asked the question is free, even if a newer question or requirements card arrives first. While it waits, both Boards show the saved answer on its card in place of the answer buttons. Delivery closes that question and leaves any newer question open for its own answer.
- Terminal Home and the Web Board show the same **From you** priority. A run pause reason comes first, followed by an open Marshal question, requirements confirmation, other decisions, and pending architecture acceptance. If architecture acceptance itself is holding up the run, it comes after a run pause and before the other requests. Other waiting items remain reachable in the Inbox. Use **Ctrl+K**, then **inbox**, in the terminal, or select a row in the Web Inbox. **Back to From you** returns to the priority card.
- When a pause needs your decision, **From you** names the action that moves it forward. For example, **Approve amended plan** approves the shown revision and continues with the merged work already recorded, and **Confirm requirements** sends your confirmation to the Marshal. **Ctrl+K**, then **Continue**, and Web **Continue** use the same action as the card. If the card changes, including while the palette is open, the Board shows the current action for you to review and choose again.
- **Not on the terminal home**: the Next, Web, Host, Update, Work, Lanes, Tasks, Marshal and Activity rows. The Web Board (and the Run page: **Ctrl+K**, then `run`) shows them: the Web link status (the Web Board's private link is never on the home screen; `w` opens it, and with no display the answer shows the link), a newer release (`MARSHAL <tag> is available · /update install`: nothing is downloaded or installed until you type `/update install`, or run `marshal update install`, and confirm), the host and MCP notices, the active work against the cap, each lane's task and time (`STALE` when its worker went quiet), the tasks not merged yet with why they wait, the Marshal's provider, model, effort, context and quota left, and the latest Activity line. The Marshal's `5h` and `weekly` limits are in the header. The thermal cap needs no answer from you: when the machine runs hot, Marshal starts fewer workers by itself (half, never fewer than 2), writes one Activity line (`machine hot · starting at most N workers until it cools`) and lifts the cap with one more line when the machine cools. It holds back Auto runs only: in Manual a hot, busy or memory-short computer never delays what you ordered, and one Activity line gives the reason and a suggestion. It is kept in memory only, changes no setting, never stops a running worker and raises no inbox request. While the Marshal reviews, checks or merges a task whose worker has finished, the header and **Now** name it (`REVIEWING · top-words in review`, where `0 workers` would stand): that step is work, not a stall. After a Manual run closes, the home shows it as done and **From you** says `nothing`: the "what next?" card belongs to Auto (and to the governed edition).

The home screen draws at any size down to about 40 × 10: the blank rows go first, then the lower lines. The key line stays on the second-last row; a status that wraps takes the one last row, cut to fit.

When a Board command is refused or fails, its reason appears on the terminal command/status line and in the Web Board’s status message. If the terminal command line holds a draft or a confirmation, the reason appears just above it. Both Boards show stale-card and premature-confirmation refusals from Web buttons and shortcuts. A failed **Refresh limits** request on Team reports the provider’s reason on both Boards. Failures that arrive after the initial response also appear in this status. If a retry, model move, or applied change succeeds but the run cannot resume, the status shows the resume failure.

The latest failure stays visible through Board refreshes, including when the terminal is attached to a Web Board owned by `marshal serve`. To clear the shared status, start typing or press `Esc` on the terminal Board, or type in an input or click the status message on the Web Board. The attached terminal retries reports and dismissals after a temporary connection failure. Activity keeps the result for later reference.

### Stall recovery

When dispatch stalls in Auto, **Now** on terminal Home and **Work** on Web Home name the task and how long it has waited for a worker. Marshal retries eligible Returned and Reassigned tasks once per attempt without asking you. The retry follows the run's existing limits and provider settings. If the retry fails or the same attempt is still stalled after the retry, the Board asks you to open the Marshal chat. An Escalated task waits for your decision.

### Run, Inbox and Readiness

Three pages show the rest of what the Web Board shows, in the terminal. Open them from the **Ctrl+K** palette (`run`, `inbox`, `readiness`); bare `r`, `i` and `c` do nothing on the home (except `r report this` on a pause or error card). `Esc` or `1` returns to the home. `j`/`k` or the arrows move the selection, which stays on the same lane or task while the list changes or the window is resized; `PgUp`/`PgDn` move a page.

- **Run** (search `run`): the stages, progress, ETA, merges per hour, rework, token total and throughput; every lane with its provider, model, task, step, elapsed time, last signal and why it waits; every task with its writer, reviewer and why it waits (code, blocker, until when); Activity; the Marshal, its steps and requests with their answers; and the chat's health (bound, answers, restarts, rebinds, resends). At 120 columns or more Activity and the Marshal sit beside the work.
- **Inbox** (search `inbox`): the From-you line, the decision and paused cards, every queued item, each approval with its age and expiry, and what each waiting task waits for. Answer owner requests directly under **From you** on Home.
- **Readiness** (search `readiness`): the readiness checks with their hints, the defaults, the provider caps and limits (percent left, window, reset; the readiness check reads the account workers run with, and every other account, such as each Codex home, is listed with its label, plan and masked email) and the host.

For agy, Readiness and the Web header show the 5-hour and weekly windows for each model group. A spent window only gates work using its group.

The terminal Run page and the Web Board's Workers table show one row per worker invocation. Three workers on the same OpenCode model have separate rows such as `opencode-1`, `opencode-2` and `opencode-3` (the Web Board says "opencode · worker 1" and keeps the lane name in the task details), each with its task and assigned model. See [Concurrency](configuration.md#concurrency) to set the number of lanes.

Home shows the number of live workers on the TUI and the Web Board. The Work view shows which tasks are waiting and which workers are running.

### Roster and routing

In the terminal, `/roster` (also `/agents`) lists registered participants, their roles, and harnesses. Use `/why` to see the advisory routing explanation.

---

## Keys

| Key | Action |
|---|---|
| `Enter`, `w`, `s`, `Ctrl+X`, `q` | The five keys of the home (its key line: `⏎ chat   w web   s say   ^X stop   q quit`, with `^X stop` only while workers build or review). |
| `Enter` | With no **From you** decision showing, open the Marshal chat, start it if closed, or retry it after a failure. |
| `a` or `A` / `m` or `M` | While the Board asks you to choose a work mode, press `m` or `M` for Manual. Auto is locked in 1.1.0 and shown as `⊘ Auto · Soon`: `a` or `A` only says so. This also works while the first-run sign-in screen is open. Activity confirms the choice, and the Marshal chat starts with the selected mode’s briefing. A chat you opened earlier restarts with that briefing. |
| `F11` | Switch between chat and the Board. From the Board, F11 opens chat or retries a failed chat. `Alt+←` moves to the chat and `Alt+→` to the Board, in a terminal that sends them. You can also click a side. |
| `Enter` / `y`, `n` | On Home, answer the **From you** decision card. The keys beside the choices show what each answer does. |
| `y` | With no decision card, open a confirmation for the step named in **From you**. Press `Enter` a moment later to run it. Pressing `y` again keeps the confirmation open. On the requirements card `y` confirms all at once (so does `Enter` on the open card), and `s` opens the line to type a correction. In Manual, the step can be a build, review, merge, final check or delivery. After fixing a missing Git identity, confirm the build again to retry. |
| `w` | Open the Web Board in your browser. With no display, the answer offers to copy a private link (as `/marshal web` does). |
| `r` | On a pause card, a failed-build card or the crash card (the card shows `r report this`): open **Report a problem** in the Web Board for that failure. The crash card fills in its `MR-` id; a pause or failed build fills in the run or task. Nothing is sent until you press **Submit** there. On the launch-blocked card `r` still retries, and elsewhere on Home bare `r` does nothing (**Ctrl+K**, then `run`). `/report` and **Ctrl+K** → **Report a problem** open the same form; `/report --terminal` builds the local report in the terminal instead. |
| `s` | Say something to the Marshal: opens the composer; type and press `Enter`. |
| `Ctrl+K` (`^K more` on the home) or `Space` | Open the action palette to find views, inspectors and other actions by name. `Space` opens it a moment after you press it (a sentence that starts with a space opens nothing); `Ctrl+K` opens it at once. |
| `/` | Type a command, such as `/marshal settings` or `/task-model T03` (the model a task runs on). Alerts are the `notifications` setting: `/marshal settings notifications on\|off` (the old `/notify` still works as an alias). Every setting, its default in each edition and when it applies is in the [settings reference](configuration.md#settings-reference). |
| `q` | Leave this terminal. Press `Enter` a moment later to confirm, or `Esc` to stay. Work keeps running in the background; run `marshal` in the project to return. |
| `Ctrl+X` or `Shift+X` twice | **Stop**. Press again a moment after the question, within ten seconds. |
| `Ctrl+C` | Interrupt, innermost first: it closes an open overlay (palette, help, picker, diff) or clears typed text before it stops a running command, such as `/marshal plan`, and Activity says when it stopped one. A Manual build, review or merge of a task runs beside the commands and goes on: stop it with `Ctrl+X` twice. With nothing left to interrupt, press `Ctrl+C` twice to leave. |

**Typing a sentence on the Board.** Home takes the five keys above, F11, and the keys shown on an active prompt. Press Ctrl+K for other actions. A bare letter or digit waits a moment before it can act. When more typing follows at once, no key acts: the text is dropped and the footer says how to write to the Marshal (`s`, then type). A sentence typed straight after `s` keeps its `s` in the line to the Marshal. A single key acts a moment later, as before; `Esc` or `Backspace` in that moment takes it back. `j` and `k` (moving through a list) and `s` act at once.

### Console keys

Marshal opens in the [Console](console.md). `/view board` shows the Board in this terminal, and `/view console` returns. The keys above are the Board's. Letters are typed in lower case, except `S`, `A` and `L`.

| Key in the terminal Console | Action |
|---|---|
| `Tab` | Switch between TYPE (typing to the Marshal) and KEYS (single keys act). A draft is kept. |
| `Esc` in TYPE | Go to KEYS. While an answer runs, the first `Esc` stops it. In the conversation the first `Esc` only leaves the chat; use `Tab` to go to KEYS at once. |
| `i` in KEYS | Go back to TYPE. So does `s`, except in Auto while a run is working or paused. |
| `Enter` in TYPE | Send the message to the Marshal. |
| `?` in KEYS, or in the empty line in TYPE | List the keys in short. `/help all` lists every key. |
| `/` or `@` in TYPE | Show what you can do now (with a word after it, find a command), or find a project file. `↑` and `↓` choose, `Tab` takes the choice into the line, `Esc` closes the list. |
| `↑` / `↓` in the empty line in TYPE | Bring back what you wrote earlier. |
| `Alt+P`, `Shift+Tab`, `Alt+M` in the conversation | Choose the model, the thinking level or the mode, where the provider offers them. |
| `Esc` while an answer runs | Stop that answer, where the provider allows it; the conversation then says "Stopped by you". This works wherever the line says TYPE. A second `Esc` leaves the input. |
| `Ctrl+K` | Open **Actions**, a short list of what you can do now. Type to search every action of [the action palette](#the-action-palette). In TYPE the line must be empty. |
| `y`, `n` or `1`–`9` in KEYS | Choose the answer shown on the card that waits on you. Press `Enter` a moment later to confirm, or `Esc` to cancel. |
| `←` / `→` in KEYS | Show the previous or next card. |
| `d` in KEYS | Open or close the changes the card is about. In the diff, `[` and `]` move between files, and `j`, `k`, `↑`, `↓`, `PgUp` and `PgDn` scroll. |
| `u` in KEYS | Open or close the list of [waiting messages](console.md#waiting-messages-and-earlier-messages). |
| `a` / `m` in KEYS | Choose Manual with `m` while Marshal asks for the work mode. Auto is locked in 1.1.0: `a`, and later `m`, answer with one sentence and change nothing. |
| `p` in KEYS | Choose the Marshal's engine. |
| `s` in KEYS, in Auto | Stop the run, after a question, or continue it. |
| `j` / `k` in KEYS | Scroll the conversation. |
| `o` in KEYS | Unfold or fold the output of the tools in the conversation. |
| `l`, `r`, `t` in KEYS | Open the limits and the computer, the runs, or the tasks. |
| `a` in KEYS | When the architecture waits for your review: open it on the Web Board. |
| `Enter`, `w`, `q`, `/`, `Space` in KEYS | The same as on the Board: open the Marshal chat, open the Web Board, leave, type a command, open the action palette. |
| `c`, `2`–`4`, `1` in KEYS | On the missing-program card: copy the command or link beside the key, check again. |
| `S` in KEYS | Open or close the [status line editor](#status-line-elements). Each change is saved at once. |
| `A` in KEYS | Turn [Advanced](console.md#advanced) on or off. With it on, `L` opens Logs, `h` Host and `o` the architecture on the Web Board. |
| `PgUp`, `PgDn`, `End` in TYPE | Scroll the conversation; with an empty line, `End` returns to the latest message. |
| `Ctrl+X` twice | **Stop**, in TYPE and KEYS. `Shift+X` twice works in KEYS. |

| Key in the Web Console | Action |
|---|---|
| `Enter` / `Shift+Enter` | In the message box: preview the message, then confirm it / start a new line. In Manual, with no run open, `Enter` sends at once. |
| `Ctrl+K` or `Cmd+K` | In the message box, in Manual: open **Functions**. Arrow keys move, `Enter` chooses, `Esc` closes. |
| `1`–`9` | On a focused question card: give that answer at once. |
| `←` / `→` | On a focused card: show the previous or next card. |
| `y` / `n`, then `Enter` | On a focused card, in Auto: choose an answer, then confirm it. |
| `Esc` | Cancel the choice, or close the diff or the sheet that is open. |

### Stop and Continue

Use **Stop** from Board Home with `Ctrl+X` or `Shift+X` twice, type `/stop`, or click **Stop** on the Web Board. Stop pauses running execution, stops workers and keeps worktrees, branches and hand-ins. The owner can choose **Ctrl+K**, then **Continue**, or click **Continue** on the Web Board. Continue resumes work stopped here: a task whose worker was stopped starts again in a fresh session, and the stopped worker's files stay in their folder. When there is nothing to restart, Continue checks recovery for the open run. Safety limits and approvals still require an answer to the decision on the Board. Stop or `/pause` on a run that is already paused says so and changes nothing else.

Stop also ends a check that runs. The task then says `check not run: stopped by you`; `/marshal edit <task> check <command>` runs the check again, and the merge runs it in any case. If you press Stop while Git is still checking out a task's copy of a very large project, Marshal lets Git finish, for up to two minutes, so Stop can take that long to settle.

If Marshal itself ends unexpectedly three times in a row while it starts the same task, it no longer starts that task by itself and waits for you. **Continue** tries again.

When a pause calls for a plan change, review and approve the amendment. Press
`y` and then `Enter` on the terminal paused card, or click **Resume with amended
plan** on the Web Board. Both continue the same run with its merged work. Until
an approved amendment is ready, the card says so and shows the available
recovery choices.

When a final check pauses the run, use **Rerun the final check** on the paused card or **Continue** in the Web Board's Home or Work controls. In the terminal, use the paused card or choose **Continue** in the `Ctrl+K` palette for an Auto run. A Manual run uses its final-check command. The page shows the reason if the request cannot start. Each authenticated Web request during this pause is recorded in the project audit log, including one from a stale page.

When an owner decision is pending, typing `decide` or `approve it` in the
Marshal chat gives you the controls for the current card. In the terminal Board,
use **Ctrl+K** and select **decide the waiting card** to see the available
choices. On Web Board Home, the reply names the button as it appears on the
card. A separate run resume confirmation offers **Continue the run** and
**Not now**. A safety pause uses its own card and the button shown there.
Chat guidance leaves the decision pending until you answer.

Closing the terminal stops nothing. Run `marshal` in the project to return to the same Board.

Board keys act on the Board and are never typed into the line to the Marshal. That line takes typing only after `s` opens it (`to the Marshal › …`); `/` starts a command. A letter that is not a key where you are does nothing, and the footer says so. `Esc` closes the line and drops what was typed.

**What counts as a key press.** Only a single, deliberate key press acts on the Board.

- Text you type or paste while the line to the Marshal is closed is dropped as a whole. It is never run letter by letter, it cancels any question a key asked, and the footer says "Typing does nothing on the Board".
- A letter or digit acts a moment after you press it, and not at all when more typing follows at once. `Esc` or `Backspace` in that moment takes it back, and the footer says "Nothing was done."
- `j` and `k` move through lists. Pressed quickly one after another they are not typing.
- Press `Enter` a moment after opening a confirmation. It applies to the step named in the question. Typing a sentence cancels the question.
- `Ctrl+X` or `Shift+X` asks first. Press the same shortcut again a moment later to confirm **Stop**. Any other key, typed text or a click dismisses the question.
- In a picker, typed text closes the picker and chooses nothing. `Enter` chooses a row only a moment after the last letter, digit, `j` or `k`; the arrows move at once.
- `/` still opens the command line when you type a command in one go (`/view classic`, `Enter`). A command typed there, such as `/quit`, runs as typed.

On the Run, Inbox and Readiness pages, `Enter` shows the selected row in full and `Esc` closes it. On a task row this is the task card: state, title, writer and reviewer, model, files and why it waits, then the instructions the worker was given, the acceptance criteria, the check command, rework you asked for, where the work is (branch, worktree, hand-in commit), the last step with its time and outcome, and the last review in the reviewer's own words. `j`/`k` and `PgUp`/`PgDn` scroll a long card. `Enter` on a row never moves the keys to the chat. Press `Esc` to go home, where `Enter` opens the chat. The Readiness page offers no check by key: providers are checked when a plan first uses them, and `/provider check <name>` checks one now.

In the default edition's Auto and Manual modes, open an unmerged task card
and press **D**, then confirm with **Enter**. On the Web Board, open the task
in Work and choose **Drop task**. The task ends and its branch is kept.

When no provider can plan, the first-run **sign-in screen** (a project you have just set up with no provider installed opens in the [Console](console.md#first-use-a-missing-program) instead, except in the governed edition) owns the keyboard until you leave it, even when text was left in the composer. It takes only `g` (sign in to the provider it names), `r` (check again), `Enter` (go on to the Board without a Marshal chat), `q` (quit), `y` and `t` (the usage-counts question) and `a`/`m` (Auto or Manual). It has nothing to choose, and it does not show `/marshal model`.

### The action palette

Press **Ctrl+K** or **Space** and type to search. The five Home actions appear first. Type `/help` for the palette action list or `/help all` for the command reference. Search `keys help` to open the clickable keys overlay. Unavailable actions give a reason. `Shift+↑` and `Shift+↓` move in the list, as the arrows do.

- **Decide the waiting card** opens the decision, paused card or selected Inbox row and shows its own keys. On the **Accept architecture** card, Enter opens the Web Board at **Architecture**, where you can accept it.
- **Change the Marshal** opens the provider picker after you choose a work mode. Use the arrows, `j`/`k` or a digit to select a row, then press Enter a moment later. **Change task model for <id>** opens the task's model picker when its state and edition permit it. Use `/model` for the Marshal's model and effort.
- **Inspect task <id>** opens the task card, including its instructions, check command and latest review. **Open worker <name>** shows the live output of a running worker inside the Board; it follows the end, `k` scrolls back and `Esc` closes the view, never the worker. `Enter` on a lane of the Run page opens it too. The view holds the last 1,000 lines; when no output was kept, it says so. In the governed edition a Claude worker prints its result only at the end. In Auto the Web Board offers **Restart this worker**; in Manual you start each step yourself. In the Web Board, select a task under **Work** for its details, diff and transcript when available.
- **Open command completion** starts a slash command. Multi-line command results open in an answer overlay that scrolls with the arrows, `j`/`k` or the page keys. **Open the working-tree diff** runs `/diff`. In that view `s` goes to the next diff and `S` to the one before: the working tree, this branch against the main one, what the last turn of the chat changed (Codex reports that; other engines have no such entry), and the last 20 commits. `/diff branch`, `/diff turn`, `/diff <task>` and `/diff <commit>` open one directly. **Inspect MCP failure** opens the failure report when one exists.

### Views

From Home, choose views by name in **Ctrl+K**. The views keep their own keys. Press `Esc` or `1` to return from a Board view.

| Search | Terminal view | Web Board |
|---|---|---|
| Host | Temperature, disk and guards | Settings → This computer and run |
| Memory | Review queue and owner confirmation | Memory |
| Providers | Provider health and accounts. Inside the view, `v` verifies a harness and `r` routes around it, after confirmation. | Team |
| Plan | Task graph and plan versions | Work → Plan |
| Architecture | Architecture status. Inside the view, `o` opens the Web review. | Architecture |
| Verify | Verification results | Task review evidence under Work |
| Security | Run permissions and security details | Inbox for waiting requests |

`/view board` leaves the [Console](console.md) for the Board, for this session. `/view console`, or **Ctrl+K** and then **Return to the Console**, returns to it.

**Open the classic transcript** switches terminal layouts, as does `/view classic`. Search **Return from the classic transcript to the Board** or use `/view board` to return. The palette also opens the Marshal chat or a provider session. Workers run without a window: **Open worker <name>** shows what one prints. A provider session is a [conversation of your own](providers.md#conversations-of-your-own) that Marshal draws; `F11` returns from it. The **Architecture** browser action is available after choosing a work mode.

Use `w` to open the Web Board for task evidence. On the completion card, `d` opens the Web Board from the terminal and **View work** opens the Work tab in the browser. Answer approvals under **From you** on either Board. The terminal still accepts `/approve` for a pending authenticated decision.

When Marshal has saved a worker capture, the task drawer under **Work** and **Inspect task** in the terminal's **Ctrl+K** palette show **Retained worker evidence**. Open the displayed path from the project root to read the latest capture. Marshal masks credential values and private protocol excerpts in the saved text and keeps the surrounding output. A capture saved as a single redaction marker before this change cannot be recovered from that file.

### Memory view

Choose **Memory** from **Ctrl+K** or type `/memory` while the Board is shown. It is the terminal side of the Web Board **Memory** tab: one Memory tab, in two places. `/memory list`, `/memory search`, `/memory provenance`, `/memory peers` and `/memory inject` stay for reading and settings. It has two lists you act on, and `j` / `k` move across both in order:

- **REVIEW QUEUE**: candidates that workers proposed. `a` keeps the selected candidate as durable memory and `r` rejects it. Each asks for `Enter`, and `Esc` cancels.
- **AWAITING YOUR CONFIRMATION**: durable records that the Marshal or a worker saved with agent authority. `a` shows the selected record in full with a warning about the contract, and `Enter` confirms it as owner memory. A record taller than the screen scrolls with `j`, `k`, `PgDn` and `PgUp`; `Enter` confirms only after you have read it to the end. Task memory and private memory are not listed: they cannot be confirmed. Only owner-confirmed memory can be required by the project contract. A confirm makes the accepted contract out of date until the Marshal submits it again and you accept it. The answer line says so.

Below them, **CONFIRMED BY YOU** lists the memory you confirmed, newest first, for reading only. The keys do not select it.

`i` shows the selected record's fields and evidence. The header counts the records awaiting your confirmation and the records you confirmed. The footer offers `a` keep and `r` reject on a candidate, and `a` confirm on a record awaiting your confirmation. The confirm overlay says when the record's category does not bind workers. Editing, rejecting and tombstoning durable memory happen on the Web Board **Memory** tab or with `marshal memory`. See [Memory and MCP](memory-and-mcp.md).

### Chat toggle and other actions

**F11** switches between the Board and chat. From Home, use **Ctrl+K** to find **Review work**, **Show run status**, **List models**, **Check for updates** or a conversation of your own with Codex, Claude, OpenCode or Antigravity. The update check reports whether a release is available. To install, type `/update install` and confirm.

### Marshal chat

The conversation is always drawn by Marshal, on the left of the Board. Its title row is the **MARSHAL CHAT** strip: the provider and model, whether the chat is bound to this run (`● live`), the stage and how many requests it answered, then `[m] switch`. Click `[m]` to change the Marshal. The side that has the keyboard says **KEYS HERE**.

- **Moving**: click a side, press **F11**, or press `Alt` with the arrow toward the other side. On macOS, some terminals use `Option` with an arrow to move by a word instead; use **F11** or the mouse there.
- **Scrolling**: the wheel over the chat, `PgUp` and `PgDn`.
- **Writing**: `/` shows what you can do now, `@` finds a project file, and with an empty line `↑` and `↓` bring back what you wrote earlier. `?` in the empty line lists the keys.
- **Copying**: `Ctrl+Y` in the chat sends the Marshal's last reply to your terminal. Whether it reaches the clipboard is your terminal's setting.
- **Long pastes**: a paste of four lines or more shows as `[Pasted 214 lines]` and goes out whole. `Backspace` takes it out as one piece.
- **Your own editor**: `Ctrl+G` in the chat opens your message in the editor that `VISUAL` or `EDITOR` names. Save and close it, and the text is back in the box; nothing is sent until you press `Enter`.
- **Mistyped commands**: Marshal names the nearest command and runs nothing. `Enter` completes a command you began, and never takes one that only resembles it.
- **Earlier conversations**: `/sessions` lists this project's conversations with title and time. Type to search, `Enter` continues one, and the first row starts a new one, like `/view chat new`. After an upgrade from 1.0.x, `/sessions earlier` goes back to the conversation you had there. A conversation of another provider opens after you [change the Marshal](providers.md#choosing-the-marshal) to that provider.
- **Waiting messages**: a message you write while the Marshal is answering waits, and messages go in order when the answer ends. The Web says "Queued".
- **A message that was not sent** comes back into the input when the input is empty, with the reason. If Marshal cannot tell whether a message arrived, it says so and never sends it again by itself. `/view chat pending` shows the saved text, also of messages that wait in the project's other conversations. Later messages wait until you answer. Check the last replies first, then use `/view chat resolve <message-ID>` to mark it as dealt with; that never sends it again. The [Console](console.md#waiting-messages-and-earlier-messages) also offers **Send again**.
- **Text that starts with a path**, such as `/etc/hosts is wrong`, reaches the Marshal as your message, not as a command.

Versions before 1.1.0 could keep the Marshal's conversation in the provider's own window. That view no longer exists; [Upgrading](upgrading.md#upgrading-to-110) says what happens to one that is still open.

Questions the Marshal's provider asks before it uses a tool show under **From you**, in the terminal and on the Web Board. One answer is enough: the card leaves the other within about a second.

Your decision reaches the Marshal once. If Marshal cannot tell whether it arrived, it says so, does not send it again and keeps the question for you. After a restart of Marshal or its chat, open decisions are asked again, and answers from the old chat no longer count.

Notices Marshal writes to the Marshal itself are not chat messages. Each one is one Activity line (`Told the Marshal: …`); the Marshal still receives the full text. The same holds for run and approval notices: one Activity line each, and when several were waiting while the chat was closed (a replay) one line says how many arrived. A notice starts a turn of the Marshal only when the Marshal has something to do about it. That a run started is only an Activity line and an inbox note, a notice whose matter is settled before the Marshal can read it is not sent, and notices that wait together go as one message. The Marshal's inbox always keeps the full text, and a question for you (a **From you** card, an approval request) is never folded away.

The terminal bell rings only when you are needed (a **From you** card) or a run is done. A stopped run that asks nothing is a desktop notification only, with no bell. Desktop notices work on Linux and on the Mac. When the tool for them is missing, the Board says so once and names the install command, or links the tool's page.

When the chat's program exits three times in a row, each time within 30 seconds of its start, Marshal stops restarting the chat. The failed chat header, **From you** and **Activity** carry the last diagnostic. Open the Activity entry to read the full line. Press **Enter** on Board Home or run `/marshal chat` to retry.

---

## The Board in your browser (Web Board)

The Web Board is the Board as a simple web page. It updates live (at most four times a second) and works at phone width, so you can follow and steer a run from a phone through your own remote desktop to this computer.

- It opens in its own window, without tabs or an address bar, when Chrome, Edge, Brave or Chromium is installed, and otherwise in a browser tab. A snap or flatpak browser always gets a tab.
- `marshal board` in a shell prints a private one-use link, and `marshal board --open` opens the Board.
- It follows your system's Reduce motion setting. The terminal follows `MARSHAL_REDUCED_MOTION`.
- It starts with the Board but does not open a browser tab by itself: a click on **Web** in the status line, `w`, the palette entry **Open the Board in the browser** or `/marshal web` open it, each time on a fresh one-use link. To have it open at start, set `/marshal settings web-auto-open on` or `MARSHAL_WEB_OPEN=1`. When `w` opens your browser, it makes only the one link the browser takes, and the footer shows no link: for another screen, `/marshal web copy` puts a fresh link on the clipboard. On a computer with no display (`/marshal web`, or `w`), or when `w` or `/marshal web` cannot open the browser, select the private link in the answer or press `c` to copy it. Keep it out of recordings and shared terminals. Paste it into a browser on that computer.
- The background Marshal serves it, so closing the terminal leaves it running. `/marshal web copy` puts a fresh one-use link on the clipboard (with `pbcopy` on macOS), for a browser other than the one the Board opened. It listens on `127.0.0.1` only, at a random port, and never on the network.
- The link carries a private, random secret (`http://127.0.0.1:PORT/?t=…`) that works once. The page takes it out of the address bar and the history at once and trades it for the page's own secret, which it keeps for that browser tab only (a reload still works) and sends with each request. No cookie is used. A copy of the link left anywhere else (the clipboard, the browser's history, the command that opened the browser) is worthless once your page has opened; run `/marshal web` again for a new link, for example for a second tab. If a link was already used by something else when your page opens it, the Web Board shuts every page out and says so: open a new link. Without a link the page shows no data and can do nothing; a link from an earlier Board no longer works. **Do not share the link: anyone on this computer who has it can act for you on the Board.** It never goes to Activity, the Marshal chat or any file the Marshal reads.

### What the page shows

- At the top, one sentence of what is happening now and one **From you** line.
- The Home and Work run toolbar offers **Stop** and **Continue**. Select a task in **Work** to open its **Details** and see the actions available for that attempt.
- Owner requests appear one at a time under **From you** with two labeled buttons. A paused run shows the cause and one big button with the card's main action (for example **Retry T03 in a fresh session**, **Move to claude**, **Continue**) and at most two text buttons (for example **Wait until 21:10**).
- In Manual, when a provider has no limit left, a card asks what to do: **Move to** the named provider or model (`y`), **Wait for the reset** (`w`) or **Stop** (`x`).
- One box, **Tell the Marshal…**, with **Send**.
- Everything else (the card in full, Plan, Lanes, Tasks, Workers, the Marshal, Inbox, Activity, Marshal steps, Requests, readiness) under **Details** sections: closed on a phone, open on a wide screen.
- The page opens in the [Console](console.md); **More → Back to Board** shows this Home, and **Open Console** next to its title returns. Its keys are under [Console keys](#console-keys).

### Status line elements

On **Home**, choose **Open Console**, then **More → Status line**. Pick a preset or switch individual elements on and off. Drag a row or use its arrows to move it. What each element shows is listed in [The status line](console.md#the-status-line). Point at a shortened element to see its full text.

With one account, **Limits** can read `5h 42% used · resets 1h05m (14:05)`. That means the five-hour window resets in an hour and five minutes, at 14:05 local time. With two windows, each gets its own countdown when known. With one account per provider, **Who resets next** shows the reset for the tighter window or the time the account is due back. It stays hidden when Limits already shows the time. See [Limits and resets per account](providers.md#limits-and-resets-per-account).

The **Default** preset includes Limits and Model speed. **Who resets next**, **Tokens in context** and **Context gauge** are off by default. An older layout that exactly matches the previous Default follows the new Default. Other older layouts keep their order and choices, with Model speed and Who resets next added at the end, both off.

Both Console views use the same measurements.

- **Engine and model** is the model the Marshal's conversation uses now, also after you choose another with `Alt+P`; it is left out while it is not known. The effort level, such as `high`, is added when known.
- **Tokens in context** shows how many tokens the Marshal chat held in context on its last turn, for example `12.3k tok`. **Context gauge** shows the percentage used only when the model's window size is known. On the Web, point at the gauge to see the counts, such as `82k of 200k tokens`. Claude can report a token count without a window size.
- **Model speed (t/s)** divides total output tokens by total seconds spent on model calls across the most recent ten measured replies, or fewer if available. This includes subagent calls and excludes time spent running tools. It counts replies to your messages, and every window of the same Marshal shows the same figure. In Marshal's chat, Claude reports running totals for output tokens across all models and for model time. Marshal measures the change in both totals for each reply and hides speed without a valid pair. The first reply after a resume sets a starting point. A new session or model starts a separate average. Codex chat has no measured model time, so speed stays hidden. `<1 t/s` means a measured speed below one token per second.
- **Task progress** can show `2/5 · workers 3/12` for two tasks done out of five and three workers running out of a total limit of twelve. The worker count appears only while workers run and the maximum is known.

A finished task says what it took: `3m 10s · 4 files +80 −12 · 6.2k tokens · 33 tok/s`, on its card in the terminal and in **Runs** or **Tasks** on the Web. The time is that of the worker's program, the lines are those between the start of the task and its result, and the tokens are the ones the model wrote. What was not reported is left out: Codex reports no model time, so its tasks show no speed.

For an individual worker, check the lane on the terminal Run page or expand the task in **Runs** or **Tasks** on the Web. If an idle lane still matches an accepted or merged Claude or agy task with both measurements, `last task 38 t/s` covers that task alone. The figure disappears with the lane. Codex and OpenCode workers supply no matching model time.

### What you can do from the web

Only what the Board offers right now. Each button acts on the card the page
shows, once. A click on a card that has changed, or the same click twice, is
refused. The same request and approval binding apply on both surfaces.
The typed approval commands remain available for advanced workflows.

| On the page | The same as in the terminal |
|---|---|
| The paused card's named button, or `y` then `Enter` after a moment on Web Home | Press `y` and then `Enter` after a moment to take the action shown, such as **Retry the task**, **Continue**, or **Rerun the final check**. After a Manual worker finishes but MARSHAL cannot record its work, **Retry the task** tries to record the kept work again. |
| On the delivery card: the changes of each merged task, **Show all** for the rest of a long card, and **Ask for changes** with your reason. Nothing is delivered until you choose **Deliver**. | Tell the Marshal what to change (`s`) before you deliver from the card |
| **Stop** or **Continue** | `Ctrl+X` or `Shift+X` twice for Stop, or **Ctrl+K**, then **Continue**. |
| **Wait until …** | `w` on the paused card, then `Enter` a moment later |
| **Raw error** (omitted when the card has more than three actions) | `d`: the answer shows on the page |
| A decision card's buttons | `Enter` or `y` for the first choice under **From you**, or `n` for the second. The plan review keeps its own confirmation. |
| **Open Architecture** from the terminal card | Enter opens the Web Board at **Architecture**, where you can review and accept the proposal. Use `/marshal web copy` for a private link. Over SSH, forward the port in the link and open it in your browser. |
| **Comment** (plan and other cards; the architecture card has no Comment choice, so comment on the **Architecture** page) | moves you to the **Tell the Marshal…** box |
| **Retry in a fresh session** in the task’s **Details** | `/marshal retry <task> fresh-session`. Other task actions, including reassign and return for rework, also appear in the selected task’s **Details** when available. |
| **Tell the Marshal…** + **Send** (at most 2000 characters) | `s` on the Board opens or retries the chat as needed and sends the message as yours. On the Web, `/goal`, `/say`, `/msg` and `/handoff` run as typed commands. In Manual, you can give a step as a sentence (“Plan it.” or “Build order-12.”). |
| Every other card button (allow, deny, gates, the plan's reply, changed files, a change of goal, the question card, "what next?") | the card's own key after **Ctrl+K**, then `decide`, opens the card; the terminal home says `^K decide opens it here · w opens the web` |

In Manual, `/marshal retry order-12` on a returned task tells you it was returned
and directs you to `/marshal build order-12`. Both commands work in the terminal
and in **Tell the Marshal…** on the Web Board. You can also use **Build** for the
task on the Web Board's **Work** page when it is available.

The **Memory** tab lists project memory by category and state, with the search box on top and a view of the records awaiting your confirmation. On a wide screen the first record is open beside the list; on a phone the list comes first and a record opens in its place. States read **Proposed**, **Awaiting your confirmation** and **Confirmed by you**. A record opens with its full text and where it came from. Its **Confirm as owner memory**, **Edit**, **Reject** and **Tombstone** buttons work as the settings do: a preview first, then **Confirm**. Each one is bound to the record's revision, so a record that changed since you opened it is refused with "reload it and try again". An edit saves a new owner-confirmed record that supersedes the old one. A change to confirmed memory makes the accepted project contract out of date, and the page warns you before the preview.

Not offered on the page: quitting, copying a link to the terminal's clipboard, opening a terminal view, and the terminal's `s` (the page's **Type a correction** button edits one requirements line instead; **Confirm all** confirms them).

After each click the page says what happened: **Done** (with the Board's own answer; when the button runs commands, such as a retry and a resume, the page waits for them, up to 15 seconds, and says **Started** if they are still running), **Sent** or **Queued**, or **Refused** with the plain reason (a command that failed is refused with its error) (for example "The Board changed since this page showed it; look again", or "No Marshal chat is open"). Every action writes the Activity line the terminal key writes, plus "From the web: …".

A button works once and only for the card the page shows: if the card changed, or the same click arrives twice, it is refused and the page shows the Board as it is now. Nothing is loaded from the internet, and secrets that Marshal recognises are hidden.

### When a review returns a hand-in

Activity on the terminal and Web Boards names who returned the hand-in and
gives their reasons. When the primary reviewer accepts and the independent
reviewer sends the hand-in back, look for the independent reviewer's name and
findings. An owner return gives the owner's reason. In default-edition
Manual, a review that advises changes gets an Activity entry and the owner
still decides whether to merge or rebuild.

`task_get` includes the task's latest return, and `marshal_status` includes
the latest return for each task in the current or last run.

### When a check did not run

Marshal reads from what a check prints whether it ran. A skip line, a count of skipped tests or "no tests" makes it a check that was not run, not a pass. It cannot see a skip that says nothing: a check script file that skips its work, prints nothing and ends with 0 counts as passed. Let your check scripts fail, or say that they skipped.

### When a merge is refused

If a conflict or a stale base prevents an accepted task from merging, Activity
on the terminal and Web Board and the Marshal chat result name the refusal and
any conflicting files. In Manual, the message names the build command, for
example, “The merge of order-12 was refused: order-11 merged before it and also
changed shared.txt, so the two changes conflict; rebuild on the current base
with /marshal build order-12”. In Auto, the message says the task is rebuilt
on the current base when the run can continue on its own. If the run pauses,
the owner must resolve the pause before rebuilding can proceed.

### Interrupted work retries once

After a worker crash, a lost session or a worker exit following machine sleep,
Marshal can restart that task in a fresh session without asking. The worker’s
exit must be confirmed and the interruption must have a runtime code. Worker
output and a missing heartbeat cannot trigger this retry. The terminal’s Run
view and the Web Board’s Activity show one entry for the replacement, with the
cause. An attempt can trigger one replacement. Existing retry limits and pauses
still apply, and an **Escalated** task requires your choice.

An Auto run that was active when Marshal stopped can recover a lost session when
the Board starts again. An active Manual build can retry within its original
build order and deadline. A Manual build left behind by a stopped Marshal
follows the Manual recovery flow and waits for your next order.

### Out-of-limit pauses recover by themselves

In Auto, in the default edition, when a task cannot start because its provider is at its
limit and no provider has room, the run pauses, and the runtime (the host, so a
headless host too, not the terminal) recovers it. It moves the task to another
provider you left enabled that has limit left, or waits until a provider has
limit left and continues the run, and writes one Activity line saying which, for
example `Codex has no limit left: the build of T03 moved to Claude.` or
`codex reached its limit — I'll resume T03 when it resets (21:10) or when another provider has room.`
The paused card, its Inbox entry and its **Wait until …** button do not appear
while the runtime owns the pause, on the terminal Home and on the Web Board's
Home alike.

The runtime acts only on the coded provider-limit pause of a task that has not
started or was sent back, never on a task that is escalated, never on a run you
stopped with **Stop**, never on a task you gave to a provider with
`/marshal reassign` (that one only waits for its own provider), never to a
provider you switched off, and never to a provider whose limit it cannot read,
such as a pay-per-token account: if no provider shows limit left, it keeps
waiting and never continues on a reset time alone. It reads
`fresh-session-retry-limit` afresh before each recovery and acts at most that
many times per task; past that, or if you set it to `0`, the paused card comes
back and the choice is yours. When a worker reaches its limit in the middle of a build, the build
moves to another provider with limit left in the same way. In the
governed edition nothing is automatic: the card stays, and `/marshal reassign`
(or **Move to …**) is how you switch provider.

---

## Narrow terminals and ASCII mode

- **Size**: the home screen draws at any size; below about 40 × 10 its lower lines go. Beside the chat the Board gets half the window, and at least 60 columns while the chat can keep 40. The views need 80 columns on their own (60 beside the chat) and 12 rows; smaller, a view says the Board needs more space.
- **Colour**: truecolor when the terminal says so (`COLORTERM=truecolor`), 256 colours otherwise. `marshal tui --theme monochrome` draws the home screen in monochrome; `--theme high-contrast` styles overlays such as the palette, diff viewer and composer, while the home screen uses its usual colours; `NO_COLOR` or `marshal tui --no-color` turns colour off.
- **ASCII**: a locale that is not UTF-8 (for example `LC_ALL=C`), or `--no-color`, draws the home screen in ASCII:

```text
 MARSHAL . demo . Auto                     * RUNNING . 3 building . 1 reviewing . inbox 0 . 5h 80% . weekly 60% . 14:05
 -----------------------------------------------------------------------------------------------------------

 Now        3 building . 1 reviewing . 9 queued (4/12 done)

 From you   nothing

                        Enter chat   w web   s say   ^X stop   q quit                                  ^K more
 <status or composer>
```

### Status line editor in the terminal

In the terminal Console, press `Tab` if needed to reach **KEYS**, then uppercase `S` to edit the line.

| Key | Action |
| --- | --- |
| `↑` / `↓` or `k` / `j` | Select a row. |
| `Space` | Turn the selected element on or off. |
| `Shift+↑` / `Shift+↓` or `K` / `J` | Move the row up or down. |
| `1` / `2` / `3` / `4` | Apply Default, Lean, Repository or Everything, respectively. |
| `Esc` or `S` | Close the editor. |

The [elements and defaults](#status-line-elements) match the Web Console. In the terminal, Task progress and its worker count appear only for the current Manual run. An enabled measurement can be absent until the provider supplies it.

As either view narrows, speed and the clock go first, then the bars and token count. The line drops the worker count, shortens reset details, hides the model name and keeps just the more heavily used limit if needed. With less space it drops plan, folder, branch, context, task progress, reset information, limits and engine in that order. The terminal gives host warnings priority. Widening the view restores what fits without changing your layout.

---

## Architecture view and findings

On the terminal Board, press **Ctrl+K**, then `architecture`, to open the Web Board at **Architecture**.
On Home, **Ctrl+K**, then `decide`, shows the waiting card; on the architecture card, Enter
opens the review. In the terminal
Architecture view, `o` opens the review directly. Questions the Marshal writes to
`.marshal/proposals/` appear as Board cards at the end of its turn.

Open **Architecture** on the Web Board and select **Refresh diagram** to load the
current drawing and findings. Findings appear on parts, connections and areas.
Click one, or focus it and press `Enter` or `Space`, to select it and open its
popover beside the diagram. The selected element and its connections stay lit
and the rest dims. The popover shows the element's kind, purpose, files, what it
depends on and what uses it (or, for a connection or transition, its two ends),
then each finding's severity, status, source and file evidence. Close it with
its close button or `Esc`; `Esc` or a click on empty space also clears the
selection.

Use **All**, **Error**, **Warning** or **Info** to filter findings.
**Only problem places** focuses the drawing on places with matching findings.
These filters change the view, not the accepted architecture.

The review, comments and **Accept architecture** are in the Web Board’s
**Architecture** section, above the NOW diagram. A loading message appears
while the review opens. After a goal finishes, `/marshal architecture` opens
the accepted map. During acceptance, `/marshal web copy` copies a link to this
section. Browser Back walks the review’s own navigation steps first.

The review opens in **Technical** mode with the roomy diagram. **Logic**
shows the available actor lanes and state machines and
identifies their source. **Hybrid** keeps the Technical diagram and adds a
lifecycle shortcut to each block with linked logic. Accept is available once
the live proposal’s **Technical** drawing has loaded. Logic and Hybrid show
a hint to return to Technical. Click a part or
connection, or focus it and press **Enter** or **Space**,
to open its details and send a comment or change request. Use **Open
sub-architecture** in a part’s details to see its nested parts. Select a port
on either side of the diagram to jump to the connected part outside that level.
The roomy diagram uses the approved display language for part names and
connection captions. When a connection reaches a part deeper than the diagram
shows, its line attaches to the nearest visible container. Move around with the
controls in [Moving around a diagram](#moving-around-a-diagram), or click or
drag on the minimap. In **Logic**, click a step or a transition label to light
its transitions and see its kind, lane, incoming and outgoing transitions and
source. **Classic layout** provides area selection.
**Roomy layout** switches back. If the roomy drawing fails to load, the page
reports the error and displays the classic drawing.

The **Builder** picker uses the same provider limit readings as the Web Board
header and **Team**. Open the part to see the latest reported figure.

To write to the Marshal from the review, select a part or connection and, in
its panel, choose **Comment** or **Change request** in the request type list
(nothing is chosen at first; submitting without a choice says "Choose Comment
or Change request first."), write your text under **Write to Marshal** and
choose **Submit to Marshal**. When the Marshal answers with a question, the panel shows **Answer
questions**: write your answer and choose **Send answer**. The answer continues
the same request and keeps its type.

The review shows the Marshal's reply in the part panel. On a review built from
the project summary, Marshal sends your request to the Marshal chat
once per submission, and one reminder if the first turn ends without a reply. If the request goes unanswered, the
review says **The Marshal did not answer this request.** Use **Retry request**
to send the same request again or **Withdraw
request** to clear it and keep it in **History**. Both actions are available
while the request is running. History also offers these actions for area
requests and other selections you have closed. Withdrawing frees **Submit
to Marshal**. In Auto it also removes that request's block on **Accept
architecture**. In Manual you can accept while the request is running, needs
clarification, or went unanswered, including after a restart. A late reply
cannot change the revision you accepted.
Retry and withdraw are on the Web Board's **Architecture** page only; the
terminal card has no key for them.

In Technical and Hybrid modes, **!** marks findings on the relevant block,
connection, or area. The badge colour shows the highest severity, and area
headers count findings using the proposal’s current hierarchy. A finding that
recurs in the live check is shown as open. Select a badge to see findings,
file evidence (with line numbers where available), source, and status in a
popup. Finding titles and evidence use the Web Board’s redaction. Use **Up**
and **Down** to scroll the popup when its close button has focus. Block
dots show the function inventory status. Select a dot to see the functions
and their statuses. **Esc** closes the popup. Findings and function status
describe the live review. In History, the selected
revision’s component paths determine which logic views are available.
Before and after lifecycle comparisons identify steps by ID and lane order.
Acceptance and change requests stay in the review. When recorded delivery and
conformance results are available, component badges show **built** or
**differs from the architecture**. Code merely being
present does not prove that a run built it. Above the diagram, the drift badge
reads **DRIFTED**, **PARTIAL** or **PENDING** with its reason; drift recorded by
Manual runs keeps it at **DRIFTED** until you close those findings.

### Moving around a diagram

These controls work in both the NOW diagram and the review diagram
(Technical, Logic and Hybrid) in the Web Board's Architecture section.

| Input | Action |
|---|---|
| Wheel | Scroll up and down |
| Shift + wheel | Scroll sideways |
| Ctrl or ⌘ + wheel, trackpad pinch | Zoom about the pointer, from 25% to 400% |
| Drag (mouse, pen or one finger) | Pan; a drag never selects |
| Two fingers | Pinch to zoom |
| −, +, **Fit**, **100%** | Zoom out, zoom in, fit the drawing, actual size |
| Arrow keys | Pan the focused drawing |
| `+` / `-` | Zoom in / out |
| `0` | Fit |
| `1` | 100% |
| Click, or `Enter` / `Space` on a focused element | Select it and open its details |
| Click on empty space, `Esc` | Clear the selection |

**Fit** may go below 25% so that a large drawing fits; zooming from there never
jumps. Each Web Board drawing keeps its zoom when the view redraws. The page
scrolls as usual outside the drawing.

## Architecture lifecycle

The project has one living architecture. For its baseline, the Marshal describes the whole project, with all parts marked new. Each later goal proposes the next revision: the Marshal keeps existing parts, describes what each connection carries, and ties the requirements to components.

Press **Ctrl+K**, then `architecture`, on the terminal Board, or use **`/marshal architecture`**, to open the Web Board at **Architecture**. On the Web Board, use the Accept architecture card or **Show the review here** in **Architecture** to prepare a pending review. On the terminal Board, **Ctrl+K**, then `decide`, opens the waiting card. From that card, press Enter to open **Architecture**. The review header shows `rev N → N+1 · proposed` while waiting and `rev N · current` after acceptance.

In default Auto, Marshal approves the imported plan and starts work. If the
plan reduces guarantees, Marshal asks you once before approving. If delivery
pauses for architecture, use **Open Architecture** on the Web Board to
review the pending contract or generate a revision for the integrated code.
Accept the revision, then retry from Home. After the final check passes, the
run waits on one `Deliver to <branch>` card.

Thin grey borders and edges show current parts. Bold blue solid borders and edges show additions, with a “new” tag on parts. Changed parts have a solid amber outline and a “changed” tag; changed connections have an amber highlight. Open a part or connection to see its before and after fields. Removed parts are faded and struck through. Use **Only this goal’s changes** to focus on the proposal while keeping connected existing parts as context.

Comment on the drawing, choose builders if available, and select **Accept architecture** when ready. In Manual, accepting records the architecture for your next order. **History** lists revisions with their date, goal, run, and who accepted them. Select a revision to inspect its drawing and changes against the preceding revision. Return to the latest architecture to comment or accept. A revision waiting for your Accept is listed as "rev N · proposed, waiting for your Accept"; "No revisions recorded yet." appears only when nothing is proposed or accepted. **Full screen** (or the `f` key) makes the map, its toolbar, the part panel and **Accept architecture** fill the whole browser window, over the Web Board's sidebar and header (and its bottom bar on a phone); a small drawing is scaled up to a readable size and centred. Your zoom, selection, open panel and unsent comment are kept. In the Web Board, **Exit full screen** stays above the review toolbar even when it wraps. Press `f` again or press `Esc` with no part focused to leave full screen. **Full screen** also works when the review is opened on its own.

After a run, components whose paths were changed can show **built**. A failed conformance check marks them **differs from the architecture**, so you can see where the implementation needs attention. These marks appear when the run supplies conformance results.

### Board buttons under `marshal serve`

When the project runs under `marshal serve`, Board buttons and one-use Board
links need a local secret. Marshal creates it by itself, in a private file in
your home folder (`~/.marshal-operator/credential`), and never gives it to a
worker or a provider. You do nothing.

In the default edition, that secret is enough. Marshal refuses every request of an agent that names this folder, and Claude Code gets the same rule from Marshal. This stops the plain ways to the file. It does not contain a hostile agent: the default edition runs agents as your user without a sandbox of Marshal's, so a program that sets out to read the file can do so, and can then answer Marshal's questions in your place. Use the governed edition when that matters; there the operating system closes the folder to workers.

In the governed edition, Marshal also runs a test when the host starts: it
checks that a worker inside Marshal's confinement can reach the sockets it was
given, and cannot reach Marshal's own control sockets, tmux, or any other
local socket on this computer. Until that test passes, you can watch the run
but buttons and links are refused, and `marshal serve` reports:
`operator mutations disabled: worker socket allowlist exclusion has not been proven`,
followed by the reason when there is one. A test that could not run counts as
a failed test.

The test covers workers that Marshal starts. It is not a general guarantee
against other programs that run under your account. What the governed
confinement covers, and what it does not, is described in
[Provider sandboxes and governed confinement](configuration.md#provider-sandboxes-and-governed-confinement).


### Manual planning controls

Choose Manual before your first goal; Auto is locked in 1.1.0 and comes back soon. Both Boards show the current
mode and offer the actions for the active Manual goal. The commands and button
names are in [Manual planning](how-it-works.md#manual-planning); a
step-by-step start is in
[Working in Manual](getting-started.md#working-in-manual).

On Web Home, give Manual steps in **Tell the Marshal**. The Manual button row
is available on other pages, and **Save goal** is available on Home for the first
goal. Try “Review order-12 and order-13, then merge both, then build order-14.”
The terminal chat takes the same order. **Saved commands** shows its number,
current step and cancellation command on both Boards. Type
`/marshal stop <number>` in the terminal or in **Tell the Marshal** to
stop the remaining sequence. **Activity** keeps the review reasons and step
outcomes across restarts.
The terminal chat supports these orders with every provider that can be the
Marshal, including for compatible Manual runs opened after an upgrade.
Type the order as one sentence. A message with a line break goes to the Marshal as
you wrote it.
See [Say it in the chat](how-it-works.md#manual-planning) for more examples.
`/say`, `/msg` and `/handoff` work in the Web chat box as in the terminal.

After preparing tasks, the terminal **Run** view and Web **Work** page show
**Task workers**. The receipt names the drafting provider and the assigned
workers. Look in **Activity** for any worker model Marshal corrected while
saving the draft.

**Commands during a task review.** Type `/marshal merge order-N`,
`/marshal retry order-N`, `/marshal build order-N` or `/marshal review order-N`
on the terminal Board or in the Web Board's **Tell the Marshal** box. Commands
for other tasks start right away, subject to their normal checks. If you
name the task under review, both Boards show a line such as
`merge order-12 waits for the review of order-12`. Marshal saves that command
for the named task, keeps it through a restart, and applies it after the
review with the usual checks. Activity reports the result.

When a hand-in passed its task check, **From you** can offer your merge even
after a review returns it. The terminal and Web Board show the review warning
and its first reason. Type `merge order-12` in either chat. In the terminal,
you can also confirm the merge with `y` then `Enter`, or type
`/marshal merge <task>`. On Web Work, choose the task's merge action and
confirm it.

**Orders in the chat (default edition).** Open the Marshal chat (`F11` or
`Enter` on the Board) and say what you want. The chat does plain orders itself
(edit, run commands and tests, commit, push when asked), like the provider's
own CLI. When you ask for a worker, a worker starts on a new task in its own
run, even while other orders build. A named function, such as architecture
or review, runs on its own. During a running step, such as a worker's
hand-in check, a review, a merge or the final check, Marshal saves notes,
rebuilds, send-backs and new tasks from the terminal chat and **Tell the
Marshal** on the Web Board. The reply says which step the order waits for,
for example "saved; applies when the hand-in check finishes." Marshal keeps
the orders through a restart and applies them in order at the safe point. A note
for a task under review applies to its next build. A merge requires your
explicit command.

**Merge.** Worker orders for one goal share one run. A merge puts the order's
work on your branch when it is the run's last open task; otherwise it lands on
the run's integration branch and the run is delivered when its last task
merges. Review and close are optional. A built order's **From you** line
reads "is built: merge it to put it on your branch (a review first is
optional)", or "merge it into the run's integration branch" while other tasks
are open, and the Web Board offers **Integrate** on a hand-in too. To send a
hand-in back, use the action palette or `/marshal return <task> <reason>`; the
reason carries into the rework. `/marshal close` on a paused run closes it
without delivering, keeps merged work on the integration branch and says where
unmerged work is.

**No guard and no typed requests.** In Manual no guard card asks you to keep
or undo changed files. Owner decisions wait under **From you** on the Board.

**The A answer.** The permission questions of a Claude Code Marshal appear under
**From you** on the Board.
The Inbox also has an advanced **A** shortcut, which allows for this chat session in Manual,
like the provider's own "always allow". Later asks like it are allowed without
asking again until the chat restarts. "Like it" is never wider than what you
saw: a shell command with the same first two words (`go test ./a` covers
`go test ./b`); a file tool for files inside the project; a web fetch for the
same host; an MCP tool by its name. These still ask each time: every Git
command that is not a plain read (commit, push, `clean`, `restore`, `pull`, a
branch or tag change, a config change, also behind `git -C`); a command that
chains or wraps others (`;`, `&&`, `|`, `$(…)`, a redirect, several lines,
`sh -c` in any spelling, `env`, `find`, `ssh`, `docker`, an
interpreter and the like); a file outside the project, in MARSHAL's state
folder, or an agent, tool or hook configuration file. A command whose second
word is an option, or that runs whatever comes after it (`go run`, `npx`), is
covered only when the same command comes again. A grant never refuses
anything: what it does not cover is asked. A command that runs `sudo`, `doas`,
`sudoedit`, `su`, `pkexec` or `run0` is never offered for approval: Marshal refuses it and says so in Activity.

**Long steps.** A step you order in the chat that takes long keeps running:
the Marshal is told that it still runs, and the result then appears in the
Activity. An order whose build could not start still keeps its task: the
Marshal is told why and to build that task, not to order it again.

**Architecture.** An architecture you order in the chat gets an Accept
architecture card on the Board. From the card, press Enter to open the Web Board at
**Architecture**, where you can review and accept the
proposal. The Web Board lets you save a goal before a run exists and open
its review with **Open architecture review**. On the terminal Board, use `/marshal architecture` to open the review.
From **Ctrl+K**, choose the **Architecture** view to see the saved review for the current goal. **Open** returns you
to its review in the Web Board. When a project contract (the architecture
the Marshal submitted) waits for approval, its card opens that review.

In the Web Board's **Tell the Marshal** box or the terminal Board's command
composer, type `/goal <sentence>` to set a new goal or change the current one
(once a plan is running, the sentence asks the Marshal to amend the plan; a
major amendment waits for your approval on a card, a minor one applies on its
own and shows one line in Activity). `/marshal amend <sentence>` is the same
command. `/goal add-constraint <text>` and `/goal rm-constraint <id|text>`
change the goal's constraints. Use `/goal cancel <reason>` and then
`/goal cancel confirm` to cancel it. `/help` shows the short overview and
`/help all` the full reference (`/marshal help` is the same), and `/status`
shows the run, its tasks and what waits for you (`/marshal status` is the
same).
