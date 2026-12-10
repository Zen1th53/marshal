# v0.8.2

Built by Marshal itself, the fifth run in a row.

- **A worker can run the test command it is given.** The worker's brief now carries the runnable test command (the masked form is only for what the owner sees and what is stored), and the allow rules cover the command written with the full path, with `~` and with `$HOME`. An agy worker was denied its own test command before.
- **An agy worker hands in work instead of stopping at a denied command.** A Manual agy worker is now started in the CLI's default mode with read and write rules for its work folder; in `accept-edits` mode the CLI denied any command it had to run outside its own sandbox, even one an allow rule named, and that one denial ended the build. Known limit: a test command that lives outside the work folder is still blocked by the agy CLI's own sandbox; the worker reports that and delivers its change.
- **The "Delivered without a final check" notice wraps instead of being clipped** on a narrow terminal Board. Built by an agy worker.
- **An agy worker can look around, and one denial does not end the build.** `pwd` joins the read-only commands an agy worker may run (`cd`, `ls`, `cat`, `head`, `tail`, `wc`, `grep`, `diff`); the brief names the allowed command families, tells the worker to use its own file and search tools instead of `rg`, `find`, `sed` or `awk`, and to continue with file tools when a command is denied.
- **The worker's reply does not repeat private arguments.** A reply that quotes a denied command is masked (home folder as `~`, e-mails, `--token=` and `--email=` values) before it is stored or shown.
- **A browser page that is saving does not lose the model.** An invalid model field is left out of a settings batch and keeps its message.
- **The start-up status line is not an activity.** Setting the tmux status line is no longer recorded on the Board; a failure is one plain sentence.
- **"Delivered without a final check" says what to do next.**

## Upgrade

Nothing to do.
