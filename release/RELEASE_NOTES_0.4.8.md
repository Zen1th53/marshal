# v0.4.8

Richer architecture drafts, Technical/Logic/Hybrid architecture review with
findings on the drawing, and fixes found by starting Marshal on a new project.

## Added

- **Technical, Logic and Hybrid modes in architecture review.** The acceptance
  page now matches the Web Board's Architecture workspace: **Technical** opens
  by default in the roomy diagram, **Logic** shows actor lanes and state
  machines, and **Hybrid** links lifecycle steps to their blocks. **Accept**
  stays in the Technical view of the proposal being accepted.
- **Findings on the architecture drawing.** Severity-coloured badges mark
  findings on blocks, connections and areas and open an anchored popup with
  redacted evidence. Blocks carry a function-status dot, and the roomy view adds
  zoom controls (`Ctrl`/`Cmd` + wheel) and a minimap.
- **Project work-mode setting.** Each project stores a `work-mode` setting
  (`auto`), locked while a goal, draft, run or standalone worker can still
  progress. Existing projects stay on `auto` with no schema change.

## Changed

- **The Marshal drafts architectures with areas, logic and lifecycles.** Before,
  it drafted only components and connections, so the owner was asked to accept
  the old style of architecture. Lifecycle and logic changes now show in the
  review, history and comparison before Accept. Old contracts keep their digests.
- **The roomy layout is the default for every review link.** **Classic layout**
  stays available from the page or with `?layout=classic`.

## Fixed

- **The first architecture review opens on a new project.** `marshal
  architecture serve --proposal` no longer stops with
  `REQUIRED_CONTEXT_REVIEW_PENDING` when no architecture has been accepted yet,
  and makes no model call when the page needs no translation.
- **Worker setup failures are recorded as failed runs**, and their reservations
  are released.
- **Runtime state tracked by Git is refused.** Marshal stops before reading
  project state when Git tracks files in its runtime directory, and refuses a
  symlinked `.git` entry.
- **Task names cannot collide with integration worktrees.** A task named
  `integration` (in any case, with or without a revision prefix) is refused.
- **`marshal memory list` hides withdrawn records**, an invalid `--kind` lists
  the valid kinds, and the help and recall docs match the commands.

## Upgrade

Run `marshal update install --yes`, or install again:

```sh
curl -fsSL https://raw.githubusercontent.com/Zen1th53/marshal/main/install.sh | sh
```
