# The Board and Keyboard Shortcuts

The Board is Marshal's control centre. In the terminal it is one short **home screen**: what is happening, the one thing needed from you, and where the **Web Board** is. The Web Board, in your browser, is the full interface: the plan, lanes, tasks, workers, activity, the Marshal's steps and requests, the readiness checklist, and every card with its buttons.

`marshal` opens it in a tmux workspace. The Marshal chat docks on the left when you open it; the Board stays on the right. The chat opens in the provider's own terminal interface by default. The header identifies the active mode; `/view chat native` selects structured chat for the project. `/view chat tmux` selects the provider terminal. The Web Board starts with the Board and opens in your browser when the computer has a display.

Across the Web Board, navigation, cards, tables and controls use a consistent
visual style, including on narrow screens.

---

## The home screen

```text
 MARSHAL · demo · PAUSED · 3 workers · 14:05

 Now:       paused · 3 running · 9 queued (4/12 done)
 From you:  run paused: rv06 stuck — y move rv06 to codex and continue
 Web:       opened in your browser (w opens it again)
 Work:      2 active / cap 4 · 1 waiting
 Lanes:     claude-1 T03 4m · agy-1 review T02 9m STALE
 Tasks:     T02 review · T03 building · T04 waiting (dependency) · +2 more
 Marshal:   claude Opus 5.5 high · context 42% · 5h 61% · weekly 83%
 Activity:  14:04 · review · T02 sent for review ×2
 ⏎ chat   w web   s say   r run   i inbox   c checks   ? keys   q quit
```

