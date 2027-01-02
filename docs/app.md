# The desktop app

From 2.0.0 Marshal is a desktop app. Git, Node.js and npm are inside it, so there is nothing to install first. Linux is ready. Windows and macOS are a preview: they are not signed yet, and the macOS and Windows arm64 apps were not yet opened on a real machine.

## Download

Take the file for your computer from the [latest release](https://github.com/Zen1th53/marshal/releases/latest).

| Computer | File |
|---|---|
| Linux, x86_64 | `Marshal-2.0.0-x86_64.AppImage` |
| Windows, x64 | `Marshal-Setup-2.0.0-x64.exe`, or `Marshal-2.0.0-win-x64.zip` |
| Windows, arm64 | `Marshal-Setup-2.0.0-arm64.exe`, or `Marshal-2.0.0-win-arm64.zip` |
| macOS, Apple silicon | `Marshal-2.0.0-mac-arm64.zip` |
| macOS, Intel | `Marshal-2.0.0-mac-x64.zip` |

`SHA256SUMS` in the same release holds the checksums of these files.

## Open it

- **Linux.** Allow the file to run (in the file manager: Properties, then "Allow executing as program"), and open it. On a system without FUSE the app says how to start it unpacked.
- **Windows.** Run the Setup file, or unpack the zip and open `Marshal.exe`. SmartScreen warns about an app that is not signed: **More info**, then **Run anyway**.
- **macOS.** Unpack the zip and move Marshal to Applications. Gatekeeper warns about an app that is not signed: open **System Settings → Privacy & Security** and choose **Open Anyway**.

Then choose a project folder.

## Do you trust this folder?

Marshal asks this once for each new folder, on its own page. Until you answer, no Git command, engine or study runs there. **Trust and open** opens the project. **Do not open** closes Marshal. A folder in which you worked with Marshal 1.1 is not asked about again.

## Engines

The start page names Claude Code, Codex and Antigravity, each with **Install** when it is missing. After the install, sign in to the engine with your own account; Marshal shows the step.

## Closing

Close the window. Marshal ends cleanly with the work saved, and interrupted work is offered again at the next start.

## Updating

Download the new release and open it in place of the old one. The update on Marshal's own page is for the terminal program; on macOS it can break the installed app.

## The terminal program

The terminal window is deprecated and will be removed. Until then `install.sh` still installs it; see [Getting started](getting-started.md).
