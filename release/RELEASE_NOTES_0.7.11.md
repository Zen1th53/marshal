# v0.7.11

Found while Marshal built Marshal.

- **Manual: a build is no longer thrown away after 15 minutes.** A Manual build may now take 60 minutes, and you can change that with `/marshal settings manual-build-minutes <minutes>` (1 to 1440). Reviews, merges and checks keep their own limit. `MARSHAL_ROLE_TURN_TIMEOUT` now really reaches a Marshal started inside an already running tmux server.

- **Manual: a build that reaches its limit keeps its work.** Marshal tells you in one sentence which task stopped, at what limit, where its unfinished work is kept and how to go on. Building the task again continues in the same worktree, and the worker is told to finish that work instead of starting over; if another task merged changes meanwhile, Marshal brings them into that work first and leaves any conflict for the worker. In the governed edition the work stays in that folder for you to look at and the next build starts afresh. While a build runs, its line shows the time so far and the limit, for example "12m of 1h00m".

- **Manual is no longer one build at a time.** The tasks of one Manual run build at the same time, each in its own worktree and lane, even when their files overlap; a task merged later is still checked against what merged first. While a task builds, `/marshal merge`, `drop`, `reassign`, and editing the files, criteria, notes or order of another task run at once instead of waiting in the command queue. A command that needs the building task itself says so and names the stop key.

- **Manual: stop one build of several.** With several builds running, `Shift+X` and `/marshal stop` ask which one; `/marshal stop <task>` stops that task's build, also while it is still starting. A build's hand-in no longer clears a pause that another task or you set while it ran. Every running build has its own lane on the Board.

- **Manual: a command no longer fails because another task changed at the same moment.** A merge or reassign that met another task's hand-in now tries again by itself instead of answering "something changed at the same moment" or "took too long".

- **Manual: a task that was never built starts from the merged work.** After a merge, building a queued task whose files overlap it no longer stops with a "stale_base" message; unfinished work made on the old base is carried onto the merged work, never left for you to clean up by hand.

- **Settings: the Web Board no longer suggests a command that does not exist.** The role-turn-timeout row now says it is set with `MARSHAL_ROLE_TURN_TIMEOUT` before launch and points to `manual-build-minutes` for builds.

- **`/marshal stop` stops the running Manual build at once.** Typed on the Board while a build ran, it used to wait behind that build and then answer that nothing was running. The Board now names the stop key while a build runs.

## Upgrade

Nothing to do.
