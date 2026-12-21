# The Console

The Console is a quieter view of the Board: what is happening now, the one thing that waits on you, a line to the Marshal and a status line, with the rest of the Board out of the way. It is opt-in, in the terminal and on the Web Board. The Board stays the default on both and is unchanged, and you can go back to it at any time.

Opening the Console changes no project setting and nothing about the run. Work, cards and requests carry on as before, and an answer given in the Console is the same answer as on the Board.

## Opening and leaving the Console

| Where | Open | Leave |
|---|---|---|
| Terminal | Type `/view console` on the Board | `/view board` |
| Web Board | **Open Console** next to the **Home** title | **Back to Board** at the bottom |

In the terminal the choice lasts for this session only: the next time you open Marshal, it starts in the Board. `/view classic` also leaves the Console, for the older transcript screen.

On the Web Board the address ends in `#console`, so reloading the page keeps you in the Console.

## The Console in the terminal

### TYPE and KEYS

The left end of the status line says where your keys go.

- **TYPE**: what you type goes to the line to the Marshal, and `Enter` sends it. The Console starts here. `/` in the empty line starts a command.
- **KEYS**: single keys act, as on the Board.

`Tab` switches between them. A draft you leave in TYPE is kept and comes back when you return. `?` in KEYS lists the keys. The full list is under [Console keys](board-and-keys.md#console-keys).

### What you see

- **In Manual**: the Marshal's latest reply and the work in progress.
- **In Auto**: the goal, its progress through plan, architecture, build, review and deliver, what is happening now, the last three Activity lines and the Marshal's latest reply.
- **When nothing is going on**: "Nothing waits on you." on a dotted backdrop.

The conversation itself appears here only when you use Marshal's own chat (`/view chat native`). It then fills the Console, and you can scroll back through it. It starts with the messages sent since this chat was launched: earlier history is not shown. A message that could not be delivered is marked "Not sent".

With the provider's own chat, which is the default, the conversation stays in its tmux pane. The Console shows only the Marshal's latest reply, and it does not list messages that are still queued.

The answer to a `/` command can bring the Board's Home back on screen until you dismiss it. Press `Esc` to return to the Console. If you were in TYPE, `Esc` may also switch you to KEYS; `Tab` takes you back.

### What waits on you

One card shows at a time, with "1 of N" when there are more. In KEYS:

- Press the key shown beside a choice (`y`, `n` or a number), then `Enter` a moment later to confirm. `Esc` cancels.
- `←` and `→` move to the other cards.
- When the card is about a hand-in with changed files, `d` opens the diff. `[` and `]` move between files, `j` and `k` scroll, and `d` or `Esc` closes it.

Some answers ask for a note first, such as what to change when you return work. When the architecture waits for your review, `a` opens it on the Web Board: the map is shown only there. Any other card that shows no answer keys, such as a paused run, is answered on the Board (`/view board`) or on the Web Board.

## The Console on the Web

### The message box

Write to the Marshal in the box at the bottom. `Enter` shows the message for a last look, and **Confirm** sends it. `Shift+Enter` starts a new line. The box can send only while a Marshal chat is open and its run is not closed; otherwise it is read-only.

> [!NOTE]
> The Web Console does not show the conversation yet. It says "Conversation unavailable." where the messages would be. Read the Marshal's replies in the terminal chat. There is also no button to stop a reply.

### Functions (Manual)

In Manual, **Functions** (`Ctrl+K` or `Cmd+K` in the message box) lists what you can order now: build, review, merge or return a task, with the build variants. Only the steps the Board offers at that moment are listed. Type to filter, move with the arrow keys and press `Enter` to choose. The order appears in the message box and asks for confirmation before it runs. A return asks for a note first. If the box already holds a draft, finish or clear it first.

The buttons beside it show the work mode and the engine. You can change the mode between goals. **Change model and effort** opens the Web Board's Settings page.

### An Auto goal

In Auto, one card follows the goal: a headline, the goal, its progress through **Plan**, **Architecture**, **Build**, **Review** and **Deliver**, and the last three Activity lines. **Stop** and **Continue** appear when they apply. At the end the card offers **Approve delivery**, or a return with your reason. While the goal runs, the card's own field, **Add a note for Marshal**, replaces the message box.

### What waits on you

One card shows at a time, with "1 of N" when there are more. Answer with its buttons. **Open diff** shows the changes behind a hand-in, file by file, on the same card.

With the card focused, a number key answers a question at once. In Auto, `y` or `n` chooses and `Enter` confirms. `Esc` cancels.

### Runs and tasks

The button at the end of the status line, **Runs** in Manual and **Tasks** in Auto, opens a sheet of the run's tasks. Choose a task to see its worker and reviewer, files, attempts, checks, the reviewer's reasons and the diff of its latest kept hand-in. The sheet is for reading only. It closes with `Esc`, with a click outside it, or shortly after the pointer leaves it.

## The status line

The status line is the last line in the terminal and sits above the footer on the Web. Anything Marshal has no reading for is left out. When the line is too narrow, the less important elements go first.

| Element | In the terminal | On the Web |
|---|---|---|
| Mode | Auto, Manual or "choose mode" | Auto or Manual |
| Engine and model | The Marshal's provider and model | The same |
| Folder | The project name | Not shown yet |
| Branch and dirty count | Not shown yet | Not shown yet |
| Account plan | The plan of the Marshal's account | The same |
| Task progress | Tasks done of the total, in Manual | Tasks done of the total |
| Context gauge | How full the Marshal's context is | The same |
| Tokens | Tokens in the Marshal's context | Tokens the run has used |
| Limits | What is **left**: the week, or else the 5-hour window | What is **used**: the 5-hour window and the week |
| CPU and temperature | Only when the computer is hot or busy | CPU while work runs, or the temperature while the thermal guard acts |
| Time | The time | The same |

The terminal also shows how many requests wait on you, and `adv` while [Advanced](#advanced-on-the-web) is on.

### Arranging it

On the Web, choose **Status line** in the footer. Pick an arrangement, switch single elements on or off, and move them with the arrows or by dragging. **Save layout** asks you to confirm.

| Arrangement | Elements |
|---|---|
| Default (Marshal's pick) | Mode, engine and model, folder, branch, plan, task progress, limits, CPU and temperature |
| Lean | Engine and model, branch, context |
| Repository | Folder, branch, engine and model, context, tokens |
| Everything | All of them |

The terminal and the Web share one saved arrangement, and it applies to all your projects.

> [!NOTE]
> Change the arrangement on the Web. In the terminal, `S` (capital) in KEYS opens the same editor, but it cannot save yet: it answers "Status not saved. Review the current settings." and keeps the saved arrangement.

## Advanced (on the Web)

Advanced adds the detailed pages to the Console. It is off by default. Choose **Advanced** in the footer of the Web Console and confirm. The same switch turns it off.

| Page | What it holds |
|---|---|
| **Chat** | The Console itself |
| **Architecture** | The architecture map, its revisions, the details of each component, your notes and the review |
| **Logs** | Log lines by source and level, with search and **Live tail**. Choose a line to see its fields. Secrets are masked. |
| **Tasks** | Tasks as Waiting, Building, Review and Done, with their details, diff and the actions available now |
| **Reviews** | Review verdicts, findings and checks |
| **Limits** | Each provider account: plan, what is left, when it resets and where the figure comes from, with **Refresh limits** |
| **Host** | CPU, memory and temperature over the last two minutes, disk and jobs |
| **Settings** | See [below](#settings-in-the-console) |
| **Security** | Marked **soon** and cannot be opened |

You cannot switch provider accounts on the **Limits** page, and **Settings** here has no switch for reading your Claude sign-in.

The terminal Console has no Advanced pages yet: with Advanced on, it shows only the `adv` mark and, in the key list and `Ctrl+K`, the unavailable **Security** line. Use the Board's own views there (`/view board`, then `Ctrl+K`), and the Web for the architecture map.

### Settings in the Console

With Advanced on, **Settings** shows the same settings as the Web Board's Settings page, with the current value, where it came from and when a change applies. Choosing a value applies it at once, with no separate confirmation. Text values have an **Apply** button. A locked setting says why.

**Backdrop** turns the dotted background on or off, in the terminal too. **All settings** opens the Web Board's full page. Every setting is described in [Configuration](configuration.md#settings-reference).

## First use: a missing program

On a project with no work yet, the Console tells you when an engine is missing: Claude Code, Codex, Antigravity (`agy`) or OpenCode. The card also reports a missing Git or tmux. Marshal only looks for the programs on your `PATH`. OpenCode can be a worker only: it cannot be the Marshal.

The card gives one reason in one line and, for Codex, Git and tmux, one command to install it when Marshal knows the command for your computer. For the other engines it gives the reason only; see [Providers](providers.md).

Marshal never installs anything and never runs the command itself. Copy it and run it in your own shell. On Linux the command may start with `sudo`, so read it first. Then check again:

| Where | Copy the command | Check again |
|---|---|---|
| Terminal, in KEYS | `c` | `1` |
| Web | **Copy** | **Check again** |

## Themes and narrow screens

In the terminal the Console follows the `display-theme` setting. On the Web it follows **Settings → Advanced → Theme**: **Follow system**, **Light** or **Dark**. It is one centred column on a wide screen and uses the full width on a phone.

When the page loses the Board, the Console shows the same **Disconnected from the Marshal Board** notice as the Web Board, with the time of the last update.
