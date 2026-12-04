# v0.4.9

## Fixed

- **Coding agents reach their APIs again on macOS.** The worker sandbox denied
  every outbound Unix socket except Marshal's own, and macOS resolves host names
  through the mDNSResponder socket, so the Marshal chat and every worker failed
  with `Can't reach the API server (ENOTFOUND)`. That one system resolver socket
  is now allowed; workers cannot replace it, and every other Unix socket stays
  denied.

## Upgrade

Run `marshal update install --yes`, or install again:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```
