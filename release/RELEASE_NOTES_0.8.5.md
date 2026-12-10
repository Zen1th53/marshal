# v0.8.5

Built by Marshal itself, from defects found by first users trying Marshal on a Mac: three full trials, each taking orders from chat to a delivered branch.

- **Code that does not compile is never offered for merge.** In a Go project Marshal builds every hand-in itself (`go build ./...`), whatever the task's check says, and checks again at merge if the task was edited. A task that does not compile shows one line, "order-N does not compile: …", with the way to send it back or drop it. If the project did not build before the task either, or the build could not run (no `go`, offline, timeout), Marshal says so instead of refusing.
- **`/marshal …` typed in the chat runs as a Marshal command** and no longer reaches the planner CLI or sticks to your next order.
- **Quitting with nothing running quits.** `q` then Enter stops Marshal and leaves no process behind; while work runs, `q` still asks and offers to keep it running.
- **The chat starts clean.** Codex's update prompt no longer appears; its hooks question gets one plain line from Marshal, which never answers it for you.
- **No stray build outputs.** A binary a worker leaves in its worktree is not committed and is removed after the hand-in; Marshal's own checks write nothing into your project.
- **A provider is marked signed out only by its own CLI**, in every mode, and a new task in a long Manual run starts from the current integration branch instead of being refused as stale.
- **Plainer screens:** a failed build is two lines; a check the worker's CLI denied shows "not run", never "passed"; a normal merge says "Delivered" without alarm; the Board and the top bar agree; the Run view says when a run was merged without a separate review or was cancelled; a dropped task's worktree is removed (its branch is kept).
- **The Host view reads a Mac correctly:** available memory counts what macOS can reclaim, sampling no longer blocks for a second, and network, storage, pressure and the Apple GPU are shown; an unknown value is "n/a", never -1%.
- Claude workers may read files and run the project's build and check inside their worktree; Claude Code and Antigravity install hints carry their official link.

## Upgrade

Nothing to do.
