# v0.4.7

## Fixed

- **The Marshal can submit its decisions again.** On Linux, the Marshal's own MCP
  relay was missing from the worker socket allowlist, so a decision such as denying
  a memory request failed with `connect: permission denied`. Each relay socket is
  now granted to the confined provider it serves while it is open; requests still
  need the relay's private capability.

## Upgrade

Run `marshal update install --yes`, or install again:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```
