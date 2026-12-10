# v0.8.0

Marshal has been building Marshal since v0.7.15: this release is the third run in a row ordered, built in parallel and merged through Marshal itself.

- **Marshal starts every build you ordered.** When several tasks are ordered in one message, all of them are admitted up to the provider and overall limits, and a queued task starts by itself when its turn comes; before, only the first ones started and the rest waited for `/marshal build`.
- **A task's check does not open write forms.** For a Manual agy worker a task's check command is allowed exactly as written; the wildcard form that also let through arguments such as `--output=<file>` is gone. The worker test command keeps its arguments.
- **The Web Board's model field follows the same rule as the server.** Letters, digits, dot, dash, underscore, slash or colon, 1 to 80 characters, with the same message.
- **Steadier tests.** Three tests that failed on a loaded machine (the F11 overlay test and two architecture gate tests) now wait for the real condition.

## Upgrade

Nothing to do.
