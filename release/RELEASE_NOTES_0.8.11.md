# v0.8.11

Built by Marshal itself from an eighth first-user trial on the Mac, on a Python project.

- **Marshal says whether your check ran.** When a task is handed in, Marshal reads the result of the task's check and every place that shows the task (the line above the chat, the task row, the inbox and the Web Board card) says the same: "your check passed", "check failed: …" or "check not run: …". A task whose check failed is not offered for merge, and you are told how to go on (build it again, change the check, or drop it); `/marshal merge` still runs the check again and refuses if it fails. A command that does not exist reads "'<word>' is not a command"; a timeout or output over the limit is named as such, never as a failure.
- **A check is a command.** The Marshal writes a task's check as one shell command line, so it can be run; the docs explain what each outcome means.
- **The words match:** tasks built together are named one by one above the chat; merged tasks are counted, not runs; Claude's folder-trust question is named for what it is.

## Upgrade

Nothing to do.
