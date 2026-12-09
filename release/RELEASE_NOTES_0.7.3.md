# v0.7.3

## Close and Auto

- `/marshal close` always answers. While the run waits for your Accept, it says
  so. While a worker builds, it says which task and how to stop first. When
  nothing is open, it says that. Type `/marshal close` a second time to close
  without delivering.
- Auto says what it is waiting for. Before you Accept the architecture, it asks
  you to approve the plan first. Building continues while delivery waits for
  your Accept.
- Activity records "Architecture accepted · continuing" when you Accept, and
  "Continuing the run after an unexpected stop." when Auto picks a run up again.
- Old decision cards no longer hide the live one in the terminal or on Web Home.
  A new goal retires the previous run's "what next" and finished cards
  everywhere.
- Closing a run while it waits for your Accept withdraws that architecture
  revision and retires its decisions. The Activity line says "closed · not
  delivered", and the footer says "Not delivered; work kept on" the branch.
- Before any work has started for a goal, `/marshal close` says "Nothing to
  close yet: no work has started for this goal."
- A run closed without delivering shows "CLOSED · NOT DELIVERED" in its header
  and summaries, and its close reply wraps. A withdrawn revision's page says it
  was withdrawn and refuses an Accept. Closing before the final check withdraws
  the revision too.
- On a first goal the Accept line says that `a` opens the review in the
  browser.
- Closing a run without delivering also drops the architecture request held in
  the running Board. Activity says "closed · not delivered · work on" the
  branch, and the Now line wraps. `/marshal architecture` after a close adds
  "Revision N was withdrawn when its run was closed; nothing is waiting for
  your Accept."
- The open requirements card is saved and comes back after a restart. When
  Marshal's question is refused, the reply names the field and the limit.
- Opening the architecture review is `a` everywhere; the Accept line says
  "a opens it in the browser".
- A moved check gives one note: "Moved the final check to X: Y could not do it".
  A context re-read after Accept no longer says "Plan refused".
- Plan approval is only mentioned when a plan approval really waits.
- One architecture revision number is shown everywhere. A first revision reads
  "rev N · proposed". The Accept line reads "Accept the architecture (rev N)"
  and says that `w` opens the web.
- After Marshal stops, a worker that was interrupted says so: "The worker was
  interrupted when Marshal stopped; starting it again (try N of M)."
- Terminal multiplexer dock errors stay out of Activity.
- The Accept ask names the architecture revision.
- Cross-review texts state the real rule: an independent fresh session reviews
  each result, and another provider is preferred.

## First run and doctor

- With no coding CLI installed, the first run shows one clear screen. It lists
  the supported CLIs and their install commands. Press `r` to check again,
  Enter to go on to the Board, or `q` to quit.
- `marshal doctor` says NOT SET UP in a project that Marshal has not set up yet,
  and NOT_INSTALLED for any CLI that is missing (Codex and
  OpenCode too). Ollama rows say whether the server or the CLI is meant. It checks tmux 3.3a or
  newer. `--verbose` shows the optional rows.
- The installer options are documented.

## Boards

- Activity lines wrap instead of being cut off.
- Web Board confirmations fade after four seconds. Errors stay until you
  dismiss them.
- The Web Work page says where merged work is: on the run's integration branch,
  and which branch it is delivered to, when the last task is merged (Manual) or
  after the final check (Auto).
- Manual says after delivery: "Delivered without a final check: run your own
  checks on the delivered commit."
- When you type a `/marshal` command in the chat, the footer says to press F11
  and type it on the Board.
- The quit question says what keeps running when you detach: the planner, the
  workers and the MCP server.
- The review panel opens at the top, the hint scrolls to the control it names,
  and the open-requests count includes review requests.
- Architecture review fits a phone width, and a hint beside Submit says what is
  missing.
- Work lanes count reviews.

## Other

- The MCP server exits with its Marshal session.
- The README screenshots show the current Boards.
