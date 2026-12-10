# v0.8.1

Built by Marshal itself, the fourth run in a row.

- **A denied command is named.** When a headless worker is denied a command, the message names the program instead of "[private command]": the program's name, and for common tools (go, git, make, npm, cargo, python, docker, kubectl and the like) up to two sub-command words, for example `go test …`. No other argument is ever shown.
- **A waiting build survives a pause.** A build that was accepted and is waiting for a free worker stays queued when another build's time limit pauses the run, and starts when the run continues. The Board no longer counts a waiting build as a live worker.
- **Steadier tests.** Two more tests that failed on a loaded machine now wait for the real condition.

## Upgrade

Nothing to do.
