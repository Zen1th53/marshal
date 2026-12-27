# Installing Marshal by hand

> **This guide describes Marshal 1.1.0, the `main` branch. It is not released yet.** To have it today, [build it from `main`](getting-started.md#build-110-from-main).
> The install script and the releases page give **1.0.8**, which looks and works differently: it needs tmux 3.3a or newer, has slash commands, and keeps its data in `.marshal/` inside the project. Its own guide is [the README of 1.0.8](https://github.com/Zen1th53/marshal/tree/v1.0.8).

`install.sh` downloads a release, checks it and puts it into a folder. This page does the
same by hand. The steps are the same for 1.0.8 today and for 1.1.0 once it is released.

What you need besides:

- **1.1.0:** Git, and one engine: Claude Code, Codex or Antigravity. Claude Code and Codex
  also need Node.js 22 or newer with npm.
- **1.0.8:** Git, tmux 3.3a or newer, and an engine; see [its README](https://github.com/Zen1th53/marshal/tree/v1.0.8).

## macOS and Linux

1. Open the [releases](https://github.com/Zen1th53/marshal/releases) and take two files of
   the same release: `checksums.txt`, and the archive for your computer. Its name ends in

   | Computer | End of the name |
   |---|---|
   | Mac with an Apple processor | `_darwin_arm64.tar.gz` |
   | Mac with an Intel processor | `_darwin_amd64.tar.gz` |
   | Linux on an Intel or AMD processor | `_linux_amd64.tar.gz` |
   | Linux on an ARM processor | `_linux_arm64.tar.gz` |

2. Check the archive in the folder with both files. The line of your archive has to say
   `OK`; if it does not, delete the file and install nothing.

       shasum -a 256 -c checksums.txt --ignore-missing     # macOS
       sha256sum -c checksums.txt --ignore-missing         # Linux

3. Unpack it and put the program into a folder of yours:

       tar -xzf marshal_*.tar.gz marshal
       mkdir -p ~/.local/bin
       mv marshal ~/.local/bin/

4. When `marshal version` is not found in a new terminal, add this line to the start file
   of your shell (`~/.zshrc` on a Mac, mostly `~/.bashrc` on Linux):

       export PATH="$HOME/.local/bin:$PATH"

5. Open only a project you trust. Go to its folder and start `marshal`.

A browser on a Mac marks what it downloads, and macOS may then refuse to open the
program. A download with `curl`, which `install.sh` uses, has no such mark.

To remove Marshal, close it in every other project, then click **Remove Marshal from this
computer** at the end of **Settings**, on the Web or in the terminal, and confirm. It removes
the program, the lines that `install.sh` wrote into the start files of your shell, and the
local problem and crash reports, then Marshal ends. Your projects stay as they are. If the
program file has another name, such as the name of a download, Marshal says that it did not
install it, removes nothing and goes on; delete that file yourself. What 1.1.0 keeps of you and your projects lies in
`~/Library/Application Support/Marshal/tree` on a Mac and in `~/.local/state/marshal/tree`
on Linux (or `$XDG_STATE_HOME/marshal/tree` when that is set). Deleting that folder deletes
your conversations with Marshal too. 1.0.8 keeps its data in `.marshal/` inside each project.

## Windows, through WSL2

There is no Marshal for Windows itself. The program for Linux should run in WSL2.
**Nobody has tried 1.1.0 there yet.**

1. In PowerShell as administrator: `wsl --install`, then start the computer anew.
2. Install Git and your engine inside Linux. Keep your projects there too, for example in `~/projects`.
3. For **1.0.8**, install tmux 3.3a or newer inside Linux, use the Linux download above and follow [the 1.0.8 guide](https://github.com/Zen1th53/marshal/tree/v1.0.8).
4. For **1.1.0**, [build from `main`](getting-started.md#build-110-from-main) inside Linux. Claude Code and Codex also need Node.js 22 or newer with npm. Start `marshal` in a trusted project folder and click **Open in browser** in the terminal window. If Marshal shows a link instead, try it in your Windows browser.
