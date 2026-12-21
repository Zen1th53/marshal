# v1.0.6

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
