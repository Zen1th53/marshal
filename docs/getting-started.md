# Getting started

Marshal is a desktop app. This page takes you from the download to your first conversation.

## What you need

- **The app.** Git, Node.js and npm are inside it, so there is nothing to install first. See [The desktop app](app.md) for the file for your computer. Linux is ready; Windows and macOS are a preview.
- **An account for at least one engine:** Claude Code, Codex or Antigravity. You sign in with your own account.

## Install

Download the file for your computer and open it. [The desktop app](app.md) names the files and says how to open the app on Linux, Windows and macOS.

## First start

**Open only projects you trust.** Engines can load project settings and hooks as they start.

1. Open the app and choose a project folder.
2. Marshal asks **Do you trust this folder?** once for each new folder. **Trust and open** opens the project. **Do not open** closes Marshal. Until you answer, nothing runs in the folder.
3. The start page names Claude Code, Codex and Antigravity. Click **Install** beside an engine that is missing.
4. Sign in to the engine with your own account. Marshal shows the step.
5. Send your first message.

Opening Marshal does not scan or index your project, and it leaves nothing in your project folder.

## Sign in to an engine

Click **Model** (or the name of the model) in the bottom row of the message box. You see which engines Marshal found. The **Team** page shows the same.

- If an engine is missing, click **Install** beside it.
- If an engine is **Installed, but not signed in**, click the button for it. **How to sign in to ...** opens the engine's own guide. **Sign in** starts the sign-in from Marshal. Where Marshal cannot do that, it says so and offers the guide. Use your own account, then click **Check it again** on the **Team** page.

## Your first conversation

1. Pick an engine and model (or keep the default).
2. Check the permission mode shown beside the model name — for example **Manual** (Claude Code) or **Read-only** (Codex) if you want to be asked before any file change.
3. Type what you want in the message box and press **Enter** (or click the send button). It is sent at once.

In a **folder without code** your first message is answered like any other. When something larger is to be built, a card shows a plan of its folders first, and none of them is made until you click **Start this tree**. Click **Plan this as a tree** to ask for the plan yourself. In a project **with code** a card offers to study it; **Not now** puts the offer away. Both are explained in [Building a project as a tree](tree.md).

As the engine works, Marshal shows when it is waiting, thinking, reading files, or running tools. When the engine needs permission to edit a file or run a command, a card appears with the change or the command, and with the engine's reason if it gave one:

![A card: Claude Code asks before it changes a file](img/permission-card.png)

On this Claude Code card, **Yes** allows the change and **No** refuses it. Choose **No, and say why** to explain your refusal. Other cards can have different choices. To end a reply early, click **■** (Stop reply).

Click **+** at the message box to attach a file. **+ → Name a file** puts the name of a project file into your message. While a reply is streaming, further messages [wait in order](windows.md#waiting-messages).

## When the project folder is renamed or moved

On the same disk Marshal knows the folder again under its new name, with its conversations and memories. If you rename it while Marshal is open in it, open the new folder from that Marshal. On another disk Marshal cannot be sure and asks whether this is the project from the former folder. The page has a button for each answer.

## Closing Marshal

Close the window. Marshal ends cleanly with the work saved. Replies and workers do not go on in the background. Interrupted work is offered again at the next start. See [The window](windows.md#starting-again-and-quitting) for what happens on restart.
