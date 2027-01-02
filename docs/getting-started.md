# Getting started

From 2.0.0 Marshal is a desktop app with Git, Node.js and npm inside: see [The desktop app](app.md). This page is about the terminal program, which is deprecated and will be removed; what it says about the first conversation holds for the app too.

## What you need

- **macOS or Linux** on `amd64` or `arm64`. (For Windows through WSL2 see [install.md](install.md); nobody has tried this version there.)
- **Git**, so workers can build on separate branches and Marshal can show diffs.
- **At least one engine**, installed and signed in with your own account:
  - **Claude Code** (`claude`)
  - **Codex** (`codex`)
  - **Antigravity** (`agy`)
- **Node.js 22 or newer with npm** if you use Claude Code or Codex. Marshal installs their ACP adapters itself into its own state folder. Antigravity speaks ACP built in and does not need Node.js.

Marshal was tried with real engines on Linux only. On macOS no real engine has run with it yet.

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```

The script downloads the latest release and `checksums.txt`, checks the SHA-256 checksum and puts `marshal` in `~/.local/bin`. If that folder is not on your `PATH`, the script adds one line to the start file of your shell, or tells you how to start Marshal. It installs no other software and uses no `sudo`. At the end it says what is still missing: Git, an engine, or Node.js 22 with npm when it finds Claude Code or Codex.

To see what it would do, without downloading the program or changing a file:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh -s -- --dry-run
```

| Variable | Effect | Default |
|---|---|---|
| `MARSHAL_INSTALL_DIR` | Folder for the `marshal` binary | `~/.local/bin` |
| `MARSHAL_VERSION` | Release tag to install (for example `v2.0.0`) | Latest release |
| `MARSHAL_NO_MODIFY_PATH=1` | Do not edit your shell startup file | Add to `PATH` |

To download and check a release yourself, or to build Marshal from its source, see [Installing by hand](install.md).

## First start

**Open only projects you trust.** Marshal can start an engine before your first message. Engines can load project settings and hooks as they start.

Go to your project folder and run `marshal`:

```sh
cd /path/to/your-project
marshal
```

Opening Marshal does not scan or index your project, and it leaves nothing in your project folder.

The terminal window opens in your terminal. To open the Web window as well, click **Open in browser** at the bottom right of the terminal window (or turn on **Open the Web window when Marshal starts** under **Settings**). If you start `marshal` where no terminal is attached, it prints a one-use local address on `127.0.0.1` that stays valid for five minutes.

## Sign in to an engine

On the Web, click **Model** (or the name of the model) in the bottom row of the message box. In the terminal, click **Model and effort**. You see which engines Marshal found.

- If an engine is **Not installed on this computer**, click **Get ...** to open its setup page and install it. Then click **Check it again** on the **Team** page, or **Look at ... now** under **Actions → Engines and limits** in the terminal.
- If an engine is **Installed, but not signed in**, click the button for it. **How to sign in to ...** opens the engine's own guide. **Sign in** (in the terminal **Sign in to ...**) starts the sign-in from Marshal. Where Marshal cannot do that, as on Linux, it says so and offers the guide. Use your own account, then have Marshal look again as above.
- The first screen does not check Node.js. When Marshal first opens Claude Code or Codex, it offers **Get Node.js** if Node.js or npm is missing. Marshal installs the ACP adapter itself. This can take a minute.

## Your first conversation

1. Pick an engine and model (or keep the default).
2. Check the permission mode shown beside the model name — for example **Manual** (Claude Code) or **Read-only** (Codex) if you want to be asked before any file change.
3. Type what you want in the message box and press **Enter** (or click the send button). It is sent at once.

In a **folder without code** your first message is answered like any other. When something larger is to be built, a card shows a plan of its folders first, and none of them is made until you click **Start this tree**. Click **Plan this as a tree** to ask for the plan yourself. In a project **with code** a card offers to study it; **Not now** puts the offer away. Both are explained in [Building a project as a tree](tree.md).

As the engine works, Marshal shows when it is waiting, thinking, reading files, or running tools. When the engine needs permission to edit a file or run a command, a card appears with the change or the command, and with the engine's reason if it gave one:

![A card in the Web window: Claude Code asks before it changes a file](img/permission-card.png)

On this Claude Code card, **Yes** allows the change and **No** refuses it. Choose **No, and say why** to explain your refusal. Other cards can have different choices. To end a reply early, click **■** (Stop reply) on the Web or **Stop** in the terminal.

Click **+** at the message box to attach a file. On the Web, **+ → Name a file** puts the name of a project file into your message. While a reply is streaming, further messages [wait in order](windows.md#waiting-messages).

## When the project folder is renamed or moved

On the same disk Marshal knows the folder again under its new name, with its conversations and memories. If you rename it while Marshal is open in it, open the new folder from that Marshal. On another disk Marshal cannot be sure and asks whether this is the project from the former folder. The page has a button for each answer.

## Closing Marshal

Click **Quit** in the terminal or **M → Close Marshal** on the Web. Both ask once before stopping running replies and workers. Closing only the page leaves Marshal running. Closing the terminal itself stops Marshal without asking. Unsent messages can be lost. See [The two windows](windows.md) for what happens on restart.
