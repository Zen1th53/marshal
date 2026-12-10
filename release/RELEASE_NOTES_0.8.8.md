# v0.8.8

v0.8.7 was tagged but never released: a release check stopped it on new Go standard-library vulnerabilities. Everything planned for v0.8.7 ships in v0.8.8.

- Built with Go 1.26.12, which fixes standard-library `net/http` vulnerabilities (GO-2026-7049, GO-2026-7051, GO-2026-7052).

What v0.8.7 brought:

Built by Marshal itself from a fifth first-user trial on the Mac.

- **An edited check runs.** When you change the check of a built task (`/marshal edit order-N check …`), Marshal runs your check on the task's result before offering the merge and shows the outcome. Your check replaces the old one. It runs with a time limit and without blocking other commands, and in the governed edition only inside its sandbox. Marshal's own compile gate stays in force whatever the check says.
- **Results appear without asking.** When a task you ordered in the chat is built, fails or is merged, Marshal shows one short line on the Board, and the Marshal knows that `/marshal` commands work in the chat. Marshal never types into or submits anything in your chat.
- **One word, one count:** the Run view, the Board and the top bar count the same tasks; a task waiting for your merge counts in the inbox; an owner drop reads "dropped" everywhere; task cards show one clean waiting line; no full stop after commands, no "0 tokens", no "starting the run" when idle; the agy limit reads the same on the top bar and in the planner picker.

## Upgrade

Nothing to do.
