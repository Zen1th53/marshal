# v0.7.0

The terminal Board and Web Board have a new layout and share the same
colours. Choose Light in the Web Board or set
`/marshal settings display-theme light` for the terminal.

Review the drawing, leave comments and select **Accept architecture** on the
Web Board’s **Architecture** page. In the terminal, press `a` to open it.
From the waiting card (`o`), `c` copies a link when available. In the terminal
Architecture view, `o` opens the review directly.

Eligible workers run in parallel by default. `/ultra`, `/mode ultra`,
`ultra-execution` and `ultra-concurrency` are retired. The global cap and each
provider’s cap control how many workers can run. In the default edition, set
them in Settings.

Manual builds, reviews, merges, final checks and delivery show each attempt’s
status and deadline. Press `Shift+X` on the terminal Board or choose **Stop**
in the Web Board. Stopped and timed-out builds count toward the build wall-time
ceiling.

In default Auto, Marshal approves the imported plan and starts work while you
review the architecture. Delivery still needs your architecture acceptance
and a passing final check.

Unused learning and optimization machinery was removed. Stored records remain
readable. Use **Memory** or `memory_recall` to search current project memory.
The retired commands are `/learning`, `/memory-search`, `/memory-stale`,
`/provenance`, `/trust`, `/fingerprints`, `/playbooks` and `/replay-index`.

A review that finds no defect says **Accepted** without an internal code. If a
rebuild is refused, the previous hand-in stays ready to merge. Runs resume
after a task approval even with the global cap set to one.
