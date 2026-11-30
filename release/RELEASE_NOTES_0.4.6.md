# v0.4.6

## Fixed

- **Coding agents reach their APIs again on Linux.** Since 0.4.4, workers and the
  Marshal chat ran without network access, so Claude Code, Codex and the other
  providers failed with a DNS or connection error. Workers now share the host
  network. Host Unix sockets, including tmux servers and the operator directory,
  stay out of reach, and name resolution works inside the worker boundary.
- **The Marshal chat no longer gets stuck behind an unconfirmed message.** If a
  message was saved but never confirmed, for example because the terminal closed,
  Marshal now checks the provider's history on resume and closes it when it was
  delivered. A new message always goes through; an uncertain earlier one is not
  resent, and the chat says so in one line.
- **Runtime requests to the Marshal are shown as a short line,** not raw JSON.
- **Greetings and one-word replies are no longer saved as memory candidates.**
- **`marshal update` works when the GitHub API limit is used up.** It reads the
  latest release from the release page instead of stopping, like the installer.

## Upgrade

Run `marshal update`, or install again:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```
