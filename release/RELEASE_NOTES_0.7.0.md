# Marshal v0.7.0

v0.7.0 is the final release of Marshal in this repository. The repository is archived after
this release and receives no further updates.

The code is the same as v0.6.6: large folders no longer freeze Marshal, an unanswered
architecture request no longer blocks the review page, and limits show each account's plan.
See the v0.6.6 notes for details.

## For existing users

- Installed binaries keep working. `marshal update` installs v0.7.0 and then finds no newer
  release.
- Your project state in `.marshal/` is unchanged. `marshal state backup` keeps a copy.
- New GitHub issues can't be opened in an archived repository. `marshal report` can still copy
  the report or save it to a file.
