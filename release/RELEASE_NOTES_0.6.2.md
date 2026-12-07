# v0.6.2

A stronger Web Board: review evidence on every task, themes, and calmer
Home and Memory pages.

## Added

- **Review evidence in the task drawer.** Open a task on Work to see the
  reviewer's verdict, reasons, checks, changed files and the reviewed
  diff with added and removed lines tinted. Long diffs open with
  **Show all**.
- **Themes.** The header offers System, Dark and Light. System follows
  your computer and a chosen theme is remembered.

## Changed

- **Home** keeps the Marshal's message and your reply together in one
  conversation card, with run details below.
- **Memory** shows records beside their details on a wide screen and
  counts as compact chips.
- **Architecture** hides controls that do nothing before an
  architecture exists, makes the waiting review the main button, and
  keeps every status filter in one menu.
- **The demo board** (`MARSHAL_WEBBOARD_DEMO=running go test
  ./internal/webboard -run TestDemo -v -timeout 0`) serves an
  architecture, memory and task reviews, and the browser smoke walks
  every page in both themes at desktop and phone width.
