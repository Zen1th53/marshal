# v0.7.4

## Large repositories

- Reading a repository's project files now opens each folder once and reuses
  the hashes of files that have not changed. On a 32,000-file repository the
  first read timed out at 10 seconds before; it now takes about 4 seconds, and
  about 0.5 seconds on later reads. If a read still runs out of time, the
  progress made so far is kept.
- The project search index is much smaller. On the same repository it went
  from 1.06 GB to 178 MB, and memory from 565 MB to 99 MB. It reuses facts of
  unchanged files, is saved in batches so a restart continues where it
  stopped, and queries and planner turns no longer wait for the first index to
  finish.
- An accepted architecture over 128 KiB used to be refused when read, with the
  error "policy denied". Accepted architecture states now share one limit of
  1 MB, and the planner context carries a compact form of a large one.
- The architecture scan opens each folder once, so applying an Accept on a
  large repository fits its time limit.

## What you will notice

- The search index rebuilds once after you upgrade.
- `references` returns one line per name and file instead of one per
  occurrence.
- `MARSHAL_WEB_OPEN=0` also keeps the architecture tab closed. The message
  points at the review link instead.
- Typing `/marshal <text>` before a goal exists says what to do. It no longer
  leaves an old "planning failed" panel on Home once a goal exists.

## Not claimed

These are timings and sizes from measuring one large repository. A live
end-to-end run on it is not part of these notes.
