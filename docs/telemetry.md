# Telemetry and Privacy

Marshal includes lightweight, anonymous telemetry to help the development team understand version adoption, operating system distribution, and runtime stability.

Telemetry is **anonymous** and **opt-out**. It is sent to the Community Cloud authority at:

```text
https://marshal.blackhat.uz
```

---

## What is Collected

When telemetry is enabled, Marshal sends periodic heartbeat and startup events containing only high-level metadata:

- A randomly generated local installation identifier (e.g. `inst-xxxx`)
- A public signing key generated locally (the private key never leaves your machine)
- The Marshal binary version (e.g. `0.2.0`)
- Operating system and architecture (e.g. `linux/amd64`)
- The run mode Marshal is in
- Timestamp of app start and background heartbeat intervals

---

## Exactly What Is Sent, on the Wire

Normal telemetry uses registration and event requests over HTTPS. Disabling it
sends one bounded opt-out event to the Cloud that registered this installation;
its fields are listed below too. Requests go through `HTTPS_PROXY`/`HTTP_PROXY`
when those are set, and Marshal never follows a redirect to another address.

**Registration** (once per install), over HTTPS. The installer sends it right
after installing (`marshal telemetry register`), so an install is counted before
Marshal is first opened; if that attempt fails, the next start retries it within
seconds. Disabling telemetry before installing, or installing with
`MARSHAL_CLOUD_ENDPOINT=off`, means nothing is sent; the installer then saves
telemetry as disabled, so later starts without the variable stay off too:

```json
{
  "installation_id": "inst-xxxxxxxxxxxxxxxx",
  "public_key": "b3zH1Qc9ukE2y0rW...",
  "client_version": "0.4.0",
  "os": "linux",
  "arch": "amd64"
}
```

- `installation_id` — random local ID (`inst-` + 16–64 hex); delete the state
  dir and it is gone.
- `public_key` — base64url ed25519 **public** key made on your machine; the
  private key never leaves it.
- `client_version`, `os`, `arch` — describe the build, not who runs it.

**Events** (an app start with a first heartbeat when you open Marshal or run a
project command, then a heartbeat every 2 minutes while Marshal runs, including
while its tmux session keeps working after you detach) — over HTTPS, a batched
array. `marshal version`, `help`, `status`, `doctor`, `update`, `legal`,
`telemetry` and the MCP server that providers start report no start or
heartbeat:

```json
[
  {
    "kind": "app_start",
    "installation_id": "inst-xxxxxxxxxxxxxxxx",
    "client_version": "0.4.0",
    "os": "linux",
    "arch": "amd64",
    "mode": "standard",
    "occurred_at": "2026-11-09T06:23:46Z"
  }
]
```

| Field | Always | Values |
|---|---|---|
| `kind` | yes | `registration`, `app_start`, `heartbeat`, `mode_change`, `activation_success`, `activation_failure`, `renewal_success`, `renewal_failure`, `error_class`, `telemetry_opt_out` |
| `installation_id` | yes | the random ID above |
| `client_version`, `os`, `arch` | yes | e.g. `0.4.0`, `linux`, `amd64` |
| `mode` | when known | `standard` or `ultra` |
| `occurred_at` | yes (except `telemetry_opt_out`) | RFC 3339 UTC timestamp |
| `session_id` | optional | random per-run ID (`sess-…`) |
| `error_class` | only on `error_class` events | a **coarse category only**: `network`, `auth`, `lease_expired`, `lease_invalid`, `rate_limited`, `server`, `client`, `sandbox`, `unknown` — never a message or detail |

The only extra request header is `MARSHAL-Client-Version`. No cookies, no
account, no telemetry auth token. A failed or timed-out send is dropped
silently and never changes what Marshal does.

---

## What is NEVER Collected

Marshal adheres to strict privacy guarantees. Telemetry **never** collects, transmits, or logs:

- No source code or project file contents
- No user prompts, instructions, or goals
- No agent model outputs or conversation text
- No file names, directory paths, or repository URLs
- No Git commit messages, diffs, or author identities
- No environment variables, API keys, or credentials
- No terminal commands or execution logs

---

## Checking Telemetry Status

`/status` and the Board help footer say whether anonymous telemetry is on or off. To check the CLI configuration directly:

```bash
marshal telemetry status
```

Example output:

```text
Anonymous telemetry: enabled (marshal.blackhat.uz).
```

When using `--json`, the command returns `{ "enabled": true }` or `{ "enabled": false }`.

---

## How to Opt Out

You can disable telemetry at any time using either the CLI or an environment variable.

In short:

| You want | Do this |
|---|---|
| Turn it off for good on this machine | `marshal telemetry disable` |
| Never be counted, not even at install | install with `MARSHAL_CLOUD_ENDPOINT=off` (see [Installation](installation.md)) |
| Turn it off for one shell or CI job | `export MARSHAL_CLOUD_ENDPOINT=off` |
| Also stop the update check | `export MARSHAL_NO_UPDATE_CHECK=1` |
| Turn it off when a project is first set up | answer `n` to "Keep anonymous telemetry on? [Y/n]" |
| Turn it off from the Board on first use | `t` when *From you* names the usage counts |

### Option 1: Via the Marshal CLI

Disable telemetry with a single command:

```bash
marshal telemetry disable
```

Marshal turns telemetry off for this installation. The command does not send project content.
If this installation was registered, disabling also sends one opt-out event with only
`kind`, `installation_id`, `client_version`, `os`, and `arch`, to the Cloud that
registered it. An installation that was never registered sends nothing. If that
Cloud cannot be reached, the opt-out is kept and sent at a later start.
Re-enabling creates a new anonymous installation identity and keypair. If the
old identity's opt-out has still not reached its Cloud by then, Marshal keeps
it and keeps retrying at later starts, sending it on its own (never together
with the new identity) and only to the Cloud that registered the old one.

To verify:

```bash
marshal telemetry status
# Output: Anonymous telemetry: disabled.
```

### Option 2: Via Environment Variable

You can switch off the Community Cloud connection, and with it telemetry, by setting `MARSHAL_CLOUD_ENDPOINT=off` in your shell environment:

```bash
export MARSHAL_CLOUD_ENDPOINT=off
```

With the variable set, `marshal telemetry status` prints:

```text
Anonymous telemetry: off (MARSHAL_CLOUD_ENDPOINT=off; nothing is sent).
```

You can add the `export` line to your `~/.bashrc`, `~/.zshrc`, or CI environment. When set to `off`, `none`, `disabled`, `0`, or `false`, Marshal makes no connection to the Community Cloud: nothing is registered or reported. Marshal passes the setting on to the control centre it starts inside tmux, even when a tmux server was already running. A control centre that is already running keeps the setting it started with; quit it (`/quit`) and run `marshal` again. The value also stays with that project's Marshal tmux session until the session ends, so removing the variable later does not turn the connection back on there. The variable only covers the Community Cloud: the update check still asks GitHub for the latest release unless you also set `MARSHAL_NO_UPDATE_CHECK=1` (carried into tmux the same way), and your coding agents still connect to their own providers.

The variable applies to the processes that see it. To keep telemetry off for every later start, run `marshal telemetry disable`, or install with `MARSHAL_CLOUD_ENDPOINT=off`, which saves that choice for you. `marshal telemetry disable` is also the way to turn telemetry off for a Marshal that is already running: its control centre reads the saved choice before every report, while setting the variable when you attach to it again does not reach it.

---

## Re-Enabling Telemetry

If you previously opted out and want to re-enable telemetry:

```bash
marshal telemetry enable
```

Re-enabling creates a fresh, random installation identity and keypair.
