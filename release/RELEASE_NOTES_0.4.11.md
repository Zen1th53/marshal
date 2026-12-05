# v0.4.11

## Added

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

## Fixed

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

## Changed

- The Marshal chat opens in the provider's own interface (Claude, Codex, …) by
  default; `/view chat native` selects the structured chat.
