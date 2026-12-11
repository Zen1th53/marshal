# v0.8.13

Built by Marshal itself from a tenth first-user trial on the Mac.

- **The reason is the failing line.** A failed check now shows the line that failed, for example `calc_test.go:7: Add(2, 3) = -1, want 5`, never a summary line such as `ok example.com/app 0.4s`. The line above the chat carries the verdict for built tasks too, and after a merge Marshal says "Its check passed again at merge."
- **`/marshal` works however fast you type.** A `/marshal …` line typed in the chat and sent with an immediate Enter is caught by Marshal; any other Enter goes straight to the chat CLI as before. The keys Marshal adds are removed when the chat closes or Marshal quits. The Marshal gets the tasks' current states with each of its tool replies, so it no longer guesses whether a task was merged.
- **Small words:** a failed task reads "failed its check · your call"; a drop says only what happened; Esc closes a Board answer even when keys go to the chat, and otherwise still reaches the chat CLI; long answers wrap inside their box.

## Upgrade

Nothing to do.
