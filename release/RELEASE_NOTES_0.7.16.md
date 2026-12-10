# v0.7.16

Built by Marshal itself: seven tasks, built in parallel by Codex and agy workers, merged through Marshal in Manual mode.

- **A worker's brief names the whole write scope.** In Manual mode the brief states the task's full files list as what the worker may change; a narrower architecture line no longer contradicts it. When a worker ends without changes and says it was blocked by scope or permission, that sentence is shown as the reason.
- **Recording waits out a lock that was just left behind.** When a worker leaves an empty git lock seconds before it exits, Marshal waits (up to about 45 seconds) and records the work, instead of pausing the run and asking for a retry.
- **No home paths in what Marshal shows or stores about a build.** Timeout and return messages name the task's folder relative to the project; a stored hand-in no longer keeps launch arguments.
- **The saved test command is not echoed raw.** `worker-test-command` is shown with the home folder as `~` and values of `--token=` and `--email=` style arguments masked; a command starting with `~/` works for Codex workers.
- **agy workers may read git.** `git branch -a`, `git branch -r`, `git log`, `git show` and `git -C . diff|log` are allowed for a Manual agy worker; forms that write are not.
- **Waiting for subagents is not a finished build.** A worker whose last answer says it is still waiting for its subagents is returned, in the ordinary wordings too.
- **The model setting has a real syntax rule.** A model name is letters, digits, dot, dash, underscore, slash or colon, 1 to 80 characters.
- **"Last run" after generated tasks.** A run whose tasks came from `/marshal tasks <request>` stays visible as "Last run" after its final merge.

## Upgrade

Nothing to do.
