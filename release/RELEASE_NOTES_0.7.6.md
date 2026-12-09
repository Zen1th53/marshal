# v0.7.6

## Marshal always opens

- A folder that is not a Git project opens the Board with a notice instead of a "too large to scan" screen; nothing in it is scanned, created or committed. In a Git project, a size check that does not finish at launch is a notice on the Board, not a refusal.
- Opening Marshal in a folder with no Git repository no longer starts a repository there by itself. Run `git init` and make a first commit, or `marshal init`, when you want to plan and build in that folder.

## Upgrade

Nothing to do.
