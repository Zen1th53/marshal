# Telemetry and Privacy

Marshal includes lightweight, anonymous telemetry to help the development team understand version adoption, operating system distribution, and runtime stability.

Telemetry is **anonymous** and **opt-in**. When enabled, it is sent to Marshal's server at:

```text
https://marshal.blackhat.uz
```

---

## What is Collected

When telemetry is enabled, Marshal sends periodic heartbeat and startup events containing only high-level metadata:

- A randomly generated local installation identifier (e.g. `inst-xxxx`)
- A public signing key generated locally (the private key never leaves your machine)
- The Marshal binary version (e.g. `0.4.13`)
- Operating system and architecture (e.g. `linux/amd64`)
- Timestamp of app start and background heartbeat intervals

---

## Exactly What Is Sent, on the Wire

Normal telemetry uses registration and event requests over HTTPS. Disabling it
sends one small opt-out event to the server that registered this installation;
its fields are listed below too. Requests go through `HTTPS_PROXY`/`HTTP_PROXY`
when those are set, and Marshal never follows a redirect to another address.

**Registration** (once per installation identity), over HTTPS. Marshal registers
after you answer Yes to “Enable anonymous telemetry?” during setup. Answering No,
pressing Enter, or leaving the prompt unanswered sends no registration. Headless
setup leaves telemetry off unless you already opted in. You can opt in later
with `marshal telemetry enable`, and Marshal will register on the next start.
Installing with `MARSHAL_CLOUD_ENDPOINT=off` saves a local opt-out that persists
after the variable is unset. A failed registration can be retried after consent.
The request contains the following fields.

```json
{
  "installation_id": "inst-xxxxxxxxxxxxxxxx",
  "public_key": "b3zH1Qc9ukE2y0rW...",
  "client_version": "0.4.13",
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
    "client_version": "0.4.13",
    "os": "linux",
    "arch": "amd64",
    "mode": "standard",
    "occurred_at": "2026-11-09T06:23:46Z"
  }
]
```

| Field | Always | Values |
|---|---|---|
| `kind` | yes | `registration`, `app_start`, `heartbeat`, `error_class`, `telemetry_opt_out` |
| `installation_id` | yes | the random ID above |
| `client_version`, `os`, `arch` | yes | e.g. `0.4.13`, `linux`, `amd64` |
| `mode` | compatibility field on startup and heartbeats | fixed value `standard` |
| `occurred_at` | yes (except `telemetry_opt_out`) | RFC 3339 UTC timestamp |
| `session_id` | optional | random per-run ID (`sess-…`) |
| `error_class` | only on `error_class` events | a **coarse category only**: `network`, `auth`, `rate_limited`, `server`, `client`, `sandbox`, `unknown` — never a message or detail |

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
| Save an opt-out at install time | install with `MARSHAL_CLOUD_ENDPOINT=off` (see [Installation](installation.md)) |
| Turn it off for one shell or CI job | `export MARSHAL_CLOUD_ENDPOINT=off` |
| Also stop the update check | `export MARSHAL_NO_UPDATE_CHECK=1` |
| Leave it off when a project is first set up | answer `n` or press Enter at "Enable anonymous telemetry? [y/N]" |
| Turn it off from the Board on first use | `t` when *From you* names the usage counts |

### Option 1: Via the Marshal CLI

Disable telemetry with a single command:

```bash
marshal telemetry disable
```

Marshal turns telemetry off for this installation. The command does not send project content.
If this installation was registered, disabling also sends one opt-out event with only
`kind`, `installation_id`, `client_version`, `os`, and `arch`, to the server that
registered it. An installation that was never registered sends nothing. If that
server cannot be reached, the opt-out is kept and sent at a later start.
Re-enabling creates a new anonymous installation identity and keypair. If the
old identity's opt-out has still not reached its server by then, Marshal keeps
it and keeps retrying at later starts, sending it on its own (never together
with the new identity) and only to the server that registered the old one.

To verify:

```bash
marshal telemetry status
# Output: Anonymous telemetry: disabled.
```

### Option 2: Via Environment Variable

You can switch off the connection to Marshal's server, and with it telemetry, by setting `MARSHAL_CLOUD_ENDPOINT=off` in your shell environment:

```bash
export MARSHAL_CLOUD_ENDPOINT=off
```

With the variable set, `marshal telemetry status` prints:

```text
Anonymous telemetry: off (MARSHAL_CLOUD_ENDPOINT=off; nothing is sent).
```

