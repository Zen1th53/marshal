# v0.4.12

## Changed

- **Manual mode is as free as plain Claude or Codex (default edition).** The
  Marshal chat keeps the provider's own shell, edits and permission prompts,
  and does plain orders ("fix this line", "run the tests", "commit") itself.
  Nothing is forced: no architecture, review, merge, push or close, and
  Marshal types nothing into your chat on its own. A worker, task or MARSHAL
  function is used only when you ask. Auto mode and the governed edition keep
  their checks.
- **Orders run side by side.** Each worker order is its own run, so the next
  one is taken while earlier ones build or wait. `/marshal merge <task>` (or
  "merge order-1" in the chat) puts an order on your branch as it is now;
  review and close are optional, and nothing is pushed unless you ask.
- **No browser tab opens by itself**, at start or when the architecture is
  ready: `w` opens the Web Board, `a` the architecture.

## Fixed

- **Typing on the Board never stops, quits or switches anything.** A sentence
  typed while the Board has the keys is dropped, and the footer says how to
  write to the Marshal (`s`, then type). A single key still works, a moment
  later. Quit and stop ask first and need a deliberate `Enter`: `q`, `s`,
  `Enter` stops everything; `x`, `Enter` stops the run. `Ctrl+X` asks, and a
  second `Ctrl+X` stops all workers; in the chat it stays with the chat.
- **Every provider can be the Marshal in its own interface (default
  edition).** OpenCode and Antigravity chats now open, and OpenCode can review
  and plan with the model you chose (`/model select opencode <model>`).
  Antigravity is judged by its Gemini family, so it can lead while another
  family is spent. Claude Code and Codex run the model you chose everywhere,
  and switching to another provider and back keeps the conversation.
- **Accept the architecture in the terminal.** `o` on the Board, then `Enter`
  twice: the browser's own Accept, for SSH and tmux, and only for what you
  saw. The Marshal is no longer asked to decide the architecture for you, and
  a decision request is not pasted into the chat again and again.
- **State folder repair and an honest doctor.** After a recursive `chmod`,
  Marshal makes its own state private again and says what it restored.
  `marshal doctor` checks the whole folder and names what others can still
  read or write. A file Marshal cannot change no longer blocks the project,
  and no screen suggests a recursive `chmod`.
- **Telemetry opt-outs reach every process.** `MARSHAL_CLOUD_ENDPOINT=off` and
  `MARSHAL_NO_UPDATE_CHECK` reach the Board inside tmux, installing with the
  first saves telemetry as off, and an opt-out made offline is sent later.
  `version`, `help`, `status`, `doctor` and `update` no longer report a start.
- Manual: a rebuilt task keeps the work already merged, a merge or build that
  cannot go on says why, and your own commits no longer block an order.
- Stop everything closes the Marshal, its chat and provider windows; the
  Board pane shows only this project's Board; times are local.

## Security

- Switching from Manual to Auto restarts every free chat; one that cannot be
  stopped gets no more messages.
- A chat "always allow" never covers a Git commit, push or history change, or
  a command that chains or wraps others.
- An order without files cannot change tool configuration the next session
  loads (`.mcp.json`, `.vscode`, Git hooks); name those files to change them.
- Others' write access is taken off task checkouts, an open socket goes back
  to `0600`, and `w` leaves no spare one-use Web Board link.
