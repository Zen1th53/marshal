# v1.0.1

A fix for the load an open Marshal puts on the machine.

- **An idle Marshal uses almost no CPU.** A Marshal that is open and waiting no longer re-collects everything and repaints on timers. The Board is redrawn only when what it shows has changed, git and tmux are no longer started every second (one tmux connection is kept instead), provider session folders are read when they change, and the clock ticks without triggering collection. In a small finished project the idle Board went from several percent of a CPU core, with about 56 helper processes a minute, to about 1.4% and 7 a minute. While a build or a review is running the Board stays as fresh as before.

For about two minutes after start Marshal is still busy while it reads the project and the providers' session history.