- **Top line**: the project, the state (`READY`, `PLANNING`, `YOUR TURN`, `RUNNING`, `PAUSED` …), the running workers and the clock.
- **Now**: one sentence. During a run: the tasks running, queued and done; before one: what the Marshal is doing.
- **From you**: `nothing` (with the next thing you will be asked), or the one thing that needs you:
  - a safe step, named with its key `y`: retry a stuck task, move it and continue, resume, wait, confirm the requirements (`e` then a line's letter edits one line). `y` does what the card's main button does, once: a second `y` within two seconds does nothing more;
  - a decision with authority (allow or deny a request, a gate, the plan, the architecture, changed files, a change of goal, the Marshal's question card, stopping the run): `open the web to decide (w)`;
  - the Marshal asked you something in its chat and waits: `⏎ open chat`;
  - anonymous usage counts on first use: `y` keeps them on, `t` turns them off (docs/telemetry.md lists every field);
  - agy not signed in: `g` opens its sign-in window.
- **Web**: `opened in your browser`, `open with w`, or, on a computer with no display, `no display here: /marshal web shows the link to open`. The Web Board's private link is never on the home screen.
- **Host**: only when the host, an update or MCP needs attention: the host notice, the thermal guard and its lane cap, low disk, `update <tag> (F10)` and `MCP failed (F6)`, with `2` for the Host view. It has its own row, so a command answer on the last row does not hide it.
- **Work**, **Lanes**, **Tasks**, **Marshal**, **Activity**: active work against the cap, each lane's task and time (`STALE` when its worker went quiet), the tasks not merged yet with why they wait, the Marshal's provider, model, effort, context and quota left, and the latest Activity line. A line that does not fit ends with `+N more`. While the Marshal reviews, checks or merges a task whose worker has finished, the header and **Now** name it (`REVIEWING · top-words in review`, where `0 workers` would stand): that step is work, not a stall. After a Manual run closes, the home shows it as done and **From you** says `nothing`: the "what next?" card belongs to Auto (and to the governed edition).

The home screen draws at any size down to about 40 × 10: the blank row goes first, then the lower lines.

### Run, Inbox and Readiness

Three pages show the rest of what the Web Board shows, in the terminal; `Esc` or `1` returns to the home and every home key still works on them. `j`/`k` or the arrows move the selection, which stays on the same lane or task while the list changes or the window is resized; `PgUp`/`PgDn` move a page.

- `r` **Run**: the stages, progress, ETA, merges per hour, rework, token total and throughput; every lane with its provider, model, task, step, elapsed time, last signal and why it waits; every task with its writer, reviewer and why it waits (code, blocker, until when); Activity; the Marshal, its steps and requests with their answers; and the chat's health (bound, answers, restarts, rebinds, resends). At 120 columns or more Activity and the Marshal sit beside the work.
- `i` **Inbox**: the From-you line, the decision and paused cards, every queued item, each approval with its age, expiry and actions, and what each waiting task waits for. Decisions are made on the Web Board (`w`).
- `c` **Readiness**: the readiness checks with their hints, the defaults, the provider caps and limits (percent left, window, reset) and the host.

The terminal Run page and the Web Board's Lanes table show one row per worker invocation. Three workers on the same OpenCode model have separate rows such as `opencode-1`, `opencode-2` and `opencode-3`, each with its task and assigned model. See [Concurrency](configuration.md#concurrency) to set the number of lanes.

---

## Keys

| Key | Action |
|---|---|
| `Enter` | Open the Marshal chat, start it if closed, or retry it after a failure. On Board Home, `Enter` never decides anything. |
| `A` / `M` (Shift) | On a new project, before the first goal: choose the Auto or Manual work mode. The first press sets it, even while the "Who plans?" picker is open. Home shows `Work mode: [A] Auto · [M] Manual` and the header says "choose mode" until you pick; the Marshal chat starts on its own once you have chosen, briefed for that mode (a chat you open earlier restarts with that briefing). Afterwards the keys keep their usual meaning. |
| `F11` | Switch between chat and the Board. From the Board, F11 opens chat or retries a failed chat. In tmux, `Alt+←` moves to the chat and `Alt+→` to the Board. |
| `y` | Do the safe step **From you** names. In a Manual run waiting for you, that is the next step: build, review, merge or close (or check a provider a build needs); after a build stopped for a missing Git identity, one `y` builds it again once the identity is set. `y` asks first ("Wait a moment, then ⏎ to merge order-1 · any other key: nothing is done"); only `Enter`, pressed a moment later, does the step, and any other key does nothing. |
| `w` | Open the Web Board in your browser. With no display, the answer shows its link (as `/marshal web` does). |
| `s` | Say something to the Marshal: opens the composer; type and press `Enter`. |
| `a` | Open the current architecture in your browser (also `/marshal architecture`). |
| `m` | Choose the Marshal's provider and model. In the picker `↑`/`↓` (or `j`/`k`) and a digit move to a row and `Enter`, a moment later, chooses it; typing there chooses nothing and closes the picker. An explicit `/marshal model <provider>` choice also settles the startup picker. |
| `e` | With the requirements waiting: edit a line (then its letter). |
| `r`, `i`, `c` | Open the Run, Inbox or Readiness page. |
| `Space` or `Ctrl+K` | Open the action palette. `Space` opens it a moment after you press it (a sentence that starts with a space opens nothing); `Ctrl+K` opens it at once. |
| `/` | Type a command, such as `/marshal settings` or `/task-model T03` (the model a task runs on). Every setting, its default in each edition and when it applies is in the [settings reference](configuration.md#settings-reference). |
| `?` | Every key. |
| `q` | Quit, from the home, a page or a view. While a worker or command runs, while a run is open (even one that only waits for you), while the Marshal chat or a provider window you opened yourself (`F7`-`F9`, `F12`) is open, or while another terminal shows this Board, it asks first and says which: `Enter` or `d` **detaches** this terminal (the default: everything keeps running), `s` asks whether to **stop everything** and `Enter`, pressed a moment later, stops it; `Esc` or any other key stays. It says "Work is still running" only when a worker or command really runs; a run whose tasks only wait is not work running. With no open run, nothing open and no other terminal, `q` still asks ("Quit Marshal? Wait a moment, then ⏎ quits"), and `Enter`, pressed a moment later, quits. Every question names its keys first, and on the home, a page and a focused card a line longer than the pane wraps onto up to three rows, so the keys are on screen at 80 columns too. |
| `Ctrl+X` | Stop all workers: the first press asks, a second `Ctrl+X` a moment later (within ten seconds, while the question is still shown) stops them; a held key or a double tap does not. The Marshal, its chat and the run stay; the run waits for you. `Ctrl+X` and `Alt+X` typed in the Marshal chat or a worker window stay there (`Ctrl+X` is OpenCode's own leader key). |
| `Ctrl+C` | Interrupt, innermost first: it closes an open overlay (palette, help, picker, diff) or clears typed text before it stops a running command (a Manual build, review or merge among them), and Activity says when it stopped one. With nothing left to interrupt, press it twice to leave. |

**Typing a sentence on the Board.** Every letter and digit on the Board is a key, so each waits a moment before it acts. When more typing follows at once, no key acts: the text is dropped and the footer says how to write to the Marshal (`s`, then type). A sentence typed straight after `s` keeps its `s` in the line to the Marshal. A single key acts a moment later, as before; `Esc` or `Backspace` in that moment takes it back. `j` and `k` (moving through a list), `o` and `s` act at once.

### Stop, pause, detach: what each one ends

| Action | What stops | What keeps running |
|---|---|---|
| Detach (`q` then `Enter`, or tmux's `Ctrl+B` `d`) | Nothing: only this terminal leaves | The Marshal, its chat, every worker, the run and the Web Board. Run `marshal` in the project to return (the line printed after the detach names the exact command). |
| Pause everything (`p` in the palette, `/pause all`) | The run pauses: no new task starts | The Marshal, its chat and the worker windows; `/resume all` continues |
| Stop all workers (`Ctrl+X` twice, `/stop all`) | Every worker | The Marshal, its chat and the run, which waits for you |
| Stop the run (`x` on the paused card, then `Enter`; `/marshal stop`) | The run | The Marshal and its chat; the run's work is kept and `/marshal resume` continues it |
| Stop everything (`q`, `s`, then `Enter`; `/quit`) | The Marshal, its chat, every worker, every provider window you opened and the Web Board, in every terminal showing this Board | Nothing; the run's work and the session's records are kept |

Closing the terminal window is a detach: Marshal keeps running in the background, and `marshal` returns to it. After a detach from `q`, the terminal gets its shell back with the line "Marshal keeps running — run `marshal` in this folder to return." It names the program you started: the bare name when your `PATH` leads to that same program, otherwise its full path (a second copy started by its path is not the installed `marshal`). The Board notes the detach once in Activity; when you return, its footer is clear.

Board keys act on the Board and are never typed into the line to the Marshal. That line takes typing only after `s` opens it (`to the Marshal › …`); `/` starts a command. A letter that is not a key where you are does nothing, and the footer says so. `Esc` closes the line and drops what was typed.

Only a single, deliberate key press acts on the Board. Text you type or paste while the line to the Marshal is closed is dropped as a whole, not run letter by letter: letters that arrive together or quickly one after another, a `Space` right after a letter, an `Enter` within a second of a letter the Board took (the `Enter` that ends a typed word, even when its `o` focused a card), a letter within a second of the `o` that focused a card ("ok", "on it": the focus that `o` opened closes again, as it does when any text is typed straight after it), a paste, and every key for a second after such typing or after a letter that is not a key do nothing, cancel any question a key asked, and the footer says "Typing does nothing on the Board". `j` and `k` move through lists: pressed quickly one after another, or followed at once by `Enter` while no card has the focus, they are not typing, and inside that second they do not make it longer. Every other letter and digit on the Board, and the keys that act at once on a card or a page (`y`, `q`, `a`, `w`, `m`, `t`, `g`, a letter that answers the Marshal's question, `x` that releases your hold on a change), act a moment after you press them, and not at all when a letter follows at once; any other key (`Esc`, an arrow, `Ctrl+C`), a click or a change of what the Board shows in that moment cancels them too, and `Esc` or `Backspace` says "Nothing was done." Every stop and accept asks first and takes only `Enter` as its answer, pressed as the next key a moment later: stop everything (`q`, `s`, `Enter`), stop the run (`x`, `Enter` on the paused card), the architecture Accept and the plan reply (`Enter`, then `Enter` again), an inbox allow or deny (`a` or `d`, then `Enter`), the plan-only guard's undo (`u`, `Enter`), the paused card's own action (`Enter`, then `Enter` again: it moves tasks to another provider or resumes the run), the change card's apply and keep (`Enter` or `k`, then `Enter`), and the palette's *quit Marshal and stop everything* and *stop all workers* (then `Enter`). A second `x`, an `Enter` typed at once after the key, or any letter cancels the question; an `Enter` that came too soon says so ("That Enter came too soon…"), and you start again: the key, then `Enter` a moment later. `Ctrl+X` asks first and a second `Ctrl+X` a moment later stops all workers; any other key, typed text or a click keeps them, a second press that comes at once (a held key) says it came too soon, and after ten seconds, or once another line replaced the question, `Ctrl+X` asks again. Keys pressed slowly, about a second apart, are single presses: `q`, `s`, `Enter` typed that way is the stop itself. A slow first letter followed by more text changes nothing either: `q`, `y` and `w` on the paused card only ask, and the next letter cancels the question; in a picker the text closes it, and `Enter` there chooses only when it comes a moment after the last letter, digit, `j` or `k` (the arrows move at once). `/` still opens the command line when you type a command in one go (`/view classic`, `Enter`), and what you type after it goes there; a command typed there, such as `/quit`, runs as typed.

On the Run, Inbox and Readiness pages, `Enter` shows the selected row in full (a task's state, title, writer and reviewer, and why it waits) and `Esc` closes it; it never moves the keys to the chat. Press `Esc` to go home, where `Enter` opens the chat. On the Readiness page, `v` checks the provider on the selected row that says "v checks it" (one model call).

The first-run **Marshal picker** owns the keyboard until you answer it, even when text was left in the composer.

### The action palette

`Space` opens the palette with the eight core actions first: say to the Marshal (`s`), open the architecture (`a`), retry or continue (`y`), change model or provider (`m`), pause everything (`p`, the same as `/pause all`; `/resume all` continues), stop all workers (`Ctrl+X`), limits and workers (`l`, the Providers view) and help (`?`). Type a word to search the rest. An action that cannot run now shows why. The inbox's allow and deny are on the Web Board, not in the palette.

### Views

The views open over the home screen and keep their own keys; `Esc` or `1` returns.

| Key | View |
|---|---|
| `2` or `h` | Host |
| `3` | Memory |
| `4` | Providers (`v` checks the next provider; `Enter` runs the check) |
| `5` | Verify (after a run starts) |
| `6` | Security (after a run starts) |
| `7` | Plan (after a run starts) |
| `8` or `b` | Architecture |

### Memory view

`3` opens the Memory view. It has two lists you act on, and `j` / `k` move across both in order:

- **REVIEW QUEUE**: candidates that workers proposed. `a` keeps the selected candidate as durable memory and `r` rejects it. Each asks for `Enter`, and `Esc` cancels.
- **AWAITING YOUR CONFIRMATION**: durable records that the Marshal or a worker saved with agent authority. `a` shows the selected record in full with a warning about the contract, and `Enter` confirms it as owner memory. A record taller than the screen scrolls with `j`, `k`, `PgDn` and `PgUp`; `Enter` confirms only after you have read it to the end. Task memory and private memory are not listed: they cannot be confirmed. Only owner-confirmed memory can be required by the project contract. A confirm makes the accepted contract out of date until the Marshal submits it again and you accept it. The answer line says so.

Below them, **CONFIRMED BY YOU** lists the memory you confirmed, newest first, for reading only. The keys do not select it.

`i` shows the selected record's fields and evidence. The header counts the records awaiting your confirmation and the records you confirmed. The footer offers `a` keep and `r` reject on a candidate, and `a` confirm on a record awaiting your confirmation. The confirm overlay says when the record's category does not bind workers. Editing, rejecting and tombstoning durable memory happen on the Web Board **Memory** tab or with `marshal memory`. See [Memory and MCP](memory-and-mcp.md).

### Function keys

`F1` help, `F2` review, `F3` diff, `F4` status, `F5` models, `F7` native Codex, `F8` native Claude, `F9` native OpenCode, `F10` update, `F12` native Antigravity. `F6` appears only after an MCP failure and shows what failed.

### Marshal chat

The docked chat's pane title is the **MARSHAL CHAT** strip: the provider and model, whether the chat is bound to this run (`● live`), the stage, how many requests it answered and the input state (`input clear` or `input waiting`; nothing before the Board has looked at it), then `[m] switch`. Structured mode displays correlated messages and replies; paste mode displays the
provider terminal. If a structured turn fails, the Board restores the owner's message to an empty input and keeps the saved text. Check provider history before sending it again. `/view chat pending` shows the saved text, and `/view chat resolve <message-ID>` acknowledges uncertain delivery.

After three consecutive PTY exits within 30 seconds of their respective launches, Marshal stops restarting the chat. The failed chat header, **From you** and **Activity** carry the last diagnostic. Open the Activity entry to read the full line. Press **Enter** on Board Home or run `/marshal chat` to retry.

---

## The Board in your browser (Web Board)

The Web Board is the Board as a simple web page. It updates live (at most four times a second) and works at phone width, so you can follow and steer a run from a phone through your own remote desktop to this computer.

- It starts with the Board but does not open a browser tab by itself: `w`, the palette entry **Open the Board in the browser** or `/marshal web` open it, each time on a fresh one-use link. To have it open at start, set `/marshal settings web-auto-open on` or `MARSHAL_WEB_OPEN=1`. When `w` opens your browser, it makes only the one link the browser takes, and the footer shows no link: for another screen, `/marshal web copy` puts a fresh link on the clipboard; `/marshal web` names only the address. On a computer with no display (`/marshal web`, or `w`), or when `w` or `/marshal web` cannot open the browser, the footer shows the link the browser did not take, and you open it in a browser on that computer.
- It runs inside the open Board and stops when the Board stops (`q`, `s`, `Enter`, or `/quit`); a detach leaves it running. `/marshal web copy` puts a fresh one-use link on the clipboard (with `pbcopy` on macOS), for a browser other than the one the Board opened. It listens on `127.0.0.1` only, at a random port, and never on the network.
- The link carries a private, random secret (`http://127.0.0.1:PORT/?t=…`) that works once. The page takes it out of the address bar and the history at once and trades it for the page's own secret, which it keeps for that browser tab only (a reload still works) and sends with each request. No cookie is used. A copy of the link left anywhere else (the footer, the browser's history, the command that opened the browser) is worthless once your page has opened; run `/marshal web` again for a new link, for example for a second tab. If a link was already used by something else when your page opens it, the Web Board shuts every page out and says so: open a new link. Without a link the page shows no data and can do nothing; a link from an earlier Board no longer works. **Do not share the link: anyone on this computer who has it can act for you on the Board.** It never goes to Activity, the Marshal chat or any file the Marshal reads.

### What the page shows

- At the top, one sentence of what is happening now and one **From you** line.
- With no card, during a run: **Retry <task>** when the Board's `r` would retry a stuck task, and **Stop all workers**.
- When the Board waits for you, the card: its title, the cause in one line, what the main button will do, one big button with the card's main action (for example **Retry T03 in a fresh session**, **Move to claude**, **Continue the run**) and at most two text buttons (for example **Wait until 21:10**, **Stop the run**).
- One box, **Tell the Marshal…**, with **Send**.
- Everything else (the card in full, Plan, Lanes, Tasks, Workers, the Marshal, Inbox, Activity, Marshal steps, Requests, readiness) under **Details** sections: closed on a phone, open on a wide screen.

### What you can do from the web

Only what the Board offers right now. Each button sends a typed action bound to
the displayed card and its decision. A stale or repeated action is refused.

| On the page | The same as in the terminal |
|---|---|
| The paused card's big button | `Enter` on the card: it runs exactly what the card says, for example `/marshal retry T03 fresh-session` then `/marshal resume`, `/marshal reassign T06 claude` then `/marshal resume`, `/marshal resume`, or waits for the limit reset |
| **Wait until …** | `w` on the paused card |
| **Raw error** (omitted when the card has more than three actions) | `d`: the answer shows on the page |
| **Stop the run** (two clicks: the first only asks) | `x` on the paused card (`/marshal stop`; the run and its work are kept) |
| A decision card's buttons | its keys: the plan's reply and the inbox's allow or deny ask for a second click (**Confirm …**), as `Enter` does after the first key in the terminal; a hard gate asks you to type its id |
| **Open in browser** on the architecture card | `a`: the review opens on this computer, and the page shows the review link. Accept it there, or in the terminal: `o` on the Board, then `Enter`, and `Enter` again a moment later, on the architecture card (the same Accept). The second `Enter` accepts what the review showed at the first, its design review included; if it changed in between (a new revision, a builder chosen in the page, a changed design), it is refused and you press `Enter` again. With no review open yet (for example when the Marshal only proposed one), the card offers no `Enter` and `Enter` accepts nothing and says so: press `a` to open it, then `Enter`, and `Enter` again a moment later |
| **Comment** | moves you to the **Tell the Marshal…** box |
| **Retry T03** with no card shown (two clicks), offered only while a task is stuck | `y`, then `Enter` a moment later, on the home screen: the task starts again in a fresh session and the run continues |
| **Stop all workers** with no card shown, during a run (two clicks) | `Ctrl+X` (`/stop all`): every worker stops, never the Marshal |
| **Tell the Marshal…** + **Send** (at most 2000 characters) | `s` on the Board: opens or retries the chat as needed and sends the message as yours, even when it starts with `/` |
| Every other card button (allow, deny, gates, the plan's reply, changed files, a change of goal, the question card, "what next?") | the card's own key; the terminal home only says `open the web to decide (w)` |

The **Memory** tab lists project memory by category and state. It has a search box and a view of the records awaiting your confirmation. A record opens with its full text and where it came from. Its **Confirm as owner memory**, **Edit**, **Reject** and **Tombstone** buttons work as the settings do: a preview first, then **Confirm change**. Each one is bound to the record's revision, so a record that changed since you opened it is refused with "reload it and try again". An edit saves a new owner-confirmed record that supersedes the old one. A change to confirmed memory makes the accepted project contract out of date, and the page warns you before the preview.

Not offered on the page: quitting or detaching, copying a link to the terminal's clipboard, opening a terminal view, and editing one requirements line (`e` on the terminal home; the page confirms them all).

After each click the page says what happened: **Done** (with the Board's own answer; when the button runs commands, such as a retry and a resume, the page waits for them, up to 15 seconds, and says **Started** if they are still running), **Sent** or **Queued**, or **Refused** with the plain reason (a command that failed is refused with its error) (for example "The Board changed since this page showed it; look again", or "No Marshal chat is open"). Every action writes the Activity line the terminal key writes, plus "From the web: …".

A button works once and only for the card the page shows: if the card changed, or the same click arrives twice, it is refused and the page shows the Board as it is now. Nothing is loaded from the internet, and the page never shows prompts, the chat transcript, file contents or secrets.

---

## Narrow terminals and ASCII mode

- **Size**: the home screen draws at any size; below about 40 × 10 its lower lines go. Beside the chat the Board gets half the window, and at least 60 columns while the chat can keep 40. The views need 80 columns on their own (60 beside the chat) and 12 rows; smaller, a view says the Board needs more space.
- **Colour**: truecolor when the terminal says so (`COLORTERM=truecolor`), 256 colours otherwise. `marshal tui --theme monochrome` draws the home screen in monochrome; `--theme high-contrast` styles overlays such as the palette, diff viewer and composer, while the home screen uses its usual colours; `NO_COLOR` or `marshal tui --no-color` turns colour off.
- **ASCII**: a locale that is not UTF-8 (for example `LC_ALL=C`), or `--no-color`, draws the home screen in ASCII:

```text
 MARSHAL . demo . RUNNING . 3 workers . 14:05

 Now:       3 running . 9 queued (4/12 done)
 From you:  nothing
 Web:       opened in your browser (w opens it again)
 Enter chat   w web   s say to the Marshal   q quit
```

---

## Architecture view and findings

On the terminal Board, press `a` to open the architecture review. Use `w` to
open the Web Board or `o` to decide a waiting card in the terminal. During
structured chat, questions written to `.marshal/proposals/` appear as Board
cards at the end of the turn.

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

The separate architecture review opens in **Technical** mode with the roomy
diagram. **Logic** shows the available actor lanes and state machines and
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

These controls work the same in the Web Board's Architecture view and in the
architecture review page (Technical, Logic and Hybrid):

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

Press **`a`** on the Board, or use **`/marshal architecture`**, to open the current architecture at any time. On the Web Board's Accept architecture card, **Open in browser** opens the proposal waiting for your acceptance. The browser header shows `rev N → N+1 · proposed` while waiting and `rev N · current` after acceptance.

Thin grey borders and edges show current parts. Bold blue solid borders and edges show additions, with a “new” tag on parts. Changed parts have a solid amber outline and a “changed” tag; changed connections have an amber highlight. Open a part or connection to see its before and after fields. Removed parts are faded and struck through. Use **Only this goal’s changes** to focus on the proposal while keeping connected existing parts as context.

Comment on the drawing, choose builders if available, and select **Accept architecture** when ready. The Marshal then plans the work and continues the run. **History** lists revisions with their date, goal, run, and who accepted them. Select a revision to inspect its drawing and changes against the preceding revision; return to the latest architecture to comment or accept.

After a run, components whose paths were changed can show **built**. A failed conformance check marks them **differs from the architecture**, so you can see where the implementation needs attention. These marks appear when the run supplies conformance results.

### Worker broker exclusion and operator IPC

Operator IPC mutations (including Board link issuance) remain disabled because
this build has not proven a worker Unix socket allowlist. A valid credential and
a successful credential-read probe do not enable mutations. Serve reports:
`operator mutations disabled: worker socket allowlist exclusion has not been proven`.
Read-only operator observations remain available to the account owner.

The worker boundary denies direct credential access. On macOS it also denies
all outbound Unix socket connections, including sockets outside known broker
directories and sockets renamed by host processes, with explicit exceptions for
host-registered worker API sockets. Workers cannot write within the denied
directories or unlink their ancestors on macOS, so
renaming a socket or its directory cannot bypass the pathname filter. On Linux
those directories are reserved before launch, including locations with no server
yet, and covered with private tmpfs mounts. Failure to reserve a directory
refuses worker launch. A host server started later in a covered directory stays
hidden. Workers receive a private process namespace and share the host network, so
providers reach their APIs. The socket supervisor refuses every host Unix socket,
pathname or abstract, except the granted worker API and MCP relay endpoints.

The Linux filesystem exclusions cover known tmux directories, not arbitrary broker sockets
elsewhere in the filesystem or sockets moved by processes outside the worker
boundary after launch. The launch boundary
rejects directory and socket descriptors explicitly supplied through standard
streams or extra files, including sockets already connected to host brokers.
Provider protocol streams must use pipes. A trusted launcher must apply the
boundary after assembling these descriptors; descriptors added afterward are
outside this check. These checks are not a general same-account isolation guarantee.
At operator startup, a bounded probe creates a real socket outside the excluded
directories, verifies host connectivity, and attempts a connection inside the
worker boundary. It also probes a non-allowlisted socket directly beside each
registered worker socket, so a directory-wide exception cannot pass the proof.
All attempts share a five-second deadline; inability to create a neighboring
probe leaves exclusion unproven. Host connectivity is checked again after refusal, so a removed
listener cannot attest exclusion. The child must attest refusal; failure to run
the probe leaves mutations disabled. The current Linux boundary fails this probe because arbitrary
host sockets remain reachable. On macOS, newly prepared workers may connect only
to Unix sockets registered by the host worker API server; operator listeners are
never registered. The profile protects granted socket names and their ancestors
against worker replacement or renaming. Stopping the listener revokes its grant
for subsequent launches. MCP uses its existing FIFO transport and needs no Unix
socket exception. Resource exhaustion, connection refusal from a dead listener,
and timeouts do not count as a successful exclusion probe. Even a passing probe
on macOS cannot enable mutations until Linux enforces the complete allowlist.
Event streams admit
at most 16 concurrent subscribers per operator server and expire after five
minutes; clients must reconnect. HTTP header, request, idle, and blocked-write
timeouts also apply. An event write's deadline is the earlier of five seconds
from the write and the stream's expiry, so a blocked reader cannot extend that
lifetime. On normal expiry the write deadline is cleared for HTTP response
finalization. The operator listener admits at most 64 live connections,
including idle and incomplete HTTP requests. Excess connections are closed before
HTTP handler allocation; disconnecting releases capacity. These account-wide
resource bounds do not reserve capacity for a particular client or prevent a
same-account process from repeatedly occupying all available slots.


### Manual planning controls

Choose Auto or Manual before your first goal. Both Boards show the current
mode and expose the owner actions for the active Manual goal. See
[Manual planning](how-it-works.md#manual-planning) for the command and button
names. In the default edition you can also give orders in the Marshal chat
(F11 or Enter on the Board): it does plain orders itself (edit, run commands
and tests, commit, push when asked) like the provider's own CLI. A worker order
you ask for starts a worker on a new task in its own run, even while other
orders build, and a named function such as architecture, review or merge runs
on its own. A merge puts the order's work on your branch; review and close are
optional. A built order's **From you** line reads "is built: merge it to put it
on your branch (a review first is optional)", and the Web Board offers
**Integrate** on a hand-in too. In Manual no guard card asks you to keep or
undo changed files, and decision requests wait in the Board inbox instead of
being typed into the chat. For the docked chat's permission asks, **A** (allow
for the run) means allow for this chat session in Manual, like the provider's
own "always allow": later asks like it are allowed without asking again until
the chat restarts. "Like it" is never wider than what you saw: a shell command
with the same first two words (`go test ./a` covers `go test ./b`); a file tool
for files inside the project; a web fetch for the same host; an MCP tool by
its name. These still ask each time: every Git command that is not a plain
read (commit, push, `clean`, `restore`, `pull`, a branch or tag change, a
config change, also behind `git -C`); a command that chains or wraps others
(`;`, `&&`, `|`, `$(…)`, a redirect, several lines, `sh -c` in any spelling,
`env`, `sudo`, `find`, `ssh`, `docker`, an interpreter and the like); a file
outside the project, in MARSHAL's state folder, or an agent, tool or hook
configuration file. A command whose second word is an option, or that runs
whatever comes after it (`go run`, `npx`), is covered only when the same
command comes again. A grant never refuses anything: what it does not cover
is asked. The
Marshal's tool call waits a bounded time for the outcome and otherwise answers
that the step still runs; the result then appears in the Activity. An order
whose build could not start still keeps its task: the Marshal is told why and
to build that task, not to order it again. An architecture you order in the
chat gets an Accept architecture card on the Board: `o`, then `Enter` and
`Enter` again a moment later accepts it in the terminal, or `a` opens it in the browser. The Web Board offers goal intake before a run exists and links to the
goal's separate browser review for architecture acceptance. On Terminal
Home, `a` prepares the goal review in the background. The Architecture view
shows the saved review for the active goal revision, and **Open** reopens it.
The pending project contract's approval card opens that contract's own
review.
