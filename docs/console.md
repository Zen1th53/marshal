# The Console

The Console is the first view Marshal shows, in the terminal and on the Web. It holds the conversation with the Marshal, what is happening now, the one thing that waits on you, and a status line, with the rest of the Board out of the way. The [Board](board-and-keys.md) stays one step away on both.

Both show the same project. Work, cards and requests carry on when you change the view, and an answer given in the Console is the same answer as on the Board.

## Moving between the Console and the Board

| Where | To the Board | Back to the Console |
|---|---|---|
| Terminal | `/view board` | `/view console` |
| Web | **More → Back to Board** | **Open Console** next to the **Home** title |

In the terminal the choice lasts for this session: the next time Marshal starts, it opens the Console again. `/view classic` opens the older transcript screen.

On the Web the address decides. Without anything after the `#`, or with `#console`, the page is the Console; `#home` is the Board's Home, so a bookmark or a reload with it stays on the Board.

## The Console in the terminal

### TYPE and KEYS

The left end of the status line says where your keys go.

- **TYPE**: what you type goes to the line to the Marshal, and `Enter` sends it. The Console starts here. `@` finds a file of the project.
- **KEYS**: single keys act, as on the Board. Start typing a word and it goes into the message box; nothing is sent until you press `Enter`.

A card with numbered answers takes its number and then `Enter`, also from the message box. If the `Enter` came too soon, Marshal says so; press it once more.

