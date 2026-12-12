# The Board and Keyboard Shortcuts

The Board is Marshal's control centre. In the terminal it is one short **home screen**: what is happening, the one thing needed from you, and five keys. The Web Board, in your browser, is the full interface: the plan, lanes, tasks, workers, activity, the Marshal's steps and requests, the readiness checklist, and every card with its buttons.

`marshal` opens it in a tmux workspace. The Marshal chat docks on the left when you open it; the Board stays on the right. The chat opens in the provider's own interface by default, and its header shows which form is active. `/view chat native` selects Marshal's own chat for the project, where Marshal shows the messages and replies itself; `/view chat tmux` selects the provider's own interface again. In these commands `native` means Marshal's own chat, not the provider's interface. The Web Board starts with the Board, but no browser tab opens by itself: press `w` to open it.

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

- **Top line**: `MARSHAL · <project> · Auto` (or `Manual`; `choose mode` before a mode is chosen) on the left. On the right: the state with its mark (`○ READY`, `● RUNNING`, `◆ YOUR TURN`, `PAUSED` …), the building and reviewing counts while a run is on, the inbox, the Marshal's `5h` and `weekly` limits (percent left, left out while unknown) and the clock. When it does not fit, parts drop from the right: the clock first, then `weekly`, then `5h`.
- **Now**: one line. During a run: the tasks building, reviewing and queued, with `(done/total done)`; before one: `waiting for a goal`, or what the Marshal is doing.
- **From you**: `nothing` (with the next thing you will be asked), or the one thing that needs you:
  - a safe step, named with its key `y`: retry a stuck task, move it and continue, resume, wait, confirm all the requirements (`y` does it in one press, and so does `Enter` on the open card; `s` types a correction). For every other step `y` asks first, and `Enter`, pressed a moment later, does what the card's main button does, once;
  - one owner decision card at a time, as one line plus its keys line (`⏎ or y merge n not now`); the key line then reads `⏎ yes   n no   s say   q quit` (with `^X stop` while workers build or review). Permission requests, setting raises, credential reads, delivery confirmations and task approvals show the same title on Web and terminal; the Web Board shows every detail. Press `Enter` or `y` for the first choice, or `n` for the second. On Web Home, click either button. After you answer, the next waiting card appears here.
  - the Auto/Manual question of a new project, the usage-counts question and the first-run sign-in rows show here too, not as extra rows.
  - in the governed edition, a drafted plan is one `Approve plan` card (`⏎ or y Approve the plan n Not now`; on Web Home, **Approve the plan** or **Not now**). It approves exactly the plan revision it shows, and the Web card lists the plan's tasks. If the plan changed first, nothing is approved and the card says so. `n` sets it aside until **Show plan approval** brings it back. `/marshal approve` stays as the typed alias. The default edition approves the plan by itself and shows nothing; only a plan that reduces guarantees asks you once.
  - the one-time crash-report question, asked at the first crash: `Send crash reports?` (`⏎ or y Always send n Never send`; on Web Home, **Always send** or **Never send**). Nothing is sent until you answer. The answer is kept, so it is not asked again; `/marshal settings crash-reports always|never|ask` changes it later.
  - for a plan review or paused run, **Ctrl+K**, then `decide` opens its details. For architecture acceptance, **Ctrl+K**, then `architecture` opens the review in the Web Board.
  - in Auto, while an architecture revision waits for your Accept: `Approve the plan first; the architecture Accept comes after it` when the plan still waits, or `Accept the architecture (rev N) · building continues; delivery waits for your Accept` while tasks build. Building does not wait for the Accept; only delivery does.
  - after the final check in default Auto, one `Deliver to <branch>` card. Press `Enter` or `y` on the terminal card, or **Deliver** on Web Home. Press `n` or click **Not now** to set the card aside while the verified work waits for you. When the other cards are cleared, **Show delivery actions** brings back the choices on Home. In the terminal, press `Enter` or `y` when that action appears.
  - the Marshal asked you something in its chat and waits: `⏎ open chat`;
  - anonymous usage counts on first use: `y`, then `Enter`, keeps them on; `t` turns them off (docs/telemetry.md lists every field);
  - agy not signed in: `g` opens its sign-in window.
