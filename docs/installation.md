# Installation

Marshal is published as a standalone binary for Linux and macOS on x86_64 (`amd64`) and ARM64 (`arm64`). On Windows, use WSL2. In the standard release, workers run on your host in Git worktrees on Linux and macOS; Antigravity (`agy`) workers run on Linux only. The governed edition (`-tags governed`), which adds Marshal's own confinement around workers, runs its workers on Linux only (amd64 or arm64); on a Mac it can at most plan and review.

Prefer to let your coding agent do it? Paste the [setup prompt](SETUP-PROMPT.md) into Claude Code or Codex.

> [!WARNING]
> **Host Execution Notice**: In the default edition, workers run under your account using each provider's own sandbox settings. The governed edition adds Marshal's OS confinement. A worker has its own copy of the code (a Git worktree), but it runs as you and can read and change other files on this computer. In default Auto, Marshal approves the imported plan and asks you first if the plan reduces guarantees. Delivery requires your architecture acceptance and a passing final check. For **Stop**, press `Ctrl+X` or `Shift+X` twice on the Board with a short pause.

---

## Prerequisites

Before installing Marshal, make sure your system has:

- **Linux or macOS**: amd64 or arm64 (Apple Silicon) architecture. Builds with `-tags governed` run workers on Linux only (amd64 or arm64); on a Mac, use the default edition.
- **Git**: Required for project initialization, branch management, and worktree isolation.
- **Only for the governed edition on Linux**: `bubblewrap` and `socat`, which its confined workers use.
- **Provider CLIs**: Install and log into at least one of these AI agent tools before the first run (without one, Marshal lists what is missing and how to install it; see [Getting Started](getting-started.md#1-prepare-your-project)):
  - Claude Code (`claude`)
  - OpenAI Codex (`codex`)

Google Antigravity (`agy`) and OpenCode (`opencode`) are optional and can run worker tasks. Antigravity can also be the Marshal, except that in the governed edition its chat does not start yet; OpenCode cannot.

- **Node.js 22 or newer with npm**: Required for Claude Code and Codex. Marshal runs both over their [ACP adapters](providers.md#acp-adapters), which need it. Without it Marshal opens, but Claude Code and Codex do not start: the message says that Node.js is missing, and a card shows how to get it. Antigravity and OpenCode do not need it.

Marshal does not bundle provider binaries or manage API subscriptions; it uses the authenticated CLIs found on your `$PATH`. The one thing it downloads for them is the ACP adapter of Claude Code or Codex, into its own folder and never into a project. It never uses `sudo`.

### Node.js for the ACP adapters

An [ACP adapter](providers.md#acp-adapters) is a small program that runs on Node.js and is downloaded with npm. If Marshal says that the adapter needs Node.js 22 or newer:

1. Install a current version from [nodejs.org](https://nodejs.org/en/download), or with the version manager or package manager you already use. npm comes with it in most packages; some Linux distributions have it in a package of its own.
2. In a new terminal, check both: `node --version` prints `v22` or higher, and `npm --version` prints a version.
3. Press **Try again** on the card, or open a new conversation. A Marshal that already runs in the background keeps the `PATH` it was started with. If it still does not find Node.js, end it and start `marshal` from that terminal.

Marshal does not install Node.js. In the governed edition you can leave it out: conversations then use Marshal's own connection.

---

## Recommended: Install via `install.sh`

The official installer downloads the release binary, verifies its SHA-256 checksum against published release hashes, installs it to your local binary folder, and then sets the machine up so `marshal` works right away:

- **PATH** — if the install folder is not on your `PATH`, it adds one line to your shell's startup file (`~/.zshrc`, `~/.bashrc` or `~/.bash_profile` on macOS, fish's `conf.d`, or `~/.profile`) and tells you which file it changed.
- **Git** — If it is missing, the installer explains why, prints the command for your package manager and exits with status 1. Marshal stays installed. Run the suggested command yourself. The installer never runs a package manager or `sudo`.
- **Coding agents** — lists which of Claude Code, Codex, OpenCode and Antigravity it found. It never installs or signs in to them.
- **Anonymous telemetry** — the installer sends no registration. Marshal registers the installation once after you answer Yes to “Enable anonymous telemetry?” during setup. No or an unanswered prompt leaves registration off. See [Telemetry](telemetry.md).

It ends with what is left to do, if anything, and the command to start.

```bash
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

To save an opt-out during installation, run `curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | MARSHAL_CLOUD_ENDPOINT=off sh`. The installer saves the choice locally, so telemetry stays off after the variable is unset. You can turn it on later with `marshal telemetry enable`.

### Customizing the Installation

You can override default settings using environment variables:

| Variable | Description | Default |
|---|---|---|
| `MARSHAL_INSTALL_DIR` | Destination folder for the `marshal` binary | `$HOME/.local/bin` |
| `MARSHAL_VERSION` | Specific release tag to install (e.g. `v1.0.8`) | Latest release |
| `MARSHAL_NO_MODIFY_PATH` | `1` leaves shell startup files alone | unset |
| `MARSHAL_INSTALL_DEPS` | Accepted for compatibility. The installer always leaves dependencies to you. | unset |
| `MARSHAL_INSTALL_YES` | Accepted for compatibility. The installer always leaves dependencies to you. | unset |
| `MARSHAL_INSTALL_NONINTERACTIVE` | Accepted for compatibility. The installer always leaves dependencies to you. | unset |
| `MARSHAL_CLOUD_ENDPOINT` | `off` saves telemetry as disabled during installation | production endpoint |

Example:

```bash
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | \
  MARSHAL_INSTALL_DIR="/usr/local/bin" MARSHAL_VERSION="v1.0.8" sh
```

The installer puts the installation directory on your `PATH` for new terminals; for the terminal you installed from it prints the one line to run:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

---

## Manual download

Download the archive for your OS and CPU and `checksums.txt` from the same
[GitHub release](https://github.com/Zen1th53/marshal/releases/latest). The
archive is named `marshal_<version>_<os>_<cpu>.tar.gz`. Select
`darwin` for macOS or `linux` for Linux, and `arm64` for ARM64 (including
Apple Silicon) or `amd64` for x86-64 (`uname -s` and `uname -m` show which you
have; `x86_64` is `amd64`, `aarch64` is `arm64`). Release downloads ship with SHA-256
checksums only, without detached signatures.

Follow the [release INSTALL.md](https://github.com/Zen1th53/marshal/blob/main/release/INSTALL.md)
to verify the archive before extracting it and install the binary on macOS or
Linux. The same guide is included in the tarball. The binary can go in any
directory on your `PATH`; `$HOME/.local/bin` is only the default.

## Building from Source

To compile Marshal directly from the Git repository, you need a Go compiler (Go 1.26.12 or newer):

```bash
# 1. Clone the repository
git clone https://github.com/Zen1th53/marshal.git
cd marshal

# 2. Build the binary
go build -o marshal ./cmd/marshal

# 3. Install to your local path
mkdir -p "$HOME/.local/bin" && install -m 755 marshal "$HOME/.local/bin/marshal"
```

---

## Verifying the Installation

Check the installed version and verify runtime dependencies:

```bash
# Display binary version, commit hash, and build timestamp
marshal version

# Inside a project that is already set up: check Git, the project's state and its folders
marshal doctor

# Probe installed agent provider CLIs
marshal doctor --probe-providers
```

Run `marshal doctor` after the first `marshal` (or `marshal init`) in a project.
Before that it prints `NOT SET UP` and exits with 2, saying "Marshal isn't set
up in this project yet"; that is expected. `marshal doctor` checks system prerequisites, repository layout, and project
state. It runs Git version and worktree checks on the host and reports Git's
diagnostic if either check fails. Add `--probe-providers` to check installed
provider CLIs and versions. In a project that is set up it prints one verdict
(`PASS`, `DEGRADED` or `FAIL`) and, by default, only the rows that need you
(`--verbose` lists every check); how to read it is in
[Troubleshooting](troubleshooting.md#4-diagnostics-and-health-checks).

Next: [Getting started](getting-started.md).

---

## Updating Marshal

To check for or install updates from within the terminal:

```bash
# Check update status
marshal update

# Show the update and its confirmation command
marshal update install
```

`marshal update install` shows the current and target versions and asks for
confirmation. Unsafe or incompatible releases are refused; if installation
fails, the existing binary stays in place. Use the confirmation command shown
by Marshal for unattended installation. Running sessions keep their current
version until restarted.

You can also re-run the `install.sh` script to install the latest release.