You can add the `export` line to your `~/.bashrc`, `~/.zshrc`, or CI environment. When set to `off`, `none`, `disabled`, `0`, or `false`, Marshal makes no connection to its server: nothing is registered or reported, and a problem report you submit is only saved on your computer. Marshal passes the setting on to the Board it starts inside tmux, even when a tmux server was already running. A Board that is already running keeps the setting it started with; stop it (`/quit`) and run `marshal` again. The value also stays with that project's Marshal tmux session until the session ends, so removing the variable later does not turn the connection back on there. The variable only covers Marshal's server: the update check still asks GitHub for the latest release unless you also set `MARSHAL_NO_UPDATE_CHECK=1` (carried into tmux the same way), and your coding agents still connect to their own providers.

The variable applies to the processes that see it. To keep telemetry off for every later start, run `marshal telemetry disable`, or install with `MARSHAL_CLOUD_ENDPOINT=off`, which saves that choice for you. `marshal telemetry disable` is also the way to turn telemetry off for a Marshal that is already running: its Board reads the saved choice before every report, while setting the variable when you attach to it again does not reach it.

---

## Re-Enabling Telemetry

If you previously opted out and want to re-enable telemetry:

```bash
marshal telemetry enable
```

Re-enabling creates a fresh, random installation identity and keypair.

---

## Automatic Crash Reports

Crash reports are a separate choice from telemetry. Turning telemetry off does
not answer it, and answering it does not change telemetry.

The first time Marshal fails after this version is installed, it asks once, at
the next start: as one "From you" card on the Board and on the Web Board's home
(`Send crash reports?`: `y` or `⏎` always send · `n` never send), or in the
terminal for `marshal init`, `marshal setup` and `marshal run`
(`[a] always [t] this time [n] never`, Enter for not now). When the Board
itself fails to start or ends abnormally, the terminal that started it asks
right away.
`always` and `never` are remembered, so the Board card never asks again; `this
time`, offered only by that terminal prompt, sends the reports it was asked
about and asks again at the next crash. Nothing is asked, and nothing is sent,
without a terminal, on `--json` or MCP paths, or while the choice is unanswered.

Change the choice at any time with `/marshal settings crash-reports
always|never|ask` in the TUI, or under **Team** on the Web Board (Crash reports).
`MARSHAL_CLOUD_ENDPOINT=off` sends nothing whatever the choice.

### Exactly What a Crash Report Holds

One HTTPS `POST` to `https://marshal.blackhat.uz/v1/crash-reports` per failure,
with only a `Content-Type` header (no installation identity, no authorization,
no cookies), at most 16 KiB:

```json
{
  "schema": 1,
  "report_id": "MR-ABCDEFGH",
  "sig": "1dfdee75003cd87a",
  "kind": "panic",
  "error_class": "runtime.nil_deref",
  "version": "0.9.16",
  "commit": "c3de2829",
  "build_date": "2026-12-07T00:00:00Z",
  "edition": "default",
  "schema_version": "118",
  "os": "darwin",
  "arch": "arm64",
  "wsl": false,
  "go_version": "go1.26.0",
  "tmux_version": "3.5a",
  "term_program": "iTerm.app",
  "providers": [{"name": "claude", "version": "2.1.0", "login": "logged_in"}],
  "stack": [
    "github.com/Zen1th53/marshal/internal/cli.(*command).tui",
    "github.com/Zen1th53/marshal/internal/cli.Execute"
  ],
  "occurred_at": "2026-12-07T12:30:00Z"
}
```

The stack holds only the names of Marshal's own functions. A report never holds
file paths, error or panic text, code, prompts, transcripts, environment
variables, command arguments or the telemetry installation ID. The full schema
is [crash-report-schema.json](https://github.com/Zen1th53/marshal/blob/main/docs/crash-report-schema.json).
The same report id (`MR-…`) is what `marshal report` shows, so a report you also
share by hand can be matched to it.

Reports are sent in the background and never hold up the Board or a command. If
Marshal's server cannot be reached they wait in a small queue in Marshal's
problem-report folder (at most 20, retried with growing pauses for up to 14
days) and each report is sent at most once. The server groups reports of the
same failure, so the Marshal team sees one entry per kind of crash with counts,
versions and operating systems.

---

## Problem Reports You Submit

A problem report is the third, separate channel: you write what happened on
the Web Board (Settings → **Report a problem**) or with
`marshal report --send`, see the exact scrubbed text, and press **Submit**
(or answer `y`). Each report needs its own Submit; telemetry and the crash
report choice never send one, and sending one changes neither.

It is one `POST` to `<endpoint>/v1/problem-reports` with only a
`Content-Type` header (no installation identity, no authorization, no
cookies), at most 96 KiB, holding the report id, failure signature,
`"kind": "manual"`, the Marshal version, OS, architecture and edition, and
the summary, details, attached generated report and contact you saw in the
preview. With `MARSHAL_CLOUD_ENDPOINT=off`, and in the governed edition, it
is only saved on your computer and never queued. See
[Problem reports and crash reports](bug-reports.md#report-a-problem).
