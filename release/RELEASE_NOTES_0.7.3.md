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
