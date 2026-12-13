# v0.9.13

A fix for 0.9.12: please upgrade.

- **No empty environment values.** 0.9.12 started providers with some directory variables set to an empty value. Claude Code's updater could then write into your project folder and break the `claude` command in `~/.local/bin`. Marshal now leaves such a variable unset when it is not set in your own environment. If `claude` stopped working after 0.9.12, reinstall Claude Code or point `~/.local/bin/claude` back to its version under `~/.local/share/claude/versions/`, and remove any `claude/` folder 0.9.12 left in your project.
- **The independent reviewer is a strong model.** When Marshal picks a reviewer or builder itself, it never uses a free, flash or mini model; if only weak models are available, it says so on the Board.

## Upgrade

Run the installer or `marshal update install`; your projects and settings are kept.
