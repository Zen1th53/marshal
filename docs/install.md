# Installing Marshal by hand

`install.sh` downloads Marshal, checks it and puts it into a folder. This page does the
same without it. It describes a finished release of Marshal; the program built from this
branch has none yet, and until then you build it yourself (see the [README](../README.md)).

You need Git, and one engine: Claude Code, Codex or Antigravity. Claude Code and Codex
also need Node.js 22 or newer with npm. The first page of Marshal says what is missing.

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

5. Go into the folder of your project and start `marshal`. Everything else is a click.

A browser on a Mac marks what it downloads, and macOS may then refuse to open the
program. A download with `curl`, which `install.sh` uses, has no such mark.

To remove Marshal, delete the program. What it keeps of you and your projects lies in
`~/Library/Application Support/Marshal/tree` on a Mac and in `~/.local/state/marshal/tree`
on Linux. Deleting that folder deletes your conversations with Marshal too.

## Windows, through WSL2

There is no Marshal for Windows itself. The program for Linux should run in WSL2.
**Nobody has tried this Marshal there yet.**

1. In PowerShell as administrator: `wsl --install`, then start the computer anew.
2. Open the Linux that was installed, and do there what is written above for Linux. Git,
   the engine and Node.js have to be installed inside it too; those of Windows do not count.
3. Keep your projects inside Linux, such as in `~/projects`. Folders under `/mnt/c` are slow.
4. When no browser opens by itself, take the link to the page from the terminal window. It
   opens in the browser of Windows.
