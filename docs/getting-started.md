# Getting started

## What you need

- **macOS or Linux** on `amd64` or `arm64`. (Windows through WSL2 is described in [install.md](install.md), though nobody has tried 1.1.0 there yet.)
- **Git**, so workers can build on separate branches and Marshal can show diffs.
- **At least one engine**, installed and signed in with your own account:
  - **Claude Code** (`claude`)
  - **Codex** (`codex`)
  - **Antigravity** (`agy`)
- **Node.js 22 or newer with npm** if you use Claude Code or Codex. Marshal installs their ACP adapters itself into its own state folder. Antigravity speaks ACP built in and does not need Node.js.

Real engines have been tested on Linux. Running a real engine on macOS has not been proved yet.

## Install Marshal

### Latest published release (1.0.8)

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

The installer downloads the release archive and `checksums.txt`, checks the SHA-256 checksum, puts `marshal` into `~/.local/bin`, and adds that folder to your shell `PATH` if needed. It never uses `sudo` and installs no other software. At the end it prints what is still missing (Git, Node.js, or an engine).

To see what the installer would do without downloading or changing anything:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh -s -- --dry-run
```

Useful environment variables for `install.sh`:

| Variable | Effect | Default |
|---|---|---|
| `MARSHAL_INSTALL_DIR` | Folder for the `marshal` binary | `~/.local/bin` |
| `MARSHAL_VERSION` | Release tag to install (for example `v1.0.8`) | Latest release |
| `MARSHAL_NO_MODIFY_PATH=1` | Do not edit your shell startup file | Add to `PATH` |

For manual downloads and checksum verification without `install.sh`, see [docs/install.md](install.md).

### Building the upcoming 1.1.0 from `main`

The `main` branch holds 1.1.0, which is not released yet. With Go 1.26.12 or newer:

```sh
go build -o marshal ./cmd/marshal
```

Put the resulting `marshal` binary somewhere on your `PATH`, such as `~/.local/bin`.

## First start

Go to your project folder and run `marshal`:

```sh
cd /path/to/your-project
marshal
```

Opening Marshal does not scan or index your project, and it writes nothing into your project folder.

The terminal window opens in your terminal. To open the Web window as well, click **Open in browser** at the bottom right of the terminal window (or turn on **Open the Web window when Marshal starts** under **Settings**). If you start `marshal` where no terminal is attached, it prints a one-use local address on `127.0.0.1` that stays valid for five minutes.

## Sign in to an engine

Click the model selector below the message box on the Web (or **Model and effort** in the terminal) to see which engines Marshal found.

![Model window showing Claude Code installed but not signed in](img/sign-in.png)

- If an engine is **Not installed on this computer**, install it first using its own setup page and click **Check it again** on the **Team** page (or **Actions → Engines and limits** in the terminal).
- If an engine is **Installed, but not signed in**, click **How to sign in to ...** to open its authentication guide, sign in with your own account, and then click **Check it again**.
- The first time you use Claude Code or Codex, Marshal downloads its ACP adapter automatically and shows progress while it installs.

## Your first conversation

1. Pick an engine and model (or keep the default).
2. Check the permission mode shown beside the model name — for example **Manual** (Claude Code) or **Read-only** (Codex) if you want Marshal to ask before any file change.
3. Type what you want in the message box and press **Enter** (or click the send button). There is no extra Confirm step before sending.

As the engine works, Marshal shows when it is waiting, thinking, reading files, or running tools. When the engine needs permission to edit a file or run a command, a card appears with the exact diff or command and the engine's reason:

![Permission card in the Web window asking to create a file](img/permission-card.png)

Click **Yes** to allow it, **No** to decline, or **No, and say why** to decline and tell the engine what to do instead. Click **Stop** at any time to end a reply early.

You can attach files to a message with **+** (or **Name a file** on the Web) beside the message box. While a reply is streaming, any further message you send waits in order and goes out when the current reply finishes.
