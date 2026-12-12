# v0.9.2

Built by Marshal itself from the feature audit: fewer controls for you, and the rest done by Marshal in the background. Each of your decisions is one step.

- **One question at a time.** Everything that waits for you is one From-you card, the same on the terminal and the Web Board: Enter or `y` answers yes, `n` answers no, and the next card follows. Delivery to your branch is a button on the Web too, and Accept says what happens next.
- **One Stop, one Continue.** `Ctrl+X` twice on the terminal Board, or **Stop** on the Web Board, stops the work and keeps the worktrees, branches and hand-ins. Type `continue` or press **Continue** to pick it up. `q` only leaves.
- **The architecture is accepted on the Web.** The terminal card opens **Architecture** in the Web Board with `o` or Enter; over SSH, forward the port in the link shown on the card.
- **A first run without a quiz.** One screen shows each provider's sign-in state, the telemetry question and Auto or Manual. Marshal picks the planner itself from the signed-in providers (Claude Opus first, then Codex), and it no longer scans earlier sessions at launch.
- **Say it in the chat.** In Manual, sentences such as "plan it", "make the tasks" or "build order-12" do what the Manual buttons did, in the Web chat and in the terminal. `/goal`, `/help` and `/status` are one command each, and requirements are confirmed with "confirm all".
- **Limits that only tighten.** The Marshal may tighten a limit but never loosen one; a loosening becomes your card. A stuck check stops after 30 minutes, and a goal pauses and asks after 8 hours instead of running on.
- **Out of limit, back to work.** When a provider runs out of limit, Marshal moves the task to another provider you left on that has known room, or waits for the reset, and writes one Activity line. It never goes past a limit and never uses a provider you switched off.
- **Credentials stay closed.** Marshal never reads `~/.ssh`, `~/.aws`, `~/.gnupg`, cloud and container credentials or provider sign-in files by itself; a read becomes your card, and no answer means no.
- **Quiet by default.** A bell when something needs you or is done, "update available" as one line, `marshal doctor` shows only what fails, and the thermal cap applies itself.
- **Fewer commands.** `/mode`, `/ultra`, `/optimization` and the low-level reports are gone. The diff is one key, `d`. Memory lives in the Memory tab, notifications in Settings, and Settings is one page on the Web and one command, `/marshal settings`; the theme moved to **Settings → Advanced**.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept. Old stored values of removed settings still load.
