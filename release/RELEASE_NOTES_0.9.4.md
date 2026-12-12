# v0.9.4

Built by Marshal itself: less waiting, and limits you can trust.

- **Your notes are never refused.** A note, a rebuild or a new task you send while a review, merge or check runs is saved at once and applied in order when that command finishes; the reply says so. Saved orders survive a restart and never merge, deliver or accept anything by themselves.
- **Limits tell the truth.** Each limit window is read on its own: a 5-hour window that has passed reads 100% left, but the weekly window keeps its real reading. The terminal, the Web and the routing all read the same numbers, and a Codex home without room hands work to another listed home that has room.
- **A rebuild carries the work.** When you send a task back or order it built again, the new attempt starts from its last hand-in on top of the current work, not from an empty copy.
- **Interrupted work retries once.** A task cut off by a worker crash, a lost session or the machine sleeping is retried once in a fresh session without asking, with one Activity line. An escalated task is never retried.
- **A stalled task recovers.** A stalled task that was returned or reassigned is retried once without asking, and Now shows what it waits for; when the retry is used up, you are asked as before.
- **One screen, few keys.** On the first terminal screen only the Home keys act; every other view, overlay and inspector is in `Ctrl+K`, and `/help` lists them.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept.
