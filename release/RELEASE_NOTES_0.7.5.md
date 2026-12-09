# v0.7.5

## Restart

- Quitting Marshal while an architecture revision waits for Accept no longer
  withdraws it. After the next start the same revision is offered again, the
  confirmed requirements stay, and the planner chat resumes (within 24 hours).
- The kept revision also survives a quit when the chat window ends first.
- A draft left behind by a closed run, with no other run open, is resumed as
  the next goal's plan pack instead of being refused. If its project context
  read is missing, the planner re-reads it and you see "Marshal is re-reading
  the project context...".
- `a` on the Board opens the revision that waits for Accept, not the
  previously accepted one.

## Large repositories

- A final check on a very large repository continues past the 10-second scan
  pass instead of stopping. File hashes are kept between passes.
- A worker checkout's copy of the search index is removed when Marshal cleans
  up that checkout; no other checkout's index is touched. On a 32,000-file repository that was 1.1 GB, and is 0 after
  delivery.
- Checkpoints share unchanged files with the previous one. On Django with six
  checkpoints, 363 MB became 61 MB.
- The planner's architecture conformance tool always answers on large
  architectures: a summary and counts, with long lists cut and the number of
  items left out stated.

## Smaller fixes

- Auto no longer asks you to approve a build because the same approval was
  queued twice.
- An approval the planner answers in Auto is applied even when the run's state
  moved meanwhile, and the Auto run continues by itself. In v0.7.4 it needed y
  and Enter twice.
- Home shows a pending Accept as your turn instead of "planning the tasks".
- With `MARSHAL_WEB_OPEN=0` the From-you line says "a shows the link · c on it
  copies".
- `MARSHAL_WEB_OPEN=0` is passed to a Marshal started under an already running
  tmux server, and no reply says a browser was "opened" when it was kept
  closed.
- Home no longer says "planning the tasks" when no goal exists, and an answered
  prompt leaves the footer.

## What you will notice

Nothing to do after upgrading.
