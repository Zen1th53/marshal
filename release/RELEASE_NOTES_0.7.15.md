# v0.7.15

Built by Marshal itself: five tasks ordered, built in parallel by Codex workers, reviewed and merged through Marshal in Manual mode.

- **agy workers can work in Manual mode.** An agy worker gets the read and build commands it needs allowed up front and a brief it can finish in one turn; a worker that stops to wait for its subagents, or that was denied a command, is returned with the reason instead of being handed in as finished.
- **Your `y` lifts a pause.** On a Manual run paused by its time limit, `y` (or `continue` in the Web Board) lifts the pause. Limits you change in settings apply to the current run's next build, not only to the next run.
- **A new run shows only itself.** The Board and the Web Board show the tasks and progress of the current run; a finished run is labelled "Last run".
- **Workers know how to test.** `/marshal settings worker-test-command <command>` gives workers one command they may run to test their work, named in every brief. `/marshal settings worker-test-command ""` clears it.
- **The chat can stop a build.** In Manual mode the Marshal chat can stop a running build of a task, the same way as the Board; the stop is recorded as your order.

## Upgrade

Nothing to do.
