# v0.4.6

## Fixed

- **Coding agents reach their APIs again on Linux.** Since 0.4.4, workers and the
  Marshal chat ran without network access, so Claude Code, Codex and the other
  providers failed with a DNS or connection error. Workers now share the host
  network. Host Unix sockets, including tmux servers and the operator directory,
  stay out of reach, and name resolution works inside the worker boundary.

## Upgrade

Run `marshal update`, or install again:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```
