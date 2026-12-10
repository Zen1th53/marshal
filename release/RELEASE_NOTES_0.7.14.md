# v0.7.14

Found while Marshal built Marshal: three things that stopped a run.

- **A leftover git lock no longer stops the run.** When a worker left an empty, stale `index.lock` in its work folder, Marshal could not record the finished work and paused the whole run. Marshal now removes such a lock (empty and older than 30 seconds, never a fresh or non-empty one) before recording.
- **Retry really retries.** After "could not record its work", `y`, `/marshal resume` and `/marshal build <task>` record the kept work again and move the task to review; before, they repeated the stored error and the run stayed paused.
- **Workers are told not to write with git.** Every worker brief now says that Marshal records the work.
- **No raw database error on a rebuild.** A rebuild after a retry could answer "UNIQUE constraint failed"; it now gets a fresh attempt and storage failures are said in plain words.
- **Codex account switching respects the model.** With a worker model chosen, Marshal switches only to a paid Codex account with limit left; if there is none it keeps the current account and says why.

## Upgrade

Nothing to do.
