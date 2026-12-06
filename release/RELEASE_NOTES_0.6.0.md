# v0.6.0

Marshal drafts the architecture from the code and writes the next revision
after the code changes. Both run without a model. The check reads both
directions, follows symbol anchors, and uses exact import resolution for
TypeScript, JavaScript, Python and Go under the new rules.

## Added

- **An architecture draft from your code.** Open the architecture with the
  Marshal chat running in the default edition, with source in the project
  and no architecture accepted or waiting. Marshal groups the source by
  directory, reads the dependencies and counts the files.
  Each part starts as **Not described**. You can accept the structure as
  it is or have the Marshal name and describe its parts.
  `marshal architecture create` prints the draft in either edition.
  In the default edition, `--register` makes it pending when no
  architecture is accepted or waiting.
- **A revision you can review after a code change (default edition).**
  `marshal architecture sync` keeps the grouping and descriptions, updates
  dependencies and file counts, and adds parts for source nobody owns. It
  marks emptied parts as removed where the hierarchy allows and marks stale
  anchors **needs review**. It lists new uses with their import sites. Allow
  each with `--allow from:to` or return the change to the worker.
  `--register` sends a changed revision for your acceptance once it passes
  admission, you've decided the new uses and no draft is waiting.
  The Web Board offers **Review generated revision** and lets you
  list and allow new uses.
- **The check reads both directions.** An undeclared use or a part that
  had source at acceptance and owns none now is drift, even if a README
  remains. The check lists a proven unused dependency under **Out of date**
  without changing the status or blocking work. If unread source or an
  unknown import could hide a use, Marshal keeps the dependency.
- **Symbol anchors.** Use `path#Symbol` in a source anchor or lifecycle
  source, or `path#Type.Method` for a method. Anchors follow declarations
  across line shifts, including supported multiline declarations. If you
  rename or delete the symbol, the check names the missing anchor. Blank
  and repository-root anchors are unresolved. Submit and Accept check
  references and explain those they refuse.
- **Exact import resolution.** TypeScript and JavaScript use project
  settings, path aliases, workspace links, and package import and export
  maps. Python uses package and namespace layouts, initializer bindings,
  and search roots it can establish from the repository. Go uses the
  selected modules, workspace and replacements. Imports through remote
  replacements are external. Marshal charges a package use to owners of
  files that can build with the importer. Findings show build constraints. Go files
  whose names start with `_` or `.` stay in ownership scope and are skipped
  for import resolution.

## Changed

- **Marshal writes the dependencies at submit.** It reads the working
  tree and writes the dependencies, import connections and file counts.
  The Board and the review show which connections came from the code and
  which a model stated, such as HTTP or queue connections. A planned
  dependency allows the named pair and becomes a dependency when the code
  uses it. Accept rechecks dependency pairs, file counts, and path and
  reference rules.
- **One owner per source file.** The most specific path wins. Use `dir/*`
  for the files directly in a directory and `*` for the root's own files.
  A child part's directory needs a directory path in its parent.
  In a new architecture a dependency allows exactly the pair it names.
  Source under `build`, `dist`, `third_party`, `testdata` and dot-directories
  is in scope. `node_modules`, `__pycache__` and identified Go vendor
  trees are excluded.
- **The CLI and the Board show the grouping.** They show how many parts
  own source, the share of source files in the largest part, and how
  often a use between directories crosses a part boundary.

## Fixed

- **Architecture reads stay inside the repository.** A relative symbolic
  link to a regular file in the tree can be read. An outside or broken
  link, a submodule, or a file Marshal cannot read is reported with its
  reason. Source is read one file at a time up to 16 MiB.
- **Auto catches uses that change in untouched files.** The check reads
  both trees when a recorded resolver input changes, such as `pytest.ini`,
  `pnpm-workspace.yaml` or `go.work`, when a path is added, removed or
  changes type, or when a Go build constraint changes. It also checks
  source newly in scope and links whose targets changed. New undeclared
  uses and newly unreadable or unparseable source can block even in
  untouched files, as can Go files that lose their module. The check
  reports changes against the base even if it already had drift and
  catches parts that lose their last source file.
- **Incomplete checks cannot say VERIFIED.** An unresolved import names
  its file and line and is counted as unknown. With unknowns and no failed
  rule, the result is **PARTIAL**. Use `marshal --json architecture check`
  for the full list.

## Measured accuracy

Marshal was measured on nine public repositories and two holdouts. The
reference graphs were built independently with the Go command, the
TypeScript compiler, and Python's `ast` with file-system resolution
cross-checked with Grimp.

Part-level dependency precision and recall were both 1.0000 on all nine
after reconciling the reference graphs against the toolchain. There were
zero silent misses at part level.

- **Go** (cobra, etcd and kubernetes)
- **TypeScript and JavaScript** (express, nest and vscode)
- **Python** (requests, django and home-assistant-core)

Marshal followed Django's `sys.path` insertion in `docs/conf.py` and the
initializer binding for `from . import __version__` in requests. One
home-assistant-core import needed an optional wheel and was counted as
unknown.

The two holdouts were held back during initial tuning. On `vuejs/core`,
there were zero wrong edges and zero silent misses at part level, with
two workspace imports flagged because build output was absent. On
`python-poetry/poetry`, Marshal matched all 1,118 edges in the Grimp graph
after correcting two targets against CPython. The original reference
builder misread Poetry's namespace package.

## Upgrading

- Architectures you already accepted keep their rules and are shown as
  **legacy**. That includes shared paths and the earlier line-anchor
  rules. New drafts and revisions use the exact rules. In the default
  edition, run `marshal architecture sync` to prepare a legacy architecture
  for review under those rules.
- If two parts tie for a path in a new draft, submit refuses it and names
  the path and both parts.

## Known limits

- Computed import targets and runtime search paths Marshal cannot
  establish are counted unknowns. Build outputs absent from the
  repository are outside the check. An import that needs one stays unknown
  unless the code or configuration establishes its source.
- The check reads imports from source. Runtime connections over HTTP, a
  queue or a database still need to be described. Languages without an
  import reader get ownership checks.
- Marshal runs on Linux and macOS as before. On Windows, run the Linux
  build in WSL2.
