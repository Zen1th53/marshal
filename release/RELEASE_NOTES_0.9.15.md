# v0.9.15

Fixes for upgrades from 0.9.2 and for the problem report.

- **A run started in 0.9.2 finishes after the upgrade.** When the old version was closed while the architecture waited for Accept, the new one now shows the review with a working Accept in the Web Board, and the a key opens it. A run closed while tasks were building no longer circles through pauses: one y continues the task that left work behind, and the run delivers.
- **The problem report shows real provider data.** `marshal report` prints the version and sign-in state Marshal already knows for each provider instead of "version unknown, login unknown".
- **An ordinary quit is not a failure.** Quitting, detaching or restarting the control centre no longer adds a failure row to the report, and a TUI exit that is a failure keeps a short class of its cause, so different causes get different signatures. Raw error text is never stored.
- **A crash report that could not be delivered is shown once** in Web Settings and in `marshal report`, instead of vanishing.
