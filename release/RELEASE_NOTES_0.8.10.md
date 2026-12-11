# v0.8.10

Built by Marshal itself from a seventh first-user trial on the Mac, on a Python project.

- **Checks that run the code, in any language.** When the Marshal writes a task's check it runs the code the project's own way (Python `python3 -B …`, Node `node --check` or your `npm test`), not just a text search. A check that only looks at text gets a plain hint on the task card, in the terminal and on the Web Board. Your own checks are never refused and never get the hint.
- **Safer worker permissions.** A task's check is allowed for its worker only as that exact command; a check with wildcards or shell joins (`*`, `;`, `&&`, `|`, `$(`) is not added to the worker's allow list at all. Workers and the planner chat run with `PYTHONDONTWRITEBYTECODE=1`, so no `__pycache__` is left in your tree.
- **Every result line is seen:** tasks built together share one line above the chat, and the command is never cut; a real permission or question dialog always counts in the inbox, while Claude's own folder-trust question does not; Activity shows the latest time; "N built · waiting for you"; "Work mode set to" clears after a few seconds; a failed limit read says which limit.

## Upgrade

Nothing to do.