- Decisions belong to their run or goal. When a run closes and the next goal's run starts, or you give a new goal, the old run's "what next?" card, the earlier goal's question and its requirements card leave the Board, the Inbox and the Web Home, so **Ctrl+K**, then `decide`, opens the decision that waits now. A question the Marshal asks after the new run started stays.
- **Not on the terminal home**: the Next, Web, Host, Update, Work, Lanes, Tasks, Marshal and Activity rows. The Web Board (and the Run page: **Ctrl+K**, then `run`) shows them: the Web link status (the Web Board's private link is never on the home screen; `w` opens it, and with no display the answer shows the link), a newer release (`MARSHAL <tag> is available · /update install`: nothing is downloaded or installed until you type `/update install`, or run `marshal update install`, and confirm), the host and MCP notices, the active work against the cap, each lane's task and time (`STALE` when its worker went quiet), the tasks not merged yet with why they wait, the Marshal's provider, model, effort, context and quota left, and the latest Activity line. The Marshal's `5h` and `weekly` limits are in the header. The thermal cap needs no answer from you: when the machine runs hot, Marshal starts fewer workers by itself (half, never fewer than 2), writes one Activity line (`machine hot · starting at most N workers until it cools`) and lifts the cap with one more line when the machine cools. It holds in both editions, is kept in memory only, changes no setting, never stops a running worker and raises no inbox request. While the Marshal reviews, checks or merges a task whose worker has finished, the header and **Now** name it (`REVIEWING · top-words in review`, where `0 workers` would stand): that step is work, not a stall. After a Manual run closes, the home shows it as done and **From you** says `nothing`: the "what next?" card belongs to Auto (and to the governed edition).

The home screen draws at any size down to about 40 × 10: the blank rows go first, then the lower lines. The key line stays on the second-last row; a status that wraps takes the one last row, cut to fit.

### Run, Inbox and Readiness

Three pages show the rest of what the Web Board shows, in the terminal. Open them from the **Ctrl+K** palette (`run`, `inbox`, `readiness`); bare `r`, `i` and `c` do nothing on the home. `Esc` or `1` returns to the home. `j`/`k` or the arrows move the selection, which stays on the same lane or task while the list changes or the window is resized; `PgUp`/`PgDn` move a page.

- **Run** (palette, `r`): the stages, progress, ETA, merges per hour, rework, token total and throughput; every lane with its provider, model, task, step, elapsed time, last signal and why it waits; every task with its writer, reviewer and why it waits (code, blocker, until when); Activity; the Marshal, its steps and requests with their answers; and the chat's health (bound, answers, restarts, rebinds, resends). At 120 columns or more Activity and the Marshal sit beside the work.
- **Inbox** (palette, `i`): the From-you line, the decision and paused cards, every queued item, each approval with its age and expiry, and what each waiting task waits for. Answer owner requests directly under **From you** on Home.
- **Readiness** (palette, `c`): the readiness checks with their hints, the defaults, the provider caps and limits (percent left, window, reset; the readiness check reads the account workers run with, and every other account, such as each Codex home, is listed with its label, plan and masked email) and the host.

The terminal Run page and the Web Board's Workers table show one row per worker invocation. Three workers on the same OpenCode model have separate rows such as `opencode-1`, `opencode-2` and `opencode-3` (the Web Board says "opencode · worker 1" and keeps the lane name in the task details), each with its task and assigned model. See [Concurrency](configuration.md#concurrency) to set the number of lanes.

Home shows the number of live workers on the TUI and the Web Board. The Work view shows which tasks are waiting and which workers are running.

---

## Keys

| Key | Action |
|---|---|
| `Enter`, `w`, `s`, `Ctrl+X`, `q` | The five keys of the home (its key line: `⏎ chat   w web   s say   ^X stop   q quit`, with `^X stop` only while workers build or review). |
| `Enter` | With no **From you** decision showing, open the Marshal chat, start it if closed, or retry it after a failure. |
| `a` or `A` / `m` or `M` | While the Board asks you to choose a work mode, press `a` or `A` for Auto, or `m` or `M` for Manual. This also works while the first-run sign-in screen is open. Activity confirms the choice, and the Marshal chat starts with the selected mode’s briefing. A chat you opened earlier restarts with that briefing. |
| `F11` | Switch between chat and the Board. From the Board, F11 opens chat or retries a failed chat. In tmux, `Alt+←` moves to the chat and `Alt+→` to the Board. |
| `Enter` / `y`, `n` | On Home, answer the **From you** decision card. The keys beside the choices show what each answer does. |
| `y` | With no decision card, open a confirmation for the step named in **From you**. Press `Enter` a moment later to run it. Pressing `y` again keeps the confirmation open. On the requirements card `y` confirms all at once (so does `Enter` on the open card), and `s` opens the line to type a correction. In Manual, the step can be a build, review, merge, final check or delivery. After fixing a missing Git identity, confirm the build again to retry. |
| `w` | Open the Web Board in your browser. With no display, the answer shows its link (as `/marshal web` does). |
| `s` | Say something to the Marshal: opens the composer; type and press `Enter`. |
| `a` | Not a key on the home: from **Ctrl+K** (`architecture`) or typed as `/marshal architecture`, after choosing a work mode, it opens the Web Board at **Architecture**. It never accepts one. |
| `o` | Not a key on the home: from **Ctrl+K** (`decide`), it opens the card that waits for you (a decision, the paused card, or the selected Inbox row); with no card it says so. On the **Accept architecture** card, Enter opens **Architecture** in the Web Board; that is the card's only key. You accept there, not in the terminal. |
| `m` | After choosing a work mode, choose the Marshal's provider (`/model select <provider> <model>` chooses its model; see [Providers](providers.md#model-selection-and-configuration)). In the picker `↑`/`↓` (or `j`/`k`) and a digit move to a row and `Enter`, a moment later, chooses it; typing there chooses nothing and closes the picker. `/marshal model <provider>` does the same by name. Marshal chooses the planner by itself at first start; neither is shown on the first-run screen. |
| `r`, `i`, `c` | Not keys on the home (the footer says the key does nothing here). **Ctrl+K**, then `run`, `inbox` or `readiness`, opens the Run, Inbox or Readiness page. Bare `2`, `3`, `4`, `7`, `8`, `b` and `h` are the same: the views open from the palette. |
| `d` | The one diff view, the same as `/diff [staged\|unstaged\|untracked]`. There is no function key for it. |
| `Ctrl+K` (`^K more` on the home) or `Space` | Open the action palette, where everything but the five home keys lives. `Space` opens it a moment after you press it (a sentence that starts with a space opens nothing); `Ctrl+K` opens it at once. |
| `/` | Type a command, such as `/marshal settings` or `/task-model T03` (the model a task runs on). Alerts are the `notifications` setting: `/marshal settings notifications on\|off` (the old `/notify` still works as an alias). Every setting, its default in each edition and when it applies is in the [settings reference](configuration.md#settings-reference). |
| `?` | Every key. |
| `q` | Leave this terminal. Press `Enter` a moment later to confirm, or `Esc` to stay. Inside tmux, `Enter` or `d` detaches this terminal and work keeps running. A standalone terminal that owns running work stays open until it finishes or you use **Stop**. |
| `Ctrl+X` twice | **Stop**. Press again a moment after the question, within ten seconds. |
| `Ctrl+C` | Interrupt, innermost first: it closes an open overlay (palette, help, picker, diff) or clears typed text before it stops a running command (a Manual build, review or merge among them), and Activity says when it stopped one. With nothing left to interrupt, press it twice to leave. |

**Typing a sentence on the Board.** Every letter and digit on the Board is a key, so each waits a moment before it acts. When more typing follows at once, no key acts: the text is dropped and the footer says how to write to the Marshal (`s`, then type). A sentence typed straight after `s` keeps its `s` in the line to the Marshal. A single key acts a moment later, as before; `Esc` or `Backspace` in that moment takes it back. `j` and `k` (moving through a list) and `s` act at once.

### Stop and Continue

Use **Stop** from Board Home with `Ctrl+X` twice, type `/stop`, or click **Stop** on the Web Board. Stop pauses running execution, stops workers and keeps worktrees, branches and hand-ins. Use **Continue** from the action palette, type `continue` in the Board composer, or click **Continue** on the Web Board. Continue resumes work stopped here. When there is nothing to restart, Continue checks recovery for the open run. Safety limits and approvals still require an answer to the decision on the Board.

Closing a tmux terminal detaches it. Run `marshal` in the project to return to the same Board.

Board keys act on the Board and are never typed into the line to the Marshal. That line takes typing only after `s` opens it (`to the Marshal › …`); `/` starts a command. A letter that is not a key where you are does nothing, and the footer says so. `Esc` closes the line and drops what was typed.

**What counts as a key press.** Only a single, deliberate key press acts on the Board.

- Text you type or paste while the line to the Marshal is closed is dropped as a whole. It is never run letter by letter, it cancels any question a key asked, and the footer says "Typing does nothing on the Board".
- A letter typed within a second of the `o` that focused a card ("ok", "on it") is typing too: the focus that `o` opened closes again, as it does when any text is typed straight after it, and nothing on the card runs.
- A letter or digit acts a moment after you press it, and not at all when more typing follows at once. `Esc` or `Backspace` in that moment takes it back, and the footer says "Nothing was done."
- `j` and `k` move through lists. Pressed quickly one after another they are not typing.
- Press `Enter` a moment after opening a confirmation. It applies to the step named in the question. Typing a sentence cancels the question.
- `Ctrl+X` asks first. Press it again a moment later to confirm **Stop**. Any other key, typed text or a click dismisses the question.
- In a picker, typed text closes the picker and chooses nothing. `Enter` chooses a row only a moment after the last letter, digit, `j` or `k`; the arrows move at once.
- `/` still opens the command line when you type a command in one go (`/view classic`, `Enter`). A command typed there, such as `/quit`, runs as typed.

On the Run, Inbox and Readiness pages, `Enter` shows the selected row in full and `Esc` closes it. On a task row this is the task card: state, title, writer and reviewer, model, files and why it waits, then the instructions the worker was given, the acceptance criteria, the check command, rework you asked for, where the work is (branch, worktree, hand-in commit), the last step with its time and outcome, and the last review in the reviewer's own words. `j`/`k` and `PgUp`/`PgDn` scroll a long card. `Enter` on a row never moves the keys to the chat. Press `Esc` to go home, where `Enter` opens the chat. The Readiness page offers no check by key: providers are checked when a plan first uses them, and `/provider check <name>` checks one now.

When no provider can plan, the first-run **sign-in screen** owns the keyboard until you leave it, even when text was left in the composer. It takes only `r` (check again), `Enter` (go on to the Board without a Marshal chat), `q` (quit), `y` and `t` (the usage-counts question) and `a`/`m` (Auto or Manual). It has nothing to choose, and it does not show `/marshal model`.

### The action palette

`Ctrl+K` (or `Space`) opens the palette with the five home keys first: open the Marshal chat (`Enter`), open the Web Board (`w`), say to the Marshal (`s`), **Stop** (`Ctrl+X`) and quit (`q`). Type a word to search the rest: the Run, Inbox and Readiness pages, the views (the Providers view names each account by label, plan and masked email), the architecture, deciding a waiting card, **Continue**, change the Marshal and help. An action that cannot run now shows why. Owner decisions appear under **From you** on Home.

The **change the Marshal** action opens the same picker as `m` and changes the Marshal’s provider for this project. `/model` is the one model-and-effort choice: it lists the models with their efforts and sets both (`/model <provider> <model> <effort>`); `/models` and `/effort` are aliases of `/model list` and `/model effort`. `/model select` sets a provider’s model preference, and `/task-model` (typed, an advanced command) picks the model for one task.

### Views

The views open over the home screen and keep their own keys; `Esc` or `1` returns. Open them from **Ctrl+K** (`Open <name> view`); the digits and letters below are the palette's keys for them, and are not keys on the home itself.

| Key | View |
|---|---|
| `2` or `h` | Host |
| `3` | Memory |
| `4` | Providers (`v` checks the next provider; `Enter` runs the check) |
| `7` | Plan (after a run starts) |
| `8` or `b` | Architecture status. Press `o` or click **[o] open** to open the review on the Web Board's **Architecture** page. |

Use `w` to open the Web Board for task evidence. On the completion card, `d` opens the Web Board from the terminal and **View work** opens the Work tab in the browser. Answer approvals under **From you** on either Board. The terminal still accepts `/approve` for a pending authenticated decision.

### Memory view

`3` opens the Memory view, and so does a bare `/memory` while the Board is shown. It is the terminal side of the Web Board **Memory** tab: one Memory tab, in two places. `/memory list`, `/memory search`, `/memory provenance`, `/memory peers` and `/memory inject` stay for reading and settings. It has two lists you act on, and `j` / `k` move across both in order:

- **REVIEW QUEUE**: candidates that workers proposed. `a` keeps the selected candidate as durable memory and `r` rejects it. Each asks for `Enter`, and `Esc` cancels.
- **AWAITING YOUR CONFIRMATION**: durable records that the Marshal or a worker saved with agent authority. `a` shows the selected record in full with a warning about the contract, and `Enter` confirms it as owner memory. A record taller than the screen scrolls with `j`, `k`, `PgDn` and `PgUp`; `Enter` confirms only after you have read it to the end. Task memory and private memory are not listed: they cannot be confirmed. Only owner-confirmed memory can be required by the project contract. A confirm makes the accepted contract out of date until the Marshal submits it again and you accept it. The answer line says so.

Below them, **CONFIRMED BY YOU** lists the memory you confirmed, newest first, for reading only. The keys do not select it.

`i` shows the selected record's fields and evidence. The header counts the records awaiting your confirmation and the records you confirmed. The footer offers `a` keep and `r` reject on a candidate, and `a` confirm on a record awaiting your confirmation. The confirm overlay says when the record's category does not bind workers. Editing, rejecting and tombstoning durable memory happen on the Web Board **Memory** tab or with `marshal memory`. See [Memory and MCP](memory-and-mcp.md).

### Function keys

`F1` help, `F2` review, `F4` status, `F5` models, `F7` native Codex, `F8` native Claude, `F9` native OpenCode, `F10` update check (it only says in one line whether a release is available; installing stays typed: `/update install`), `F12` native Antigravity. `F6` appears only after an MCP failure and shows what failed.

On these keys "native" means the provider's own program: `F7`, `F8`, `F9` and `F12` open Codex, Claude Code, OpenCode or Antigravity itself in its own window. (In `/view chat native` the same word means Marshal's own chat.)

### Marshal chat

The docked chat's pane title is the **MARSHAL CHAT** strip: the provider and model, whether the chat is bound to this run (`● live`), the stage, how many requests it answered and the input state (`input clear` or `input waiting`; nothing before the Board has looked at it), then `[m] switch`.

The chat has two forms. By default it is the provider's own interface (`/view chat tmux`). In Marshal's own chat (`/view chat native`), Marshal shows your messages and the Marshal's replies itself and matches each reply to the message it answers. If a message could not be delivered there, the Board puts your text back in the input when the input is empty, and keeps a saved copy. Check the provider's own history before you send it again, so that it is not sent twice. `/view chat pending` shows the saved text, and `/view chat resolve <message-ID>` marks it as dealt with; it never sends it again.

Notices Marshal writes to the Marshal itself are not chat messages. Each one is one Activity line (`Told the Marshal: …`); the Marshal still receives the full text. The same holds for run and approval notices: one Activity line each, and when several were waiting while the chat was closed (a replay) one line says how many arrived. The Marshal's inbox always keeps the full text, and a question for you (a **From you** card, an approval request) is never folded away.

The terminal bell rings only when you are needed (a **From you** card) or a run is done. A stopped run that asks nothing is a desktop notification only, with no bell.

When the chat's program exits three times in a row, each time within 30 seconds of its start, Marshal stops restarting the chat. The failed chat header, **From you** and **Activity** carry the last diagnostic. Open the Activity entry to read the full line. Press **Enter** on Board Home or run `/marshal chat` to retry.

---

## The Board in your browser (Web Board)

The Web Board is the Board as a simple web page. It updates live (at most four times a second) and works at phone width, so you can follow and steer a run from a phone through your own remote desktop to this computer.

- It starts with the Board but does not open a browser tab by itself: `w`, the palette entry **Open the Board in the browser** or `/marshal web` open it, each time on a fresh one-use link. To have it open at start, set `/marshal settings web-auto-open on` or `MARSHAL_WEB_OPEN=1`. When `w` opens your browser, it makes only the one link the browser takes, and the footer shows no link: for another screen, `/marshal web copy` puts a fresh link on the clipboard; `/marshal web` names only the address. On a computer with no display (`/marshal web`, or `w`), or when `w` or `/marshal web` cannot open the browser, the footer shows the link the browser did not take, and you open it in a browser on that computer.
- It runs inside the open Board and closes when the Board process exits. A detach leaves it running. `/marshal web copy` puts a fresh one-use link on the clipboard (with `pbcopy` on macOS), for a browser other than the one the Board opened. It listens on `127.0.0.1` only, at a random port, and never on the network.
- The link carries a private, random secret (`http://127.0.0.1:PORT/?t=…`) that works once. The page takes it out of the address bar and the history at once and trades it for the page's own secret, which it keeps for that browser tab only (a reload still works) and sends with each request. No cookie is used. A copy of the link left anywhere else (the footer, the browser's history, the command that opened the browser) is worthless once your page has opened; run `/marshal web` again for a new link, for example for a second tab. If a link was already used by something else when your page opens it, the Web Board shuts every page out and says so: open a new link. Without a link the page shows no data and can do nothing; a link from an earlier Board no longer works. **Do not share the link: anyone on this computer who has it can act for you on the Board.** It never goes to Activity, the Marshal chat or any file the Marshal reads.

