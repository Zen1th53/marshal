# v0.9.5

Fixes from a fresh Mac trial of 0.9.4, built by Marshal itself.

- **The worker's effort is recorded.** Each worker's start effort (for example `medium`) is kept with its provider record and reaches the final check, so a goal that names an effort no longer holds delivery for want of proof. The task card shows it.
- **Continue works on the paused card.** On the terminal, `y` then `Enter` continues or retries a paused run; `Enter` no longer slips into the chat. Every hint and every Marshal sentence names the key that really works: `y`, `Ctrl+K` **Continue**, or the Web **Continue** button.
- **The Web Continue button does something.** When the final check pauses the run, **Continue** on the Web reruns the check just as `Ctrl+K` **Continue** does, or shows why it cannot. Each click is recorded.
- **A paused check is not undone by its own run.** The final check no longer stops with "the project changed" when only the Marshal's own goal revision changed.
- **Limits: the weekly reading survives.** A Codex account whose 5-hour window has passed keeps its real weekly reading on the Web header, Readiness and routing.
- **Decisions have number keys.** A Marshal question shows its choices as `1`, `2`, `3`, with no internal ids.
- **The Marshal asks you, never itself.** The Marshal cannot approve or resume on your behalf; when you type `decide` or `approve it` in the chat, it names the key or Web button that answers the waiting card.
- **Notes are saved during a hand-in check too.** A note, rebuild or new task sent while a worker's hand-in is checked is saved and applied after, like during a review or merge.
- **A reviewer can always read the hand-in.** Long hand-in claims are paged to the reviewer instead of left out, and a worker's claims are capped with a clear request to trim.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept.
