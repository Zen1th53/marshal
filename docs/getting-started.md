# Getting started

This page describes Marshal 1.1.0, the `main` branch, which is not released yet. The latest release, 1.0.8, works differently: [see below](#the-latest-release-108).

## What you need

- **macOS or Linux** on `amd64` or `arm64`. (For Windows through WSL2 see [install.md](install.md); nobody has tried 1.1.0 there yet.)
- **Git**, so workers can build on separate branches and Marshal can show diffs.
- **At least one engine**, installed and signed in with your own account:
  - **Claude Code** (`claude`)
  - **Codex** (`codex`)
  - **Antigravity** (`agy`)
- **Node.js 22 or newer with npm** if you use Claude Code or Codex. Marshal installs their ACP adapters itself into its own state folder. Antigravity speaks ACP built in and does not need Node.js.

1.1.0 has run with real engines on Linux. On macOS it has not been tried with a real engine yet.

## Build 1.1.0 from `main`

With Git and Go 1.26.12 or newer:

```sh
git clone https://github.com/Zen1th53/marshal.git
cd marshal
go build -o marshal ./cmd/marshal
```

Put the program `marshal` into a folder on your `PATH`, such as `~/.local/bin`.

## First start

Go to your project folder and run `marshal`:

```sh
cd /path/to/your-project
marshal
```

Opening Marshal does not scan or index your project, and it leaves nothing in your project folder.

The terminal window opens in your terminal. To open the Web window as well, click **Open in browser** at the bottom right of the terminal window (or turn on **Open the Web window when Marshal starts** under **Settings**). If you start `marshal` where no terminal is attached, it prints a one-use local address on `127.0.0.1` that stays valid for five minutes.

## Sign in to an engine

On the Web, click **Model** (or the name of the model) in the bottom row of the message box. In the terminal, click **Model and effort**. You see which engines Marshal found.

![The model window: Claude Code is installed, but not signed in](img/sign-in.png)

- If an engine is **Not installed on this computer**, click **Get ...** to open its setup page and install it. Then click **Check it again** on the **Team** page, or **Look at ... now** under **Actions → Engines and limits** in the terminal.
- If an engine is **Installed, but not signed in**, click the button for it. **How to sign in to ...** opens the engine's own guide. **Sign in** (in the terminal **Sign in to ...**) starts the sign-in from Marshal. Where Marshal cannot do that, as on Linux, it says so and offers the guide. Use your own account, then have Marshal look again as above.
- The first time you use Claude Code or Codex, Marshal installs its ACP adapter by itself. This needs Node.js 22 or newer with npm, and can take a minute. If Node.js is missing, Marshal says so, with a **Get Node.js** button.

## Your first conversation

1. Pick an engine and model (or keep the default).
2. Check the permission mode shown beside the model name — for example **Manual** (Claude Code) or **Read-only** (Codex) if you want to be asked before any file change.
3. Type what you want in the message box and press **Enter** (or click the send button). It is sent at once.

As the engine works, Marshal shows when it is waiting, thinking, reading files, or running tools. When the engine needs permission to edit a file or run a command, a card appears with the change or the command, and with the engine's reason if it gave one:

![A card in the Web window: Claude Code asks before it makes a file](img/permission-card.png)

Click **Yes** to allow it, **No** to decline, or **No, and say why** to decline and say what to do instead. The words on the buttons are the engine's own, so with Codex and Antigravity they differ a little. Click **Stop** at any time to end a reply early.

**+** at the message box attaches a file, in both windows. On the Web, **Name a file** puts the name of a file of your project into the message. While a reply is streaming, any further message you send waits in order and goes out when the current reply finishes.

## The latest release, 1.0.8

The install script gives you the latest release, which is 1.0.8 today. **1.0.8 is not what this guide describes:** it needs tmux 3.3a or newer, has slash commands, and keeps its data in `.marshal/` inside the project. Its guide is [the README of 1.0.8](https://github.com/Zen1th53/marshal/tree/v1.0.8).

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

The script downloads the release and `checksums.txt`, checks the SHA-256 checksum, and puts `marshal` into `~/.local/bin`. If that folder is not on your `PATH`, it adds it in the start file of your shell. It installs no other software and does not use `sudo`. At the end it names what is still missing: Git, Node.js or an engine. It does not check for tmux.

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

For manual downloads and checksum verification without `install.sh`, see [Installing by hand](install.md).
