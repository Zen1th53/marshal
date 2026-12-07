# v0.6.3

Fixes for three problems users hit: the Marshal would not start with
Codex, Codex could stall beside Marshal, and an update could fail to
install.

## Fixed

- **The Marshal starts even when files are touched while it reads the
  project.** A sync client or editor that changed a file's time without
  changing its contents stopped the launch with "the project changed
  while its planning context was being read". Marshal now compares
  contents, reads a fresh snapshot up to three times, and ignores its own
  files and Git index refreshes. A real change still stops the launch,
  and the reason is shown in full in Activity, the Host view (**F6**) and
  the Web Board. **m** retries and the run continues once the Marshal
  starts.
- **Codex no longer stalls on Marshal's tools.** Marshal answers Codex's
  tool discovery at once instead of building indexes first, does not wait
  on the database writer when a session closes, and puts time limits on
  every wait between Codex and the Board. Marshal-launched Codex gives
  Marshal's server eight seconds to start.
- **Update installs the release you confirmed.** Confirming an update
  asked for the latest release again and stopped if that request failed,
  as it often did with telemetry off. It now installs the exact release
  shown, after checking its SHA-256. Telemetry stays off when you turned
  it off.
