# Installing Marshal by hand

[`install.sh`](getting-started.md#install) downloads a release, checks it and puts it into a folder. This page does the
same by hand. You also need Git and one engine: Claude Code, Codex or Antigravity. Claude Code and Codex
need Node.js 22 or newer with npm.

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

## From the source

With Git and Go 1.26.12 or newer:

```sh
git clone https://github.com/Zen1th53/marshal.git
cd marshal
go build -o marshal ./cmd/marshal
```

Put the program `marshal` into a folder on your `PATH`. A build like this calls itself `dev`: it has no address for
reports and does not update itself.

## Removing Marshal

1. Let running work end, or stop it, and close Marshal in every other project.
2. Open **Settings**, on the Web or in the terminal.
3. At the end of the page click **Remove Marshal from this computer**, then **Yes, remove Marshal**.

This removes the program, the lines that `install.sh` wrote into the start files of your shell, and the local problem and
crash reports. Then Marshal ends. If the program file has another name, such as the name of a download, Marshal says that
it did not install it and removes nothing; delete that file yourself.

**Your projects stay as they are, and so do your conversations.** What Marshal keeps of your projects lies in
`~/Library/Application Support/Marshal/tree` on a Mac and in `~/.local/state/marshal/tree` on Linux (or
`$XDG_STATE_HOME/marshal/tree` when that is set). Deleting that folder deletes your conversations with Marshal too. On a
Mac, delete only the folder `tree`: the folder above it can hold the data of an older version.

## Windows, through WSL2

There is no Marshal for Windows itself. The program for Linux should run in WSL2. **Nobody has tried this version there.**

1. In PowerShell as administrator: `wsl --install`, then start the computer anew.
2. Install Git and your engine inside Linux, and Node.js 22 or newer with npm for Claude Code or Codex. Keep your projects there too, for example in `~/projects`.
3. [Install Marshal](getting-started.md#install) inside Linux and start `marshal` in the folder of a project you trust.
4. Click **Open in browser** in the terminal window. If Marshal shows a link instead, try it in your Windows browser.
