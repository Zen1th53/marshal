# v0.8.4

Built by Marshal itself: 26 tasks ordered in chat and built in parallel by Claude, Codex and agy workers, merged through Marshal in Manual mode.

- **Secrets and personal details are masked in what Marshal stores and shows.** One masker now covers worker output at hand-in, evidence files, the hosted terminal, Board text and Web Board diffs: tokens and passwords become `[redacted]`, e-mail addresses `<email>`, your home folder `~`. Relative paths stay as they are. A command that extends an approved check is masked after the approved part, quoted or not. Sign-in and limit detection still reads the raw text.
- **An accepted rule keeps the standing it was accepted with.** A rule the Architecture page showed as suggested stays suggested after Accept, and a binding rule stays binding even if the memory that restated it is later retired or changed. The Accept records what the page showed; restarts keep it.
- **A worker's own text no longer marks its provider as signed out.** A reviewer's finding that mentioned "401" or "unauthorized" could make Marshal refuse every Claude worker with "claude is not signed in" until restart. Only the CLI's own failure counts now, and a later successful answer clears the mark.
- **Settings:** `codex-home` accepts a path (absolute, `~` or `$HOME`) to an existing Codex home; one unreadable contract of another project no longer blocks all projects; the Web Board settings batch saves the other changes when one model becomes invalid during its preview.
- **First-run fixes found by a new user:** Esc closes the `/` palette; chat without a coding CLI names all four (claude, codex, agy, opencode); the memory warning follows the machine's size; hints name the key that works where they are shown; the inbox count matches the Inbox; `s` no longer lands in the input; quit and help texts say what happens; no temperature is shown without a sensor; install hints carry a link.
- **Smaller:** the Claude worker's allow list covers every spelling of the test command; a start-up status failure is one plain sentence; a model made invalid during its own preview is not submitted; the delivered-without-check notice reads plainly for an owner without a plan.

## Upgrade

Nothing to do.