`Tab` switches between them. A draft you leave in TYPE is kept and comes back when you return. It is not kept when you leave Marshal; the question then says so. `?` lists the keys: in KEYS, and in TYPE while the line is empty. The full list is under [Console keys](board-and-keys.md#console-keys).

### Actions and buttons

Nothing in the Console has to be typed as a command.

- **Actions** in the bottom line, or `Ctrl+K`, shows what you can do now: at most eight rows in plain words, in the groups Now, Open, Change and Help. One click on a row does it. **More…** shows the rest.
- With the list open, type a word in any order to search all actions, such as `web`, `model` or `earlier chat`. Common Uzbek and Russian words are found too.
- **The buttons above the message box** are the two or three likeliest next steps: build a task that waits, merge one that is built, change the engine when a limit is low, or open the Web page. One click does each. While a card waits, the steps of the work stay on the card.
- **Buttons in messages** stand in square brackets, such as `[Merge order-1]`. Click one in a message from Marshal to do it. When the Marshal names a step in its answer, its button appears above the message box, if that step is possible now.
- A click on Build, Review or Merge starts it at once. Whatever ends work or gives something up asks first.

### The message line

- `/` alone shows the same short list. With a word after it, it finds a command by its name; `↑` and `↓` choose, `Tab` takes the command into the line, and `Esc` closes the list.
- `@` followed by a part of a name lists project files. Files that Git ignores are not listed.
- A message that names a picture by its full path attaches the picture, where the provider takes pictures. `Enter` once more sends both; `Backspace` at the start of the message removes the picture.
- `/` also lists the provider's own commands, once the provider has named them.
- `Alt+P` chooses the model, `Shift+Tab` the thinking level and `Alt+M` the mode of this conversation, where the provider offers them. `?` in an empty line shows what it offers.
- `Esc` stops the running answer where the provider allows it, and the conversation says "Stopped by you". Workers go on.
- With an empty line, `↑` and `↓` bring back what you wrote earlier. `PgUp` and `PgDn` scroll the conversation.
- A line under the conversation names the provider, the folder, the branch and how full the conversation is. `?` stands for a figure Marshal does not have. On a narrow terminal whole parts leave the line.

### What you see

- **The conversation** fills the Console once it has messages, and you can scroll back through it. It also says when the provider changed the model, warned, tried again or shortened the conversation. Several reads and searches in a row are one line. For a command, Marshal keeps one line of what it did and the last 4 KB of what it printed, with secrets hidden. These notes and times are still there after a reload or a restart. If you change the work mode while the Marshal is answering, that answer is cut off and the conversation says so; your message stays there, so send it again if you still want an answer.
- **In Auto, before that**: the goal, its progress through plan, architecture, build, review and deliver, what is happening now and the last three Activity lines.
- **When nothing is going on**: "Nothing waits on you."

A one-line answer to a `/` command appears above the prompt and the Console stays on screen. Press `Esc` to take it off. If you were in TYPE, `Esc` may also switch you to KEYS; `Tab` takes you back.

A new project asks for its work mode above the prompt: `[m/M] Manual · ⊘ Auto · Soon`. Auto is locked in 1.1.0: `a` answers with one sentence and changes nothing. In TYPE it says `Tab, then` first, because the letters belong to your message there.

### What waits on you

Everything that waits on you is a card, right after the last message. One card shows at a time, with "1 of N" when there are more. In TYPE a key on the card that needs `Tab` first says so. In KEYS:

- Press the key shown beside a choice (`y`, `n` or a number), then `Enter` a moment later to confirm. `Esc` cancels.
- `←` and `→` move to the other cards.
- When the card is about changed files, it says how many files and lines, and `d` opens the diff in its own frame, beside the conversation when the window has 100 columns or more. `[` and `]` move between files, `j` and `k` scroll, and `d` or `Esc` closes it.

Two cards keep nothing waiting. When the Marshal's engine has 10% or less of a limit left, a card offers to go on with another engine that is ready, or to stay with this one until nothing is left; when nothing is left, it offers to wait for the reset. Marshal never changes the engine by itself. When a Manual run is delivered in the default edition, a card says so until you mark it as seen. The Web shows both cards too.

In Manual, `y`, then `Enter` runs the step the card names. **Actions** (`Ctrl+K`) also has Build, Review, Merge and Return for the tasks that allow them. A click starts a build, a review or a merge; from the keyboard they ask for a second `Enter`. Some answers ask for a note first, such as what to change when you return work.

When the architecture waits for your review, the card opens it on the Web Board: the map is shown only there. When a card has no key for what you want, it says where to find it, for example under **Ctrl+K**. In Manual, a line above the prompt warns when the computer is hot, short of memory or busy. The Console on the Web shows the same warning. It holds nothing back.

Stop and leave are asked inside the Console too, and `Esc` returns to the same card and draft.

## The Console on the Web

### The conversation

The page shows your messages and the Marshal's replies, with bold text, lists, tables and inline code. A reply to a message you send from the Console shows its running time (**Elapsed**) and keeps the total when it ends (**Took**). While the page has lost the Board, this time stands still. "Conversation unavailable." means that no Marshal chat is open.

### The message box

Write to the Marshal in the box at the bottom. `Enter` or a click on the arrow sends it at once, and **Stop** ends a reply you no longer want. `Shift+Enter` starts a new line. In Manual the box also takes your order when no run is open: before the first one, between goals and after a delivery.

`/` lists Marshal's commands and `@` finds project files. The arrow keys choose, `Tab` takes the choice into the box, and `Esc` closes the list. A line at the box names the provider, the folder and the branch; choose it to open **This conversation**, which lists everything Marshal knows about it. What a provider has not reported is named once, under **Not known yet**.

Beside the box you choose the **Model**, **Thinking level** and **Mode** of the conversation, and **Add a picture** (PNG, JPEG, GIF or WebP; up to 8, each 10 MB at most), where the provider offers them.

`↑` in an empty box brings back earlier messages, and `↓` comes forward again. A long paste (4 lines or more, or over 800 characters) shows as "[Pasted 214 lines]"; the full text is sent, and **Unfold** shows it. **Set aside** keeps an unsent message as a draft in this browser, for this project, up to 20, until the Board starts again; **Drafts** lists them. A mistyped command is not sent the first time: the box asks, for example, "Did you mean /status?". Send the same line again to send it as it is.

Above the box, one line shows how far the agent's to-do list is, its sub-agents and the commands it still runs in the background, where the provider reports them. Press it to see the whole list.

If the Marshal is still answering, your message [waits](#waiting-messages-and-earlier-messages) and goes out when the answer ends. When the box cannot send, a line under it says why. Text you have not sent stays in this browser tab when you reload the page. While an answer runs, the send button becomes a stop button (■), where the provider allows it, and **Add to this turn** gives the running answer your text at once. Messages that wait are then held.

### Functions (Manual)

In Manual, **Functions** (`Ctrl+K` or `Cmd+K` in the message box) lists what you can order now: build, review, merge or return a task, with the build variants. Only the steps the Board offers at that moment are listed. Type to filter, move with the arrow keys and press `Enter` to choose. The order appears in the message box and asks for confirmation before it runs. A return asks for a note first. If the box already holds a draft, finish or clear it first.

The buttons beside it show the work mode and the engine. Auto is locked in 1.1.0: the switch shows it with a lock and **Soon**, and choosing it only says why. What you are typing in the terminal at that moment stays, and so does the place you type in. **Change model and effort** opens the Web Board's Settings page.

### An Auto goal

Auto is locked in 1.1.0 and comes back soon. This is what it shows when it is open.

In Auto, one card follows the goal: a headline, the goal, its progress through **Plan**, **Architecture**, **Build**, **Review** and **Deliver**, and the last three Activity lines. **Stop** and **Continue** appear when they apply. While the goal runs, the card's own field, **Add a note for Marshal**, replaces the message box. When the goal has ended, the same field reads **Tell Marshal the next goal**, and you can choose the mode for it.

At the end the delivery card offers **Deliver**, or **Ask for changes** with your reason. The card opens the changes of each merged task, file by file. **Ask for changes** sends your reason to the Marshal; nothing is delivered until you choose Deliver.

### What waits on you

One card shows at a time, with "1 of N" when there are more. **‹** and **›**, or `←` and `→` while the card is focused, show the others. Answer with the card's buttons. **Open diff** shows the changes behind a hand-in on the same card.

With the card focused, a number key answers a question at once. In Auto, `y` or `n` chooses and `Enter` confirms. `Esc` cancels.

The browser tab says what waits, for example "2 need you · Marshal" or "Working · Marshal". **More → Notify me** lets the browser show a silent notice when something new waits for you while the tab is hidden. It is off until you turn it on, and is remembered in that browser.

### Runs and tasks

The button at the end of the status line, **Runs** in Manual and **Tasks** in Auto, opens a sheet of the run's tasks. Choose a task to see its worker and reviewer, files, attempts, checks, the reviewer's reasons and the diff of its latest kept hand-in. The sheet is for reading only. It closes with `Esc`, with a click outside it, or shortly after the pointer leaves it.

**Live output** in a task shows what its worker prints while it works. It follows the end; scroll up to read, and press **Jump to latest** to go back. It is only a view: nothing you do there reaches the worker. Up to 1000 lines are shown, and Marshal says when earlier lines are left out.

While a worker runs, its lane says what it is doing and for how long. Marshal shows only what the provider reports; a worker whose provider reports no steps shows no step.

## Waiting messages and earlier messages

A message you send while the Marshal answers waits in a list, in the terminal and on the Web. You can change it, remove it or send it now. After you stop the agent, waiting messages are held until you let them go on.

A waiting message is saved at once. It goes out in its turn also after you close the terminal. When you open another conversation, what waits stays in the one you left and is held there. Marshal says so, `/view chat pending` lists it, and it goes out only when you open that conversation again and let it go on. If the switch cut off an answer, first say there whether that message arrived. A held message also stays behind when a change of the work mode or the provider starts a new conversation; Marshal says so then too.

When the provider reaches its limit, what waits stays in the list and goes out by itself after the reset. The Console says when that is. If the reset is not known, the messages stay until you send one. The message that met the limit is not sent again; write it once more if you still need it. The reset is known for Claude Code; for other providers only when the provider names a time.

If the connection to the provider breaks while a message is on its way, Marshal cannot know whether it arrived. It never sends such a message again by itself. A card asks **Did this message arrive?**, later messages wait for your answer, and one answer closes the card everywhere.

| | Terminal, in KEYS | Web |
|---|---|---|
| Open the list | `u` | Shown under the conversation |
| It arrived, or send it again | `y`, or `a` | **It arrived**, or **Send again** |
| Send now | `n` | **Send now** |
| Change | `e` | **Edit** |
| Remove | `d` twice | **Remove**, then **Remove for good** |
| Let held messages go on | `c` | **Let them go on** |
| Load earlier messages | Scroll up at the top of the conversation | **Load earlier messages** |

A message in which Marshal hides a secret cannot be edited on the Web; remove it and write it again. When you reach the oldest part, the Console says whether the conversation begins there or whether earlier history was not kept.

## Earlier conversations

Type `/sessions` in the terminal to see this project's conversations, with title and time. A row says when a conversation is open now, was interrupted, or was not continued and why. `Enter` continues the chosen one with its earlier text; for Codex, a conversation that Marshal did not keep itself opens without it. If the provider does not continue it, the conversation you had open comes back. On the Web, `/sessions` answers with the list as text. **Functions → Conversations** shows it with buttons: **Open**, **Open with** another provider, which then becomes your Marshal, and **New conversation**. When a conversation cannot be continued, the page offers **Try again** and **Begin a new conversation**.

Marshal keeps up to 256 MiB of saved conversations per project. When that is nearly full, it removes the saved text of the oldest closed ones and says so in Activity. Such a conversation opens without its earlier messages; it cannot be copied or rewound.

## The status line

The status line is the last line in the terminal and on the Web. Anything Marshal has no reading for is left out, so a chosen element can be missing for a while. When the line is too narrow, the less important elements go first.

In the terminal, click **Web** at the end of the line to open the Web page of this project in your browser. **Open the Web page** in **Actions** does the same. When you ask the Marshal for the Web in the default edition, a card with one button, **Open the Web page**, opens it.

| Element | What it shows |
|---|---|
| Mode | Auto, Manual or "choose mode" |
| Engine and model | The Marshal's provider, model and effort |
| Folder | The project name, in the terminal. Not shown on the Web yet. |
| Branch and dirty count | The branch, how many files changed, and the lines added and removed since the last commit. New files count as changed files, not as lines. If you use GitHub's `gh` and are signed in there, also the open pull request of the branch. |
| Account plan | The plan of the Marshal's account |
| Task progress | Tasks done of the total, and the running workers. In the terminal only in Manual. |
| Context gauge | How full the Marshal's context is |
| Tokens in context | Tokens in the Marshal's context on its last turn |
| Limits | How much of each window is used and when it resets |
| Model speed (t/s) | The Marshal's measured output speed |
| Who resets next | Which limited account is due back first |
| Turn time | How long the Marshal's current turn has been running, or how long the last one took, and after how long its first words came, when that was measured. Off until you turn it on. |
| CPU and temperature | Only when the computer is hot or busy |
| Time | The time |

On the Web, a value that changes fades in and its gauge moves to the new level; with Reduce motion they change at once.

How each figure is measured is under [Status line elements](board-and-keys.md#status-line-elements).

### Arranging it

On the Web, choose **More → Status line**. In the terminal, press `S` (capital) in KEYS. Pick an arrangement, switch single elements on or off, and move them. On the Web, **Save layout** asks you to confirm; in the terminal each change is saved at once. `/marshal settings console-display reset` puts the status line back to its default; if the saved one cannot be read, a copy of it is kept beside `preferences.json`.

| Arrangement | Elements |
|---|---|
| Default (Marshal's pick) | Mode, engine and model, folder, branch, plan, task progress, limits, model speed, CPU and temperature |
| Lean | Engine and model, branch, context gauge |
| Repository | Folder, branch, engine and model, context gauge, tokens |
| Everything | All of them |

The terminal and the Web share one saved arrangement, and it applies to all your projects.

## Advanced

The Web always shows the detailed pages in its list of sections. In the terminal, Advanced adds them. It is off by default: press `A` (capital) in KEYS.

| Page | On the Web | In the terminal |
|---|---|---|
| **Chat** | The Console itself | **Ctrl+K**, then `Chat` |
| **Architecture** | The architecture map, its revisions, the details of each component, your notes and the review | `o` opens it on the Web Board |
| **Logs** | Log lines by source and level, with search and **Live tail**. `Enter` opens a line and shows all of its text. | `L` |
| **Tasks** | Tasks as Waiting, Building, Review and Done, with their details, diff and the actions available now | `t` |
| **Reviews** | Review verdicts, findings and checks. They stay readable after a task is merged, until the next goal. | **Ctrl+K**, then `Reviews` |
| **Limits** | Each provider account: plan, what is used, when it resets and where the figure comes from, with **Refresh limits** | `l`, also with Advanced off |
| **Host** | CPU, memory and temperature over the last two minutes, disk and jobs | `h` |
| **Settings** | See [below](#settings-in-the-console) | **Ctrl+K**, then `Settings` |
| **Security** | Marked **soon** and cannot be opened | The same |

Log times are local times, and secrets are masked. You cannot switch provider accounts on the **Limits** page.

### Settings in the Console

On the Web, **Settings** shows the same settings as the Web Board's Settings page, with the current value, where it came from and when a change applies. Choosing a value applies it at once, with no separate confirmation. Text values have an **Apply** button. A locked setting says why. **Pin this value** keeps a value as yours, so that Marshal does not change it. A value that was changed outside Marshal is marked; set it again to confirm it.

**Backdrop** turns the dotted background of the Web Console on or off. **All settings** opens the Web Board's full page. Every setting is described in [Configuration](configuration.md#settings-reference).

## First use: a missing program

On a project with no work yet, the Console tells you when an engine is missing: Claude Code, Codex, Antigravity (`agy`) or OpenCode. The card also reports a missing Git. Marshal only looks for the programs on your `PATH`.

The card gives each missing program one reason and the install command or link Marshal knows for your computer. Marshal does not install these programs itself. Copy the command and run it in your own shell. On Linux it may start with `sudo`, so read it first. Then check again:

| Where | Copy | Check again |
|---|---|---|
| Terminal, in KEYS | The key beside each command or link (`c`, then `2`, `3`, `4`) | `1` |
| Web | **Copy** beside each one | **Check again** |

When you install an engine while Marshal is open, Marshal notices it and chooses who plans by itself, as at the start.

## Themes and narrow screens

In the terminal the Console follows the `display-theme` setting. On the Web it follows **Settings → Advanced → Theme**: **Follow system**, **Light** or **Dark**. It is one centred column on a wide screen and uses the full width on a phone.

When the page loses the Board, the Console shows **Disconnected from Marshal** and how to open the page again, with the time of the last update.