### What the page shows

- At the top, one sentence of what is happening now and one **From you** line.
- The Home and Work run toolbar offers **Stop** and **Continue**. With no card, **Retry <task>** appears when the Board's `y` would retry a stuck task.
- Owner requests appear one at a time under **From you** with two labeled buttons. A paused run shows the cause and one big button with the card's main action (for example **Retry T03 in a fresh session**, **Move to claude**, **Continue**) and at most two text buttons (for example **Wait until 21:10**).
- One box, **Tell the Marshal…**, with **Send**.
- Everything else (the card in full, Plan, Lanes, Tasks, Workers, the Marshal, Inbox, Activity, Marshal steps, Requests, readiness) under **Details** sections: closed on a phone, open on a wide screen.

### What you can do from the web

Only what the Board offers right now. Each button acts on the card the page
shows, once. A click on a card that has changed, or the same click twice, is
refused. The same request and approval binding apply on both surfaces.
The typed approval commands remain available for advanced workflows.

| On the page | The same as in the terminal |
|---|---|
| The paused card's big button | `Enter` on the card: it takes the recovery action named on the card. An out-of-limit pause that the Marshal recovers by itself (see *Out-of-limit pauses recover by themselves*, below) shows no card at all |
| **Stop** or **Continue** | `/stop` or `continue` in the Board composer. |
| **Wait until …** | `w` on the paused card, then `Enter` a moment later |
| **Raw error** (omitted when the card has more than three actions) | `d`: the answer shows on the page |
| A decision card's buttons | `Enter` or `y` for the first choice under **From you**, or `n` for the second. The plan review keeps its own confirmation. |
| **Open Architecture** from the terminal card | Enter opens the Web Board at **Architecture**, where you can review and accept the proposal. The card shows a one-use link as text; copy it by hand. Over SSH, forward the port in the link and open it in your browser. |
| **Comment** (plan and other cards; the architecture card has no Comment choice, so comment on the **Architecture** page) | moves you to the **Tell the Marshal…** box |
| **Retry T03** with no card shown (two clicks), offered only while a task is stuck | `y`, then `Enter` a moment later, on the home screen: the task starts again in a fresh session and the run continues |
| **Tell the Marshal…** + **Send** (at most 2000 characters) | `s` on the Board opens or retries the chat as needed and sends the message as yours. On the Web, `/goal`, `/say`, `/msg` and `/handoff` run as typed commands. In Manual, you can give a step as a sentence (“Plan it.” or “Build order-12.”). |
| Every other card button (allow, deny, gates, the plan's reply, changed files, a change of goal, the question card, "what next?") | the card's own key after **Ctrl+K**, then `decide`, opens the card; the terminal home says `^K decide opens it here · w opens the web` |

The **Memory** tab lists project memory by category and state, with the search box on top and a view of the records awaiting your confirmation. On a wide screen the first record is open beside the list; on a phone the list comes first and a record opens in its place. States read **Proposed**, **Awaiting your confirmation** and **Confirmed by you**. A record opens with its full text and where it came from. Its **Confirm as owner memory**, **Edit**, **Reject** and **Tombstone** buttons work as the settings do: a preview first, then **Confirm**. Each one is bound to the record's revision, so a record that changed since you opened it is refused with "reload it and try again". An edit saves a new owner-confirmed record that supersedes the old one. A change to confirmed memory makes the accepted project contract out of date, and the page warns you before the preview.

Not offered on the page: quitting or detaching, copying a link to the terminal's clipboard, opening a terminal view, and the terminal's `s` (the page's **Type a correction** button edits one requirements line instead; **Confirm all** confirms them).

After each click the page says what happened: **Done** (with the Board's own answer; when the button runs commands, such as a retry and a resume, the page waits for them, up to 15 seconds, and says **Started** if they are still running), **Sent** or **Queued**, or **Refused** with the plain reason (a command that failed is refused with its error) (for example "The Board changed since this page showed it; look again", or "No Marshal chat is open"). Every action writes the Activity line the terminal key writes, plus "From the web: …".

A button works once and only for the card the page shows: if the card changed, or the same click arrives twice, it is refused and the page shows the Board as it is now. Nothing is loaded from the internet, and the page never shows prompts, the chat transcript, file contents or secrets.

### Out-of-limit pauses recover by themselves

In the default edition, when a task cannot start because its provider is at its
limit and no provider has room, the run pauses, and the runtime (the host, so a
headless host too, not the terminal) recovers it. It moves the task to another
provider you left enabled that has limit left, or waits until a provider has
limit left and continues the run, and writes one Activity line saying which, for
example `codex reached its limit — I moved 1 task to claude.` or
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
back and the choice is yours. A mid-task limit (a worker that hits its limit
while it builds) still stops with an escalated task and its card. In the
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

---

## Architecture view and findings

On the terminal Board, press **Ctrl+K**, then `architecture`, to open the Web Board at **Architecture**.
On Home, **Ctrl+K**, then `decide`, shows the waiting card; on the architecture card, Enter
opens the review, and the card shows its link as text. In the terminal
Architecture view, `o` opens the review directly. In Marshal's own chat (`/view chat native`), questions
the Marshal writes to `.marshal/proposals/` appear as Board cards at the end
of its turn.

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
the accepted map. The architecture card carries a one-use link to this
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
the project summary, Manual sends your request into the provider's terminal
once per submission. In the docked chat or in Auto, Marshal sends one reminder
if the first turn ends without a reply. If the request goes unanswered, the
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

Comment on the drawing, choose builders if available, and select **Accept architecture** when ready. In Manual, accepting records the architecture for your next order. **History** lists revisions with their date, goal, run, and who accepted them. Select a revision to inspect its drawing and changes against the preceding revision. Return to the latest architecture to comment or accept. A revision waiting for your Accept is listed as "rev N · proposed, waiting for your Accept"; "No revisions recorded yet." appears only when nothing is proposed or accepted. **Full screen** (or the `f` key) makes the map, its toolbar, the part panel and **Accept architecture** fill the whole browser window, over the Web Board's sidebar and header (and its bottom bar on a phone); a small drawing is scaled up to a readable size and centred. Your zoom, selection, open panel and unsent comment are kept, and the button then reads **Exit full screen**; `Esc` or the same key leaves. It works inside the Web Board and when the review is opened on its own.

After a run, components whose paths were changed can show **built**. A failed conformance check marks them **differs from the architecture**, so you can see where the implementation needs attention. These marks appear when the run supplies conformance results.

### Board buttons under `marshal serve`

When the project runs under `marshal serve`, Board buttons and one-use Board
links need a local secret. Marshal creates it by itself, in a private file in
your home folder (`~/.marshal-operator/credential`), and never gives it to a
worker or a provider. You do nothing.

In the default edition, that secret is enough.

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

Choose Auto or Manual before your first goal. Both Boards show the current
mode and offer the actions for the active Manual goal. The commands and button
names are in [Manual planning](how-it-works.md#manual-planning); a
step-by-step start is in
[Working in Manual](getting-started.md#working-in-manual).

On Web Home, give Manual steps in **Tell the Marshal**. The Manual button row
is available on other pages, and **Save goal** is available on Home for the first
goal. Web and terminal Home show the examples “Plan it.” and “Build order-12.”
The terminal chat takes the same sentences. See
[Say it in the chat](how-it-works.md#manual-planning) for more examples.
`/say`, `/msg` and `/handoff` work in the Web chat box as in the terminal.

**Orders in the chat (default edition).** Open the Marshal chat (`F11` or
`Enter` on the Board) and say what you want. The chat does plain orders itself
(edit, run commands and tests, commit, push when asked), like the provider's
own CLI. When you ask for a worker, a worker starts on a new task in its own
run, even while other orders build. A named function, such as architecture,
review or merge, runs on its own.

**Merge.** Worker orders for one goal share one run. A merge puts the order's
work on your branch when it is the run's last open task; otherwise it lands on
the run's integration branch and the run is delivered when its last task
merges. Review and close are optional. A built order's **From you** line
reads "is built: merge it to put it on your branch (a review first is
optional)", or "merge it into the run's integration branch" while other tasks
are open, and the Web Board offers **Integrate** on a hand-in too. To send a
hand-in back, use the action palette or `/marshal return <task> <reason>`; the
reason carries into the rework. `/marshal close` on a paused run closes it
without delivering and keeps the work on the integration branch.

**No guard and no typed requests.** In Manual no guard card asks you to keep
or undo changed files. Owner decisions wait under **From you** on the Board.

**The A answer in Marshal's own chat.** In Marshal's own chat
(`/view chat native`) the provider's permission asks appear under **From you** on the Board.
The Inbox also has an advanced **A** shortcut, which allows for this chat session in Manual,
like the provider's own "always allow". Later asks like it are allowed without
asking again until the chat restarts. "Like it" is never wider than what you
saw: a shell command with the same first two words (`go test ./a` covers
`go test ./b`); a file tool for files inside the project; a web fetch for the
same host; an MCP tool by its name. These still ask each time: every Git
command that is not a plain read (commit, push, `clean`, `restore`, `pull`, a
branch or tag change, a config change, also behind `git -C`); a command that
chains or wraps others (`;`, `&&`, `|`, `$(…)`, a redirect, several lines,
`sh -c` in any spelling, `env`, `sudo`, `find`, `ssh`, `docker`, an
interpreter and the like); a file outside the project, in MARSHAL's state
folder, or an agent, tool or hook configuration file. A command whose second
word is an option, or that runs whatever comes after it (`go run`, `npx`), is
covered only when the same command comes again. A grant never refuses
anything: what it does not cover is asked.

**Long steps.** A step you order in the chat that takes long keeps running:
the Marshal is told that it still runs, and the result then appears in the
Activity. An order whose build could not start still keeps its task: the
Marshal is told why and to build that task, not to order it again.

**Architecture.** An architecture you order in the chat gets an Accept
architecture card on the Board. From the card, press Enter to open the Web Board at
**Architecture**, where you can review and accept the
proposal. The Web Board lets you save a goal before a run exists and open
its review with **Open architecture review**. On the terminal Board's home
screen, `a` prepares that review in the background. The terminal Architecture
view (`8`) shows the saved review for the current goal. **Open** returns you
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
