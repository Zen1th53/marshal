# v0.8.3

- **Marshal no longer stops at start-up when a channel entry contains a `---` line.** An entry that quoted front matter or a horizontal rule was taken as the end of the view's header once the view passed its size limit, and trimming then failed with "index out of range"; Marshal stopped every time it was started in that project. The header is now recognised first, and a view with nothing left to cut is kept as it is. Found by running v0.8.2 on Marshal's own repository.
- **A background refresh no longer fails on a runtime that has no store.** A refresh that ran while a workspace was closing could dereference a missing store; it now gets "no Marshal service" instead.

## Upgrade

Nothing to do. If Marshal v0.8.2 stops at start-up in a project, install v0.8.3 and start it again; no data is lost.
