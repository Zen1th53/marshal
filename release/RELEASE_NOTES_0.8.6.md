# v0.8.6

Built by Marshal itself from a fourth first-user trial on the Mac.

- **Loading an update really restarts the control centre.** When you start a new Marshal while the old version's control centre runs and answer yes, the old one is stopped and has exited before the new one starts; if it cannot be stopped, Marshal says so instead of attaching to it.
- **Claude workers are no longer denied plain reads.** A Claude worker is told to run one command per call and read files with its Read tool, and `git -C` read commands are allowed in every spelling of the worktree path.
- **A task that does not compile reads as waiting for you:** its row says "does not compile · your call", it counts in the inbox everywhere, the merge refusal gives the full reason, and the answer box closes when the task is dropped.
- **Editing a task in Manual is your edit,** recorded as "edited by you", not as an automatically approved plan change.
- **Host and Run views on a Mac:** GPU and network numbers are shown, unknown values read "n/a" with the reason, a cancelled run reads "cancelled", and a delivery without a final check says "Delivered." with the settings hint once per project.

## Upgrade

Nothing to do.
