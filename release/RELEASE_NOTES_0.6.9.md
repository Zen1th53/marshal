# v0.6.9

Codex could not start Marshal's tool server: Marshal answered Codex's first
handshake request in the wrong shape. With Codex as the Marshal chat or as a
worker, the Marshal tools were missing. This is fixed, in every edition.

In Manual (the default edition), the Marshal chat can now report what the
worker and the reviewer said about a task, and which build each belongs to,
instead of saying that no verdict exists.

A hand-in whose check did not pass is no longer announced as a failed task. The
announcement says the task was handed in, which check did not pass and with
which exit code, and that the task is not complete yet. A worker that itself
failed is still announced as failed.

In Manual, asking to build a task that is already built and not yet reviewed no
longer starts a second build. The reply says it is built and how to merge or
review it. Say "build <task> again" to build it again.

Auto and the governed edition are unchanged, apart from the handshake fix and
the failed-check announcement, which apply to them too.
