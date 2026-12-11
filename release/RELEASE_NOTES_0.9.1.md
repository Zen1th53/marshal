# v0.9.1

Built by Marshal itself: the first safety fixes from the feature audit, which keeps the owner's few decisions in the owner's hands and makes each of them one step.

- **Delivery in Auto is one owner step.** An Auto run no longer moves your branch by itself. When the work is reviewed and the final check passes, one card asks "Deliver to `<branch>`" and shows what changed, whether it was reviewed, that the final check passed, and the branch tip you can go back to. Enter or `y` delivers; nothing else does.
- **A Deny holds.** When you deny a credential, it stays denied until you allow it again; a timeout or Escape still denies only that one request. Each automatic credential use writes one quiet Activity line, and "stop using the codex credential" in the chat stops it.
- **Nothing leaves the machine before you answer.** The installer no longer registers the installation. Telemetry is opt-in: Marshal registers once, after you answer Yes to "Enable anonymous telemetry?" at setup. No, Enter or no answer sends nothing. `MARSHAL_CLOUD_ENDPOINT=off` still saves an opt-out at install time.

## Upgrade

Nothing to do. Run the installer or `marshal update install`; your projects and settings are kept.
