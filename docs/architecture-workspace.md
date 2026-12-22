# Architecture workspace

Open **Architecture** on the Web Board to see the accepted map, findings by
area, and owner notes. Review a pending proposal there, leave comments and
select **Accept revision N** above the review diagram. **From you** on the Web Board and **Ctrl+K**, then `architecture`, in the terminal both open this review. If Accept is disabled, the review shows the reason and how to proceed beside the button. You can accept a revision with a suggested rule and review its memory record separately in **Memory**.
After a goal finishes, `/marshal architecture` opens the accepted map.

In the default edition, submit checks every project contract revision against
tracked source and untracked source Git does not ignore, using the compiled
scope below. Source means Go, JavaScript, TypeScript,
Vue, Svelte and Python files, plus source in languages whose imports Marshal
does not read yet (such as Rust, Java, C and C++). If Git cannot read a folder
it needs to scan, Marshal reports the folder and the error. The Marshal
chat can open the review in your browser and receive the instruction recorded
when you select **Accept**.

The project contract models top-level areas or planes as components with no
`parent`. A child sets `components[].parent` to another component's ID, and
each of its paths must be covered by one of its parent's paths. Nesting can
span multiple levels. A component with children has its own sub-architecture
view. The Board's Roomy browser view draws three levels. Its deepest drawn
blocks show a count of any hidden descendants, and their connections end at
the closest drawn ancestor. Select a block and open its sub-architecture to
see its children, or search for any part to jump directly to its level. The
review keeps translated labels, revision styling, and **Only this goal’s
changes** available in the overview. Existing links with `layout=classic`
open the classic drawing. Custom workspace areas use durable member records.

Every diagram, on the Board and in the review, scrolls with the wheel and
sideways with Shift+wheel, zooms from 25% to 400% with Ctrl/⌘+wheel or a
pinch, and pans by dragging. The −, +, **Fit** and **100%** buttons and the
keys (arrows, `+`, `-`, `0`, `1`) do the same. Click an element to select it
and see its details; `Esc` or a click on empty space clears it. See
[Moving around a diagram](board-and-keys.md#moving-around-a-diagram).

Each active dependency uses `components[].dependencies` and a
`connections[]` entry with `from`, `to`, and `carries`. The arrow points
from the dependent component to its dependency. In a new draft Marshal
writes both from the code (see
[Marshal writes the dependencies](#marshal-writes-the-dependencies)); a
model states only the connections that do not show in imports. New drafts
also give each stated connection a `protocol` (transport or call mechanism)
and `access` (the source's operations on the target). Access values are `R` (read), `W`
(write), `X` (execute or call), `RW`, `RX`, `WX`, and `RWX`. Connection
labels display these details when present. Both fields are optional in stored
contracts. The contract MCP accepts an empty access string as omitted.

Optional `logic[]` entries describe known lifecycles. Each entry has an
`id`, an owning `component` ID, a `source` from code or confirmed design,
and `steps`. A step has an `id`, `label`, `kind` (`step` or `state`),
`lane`, and non-negative `order` within that lane. Optional `transitions`
have an `id`, `from` and `to` step IDs within the same lifecycle, and an
optional `guard`. The browser comparison identifies transition endpoints by
lane, label and step ID. Editing a lifecycle, including a transition guard,
marks its owning component as changed in the terminal Accept architecture card,
browser review, and component-filtered `marshal_architecture_history`.
`marshal_architecture_at` with a component filter includes lifecycles owned by
that component and its descendants. Standalone drafts place the same sourced lifecycle
declarations under the owning component's `logic` field.
Logic displays the selected lifecycle and its source in the Board and the
browser review. On the Board, select a declared transition or its caption to
read the full condition in the findings popover.
Hybrid opens a declared lifecycle from its owning component. With no
declarations, the existing task lifecycle still appears for contracts that
identify its source. Other behavior remains unknown.

To inspect a supplied proposal file outside a Board session, run
`marshal architecture serve --proposal proposal.json` from an initialized
project. This command is available in both editions. The
English review opens without a model provider. If Marshal cannot translate the
review into your approved language, the page explains that it is showing
English controls and the proposal's original text.

Function capabilities come from `docs/features.yaml`. A feature can declare
`component: <contract-component-id>` and `status: works|partial|stub|dead|unknown`.
Missing status means unknown. Missing or absent component ownership attaches the
capability to the whole contract. Source paths do not imply component ownership.
The initial inventory explicitly records unknown until status evidence is reviewed.
A block's dot reports the worst status (dead, stub, partial, unknown, works), and
its tooltip includes the capability count. Function status is separate from the
finding lifecycle.

Kind, severity, and status filters combine with search over findings, functions,
and member labels. Severity and “Only problem places” select problems. Popovers
include individual function statuses and the available finding status actions.
Finding lifecycle is open, planned, fixing, fixed, verified. Planned remains
planned; fixed and verified updates require explicit closure evidence. Repeated
producer deliveries preserve lifecycle disposition and closure evidence. A new
failing delivery reopens a fixed or verified finding. Partial reruns never close
findings merely because they were absent from the results.
Updates use the Board's authenticated preview/apply flow and workspace revision.

`#arch-<elementId>` opens an element's popover; the link in its popover uses the
durable ID, so it survives element renames. Natural-size maps scroll horizontally
on phones; popovers fit the visible map width. Accepted-contract availability
continues to follow the edition's existing support and is labelled when unavailable.

Architecture revisions are stored locally as immutable NOW or THEN sets, separate
from accepted contract authority. The initial accepted contract is projected as
NOW revision 1 without changing its canonical bytes or digest; coverage starts
unknown. Each set freezes its source commit, dirty-content digest, build tags,
explicit connection IDs, element aliases/tombstones, area membership, evidence
references and view. THEN revisions name their exact NOW baseline and describe
intent, not verified implementation.

The Board revision selector browses saved revisions read-only. The authenticated
`GET /api/architecture?kind=NOW&revision=1` endpoint returns the frozen view and
history; omitted parameters return the current workspace. Historical reads do not
run observation producers. A warning discloses when HEAD moved. Evidence remains
private/local unless explicitly exported. Append operations compare the exact
parent digest and revision transactionally; this does not add acceptance commands.

## Checking code against the architecture

In the default edition, Marshal checks code against the accepted contract
without running it. In a compiled architecture, each in-scope source file
must have one owner, and a use of another part needs a declared dependency
or planned dependency for that pair. A part with no files and no earlier
source count is unimplemented. Anchors can name symbols such as
`calc.go#Add`. See [what the check notices after the code changes](#what-the-check-notices-after-the-code-changes).

Marshal reads imports from Go, JavaScript, TypeScript, Vue, Svelte and Python.
Comments and string literals are masked first, so an import that appears only in a
comment or a string is not a use. Legacy architectures resolve JavaScript
and TypeScript imports relative to the importing file. Python imports
resolve from the repository root or relatively, and `from . import name`
also reaches the module `name`.

### Exact rules for a compiled architecture

Every draft the Marshal submits is marked compiled (`compiled` in the
contract; Marshal writes it, a value a model types is replaced). A compiled
architecture is held to exact rules, and submit and the check apply them
with the same functions on one snapshot of the project, so an architecture
that was admitted does not read DRIFTED for ownership at the commit it was
made from.

- **One owner per path.** A path listed by two active parts is refused at
  submit, a child repeating its parent's path included. The refusal names
  the path and both parts.
- **Direct files.** `dir/*` covers the files directly in `dir` and `*`
  covers the repository root's own files. Use a directory path to cover
  a child part's directory. The most specific match owns a file, starting
  with its own path, then its direct-files selector, then the nearest
  declared ancestor directory.
- **Imports use the owners of resolved files.** Marshal resolves each
  import according to the language's rules. A Go package can have
  several owners, depending on which files can build with the importer.
- **JavaScript and TypeScript resolution uses project settings.** Marshal
  reads the importing project's settings, including inherited options,
  path aliases and base URLs. It uses workspace packages, pnpm links,
  package conditions for the import or require site, and supported literal
  Vitest settings.
- **Python resolution uses repository search paths.** Marshal reads
  package and namespace layouts, initializer bindings, packaging and
  pytest settings, and supported literal search-path changes and import
  calls.
- **Unresolved imports count as unknown.** Each `unresolved_import` names its
  file and line and gives a reason such as `missing_target` for a missing
  file. With unknowns and no failed rule, the tree is PARTIAL.
- **Scope by evidence.** A source file is left out of the ownership rule only
  where the tree itself shows it is not the project's code: Git's own folder,
  Marshal's state folder, `node_modules`, `__pycache__`, and a `vendor`
  directory with an available regular `modules.txt` (a Go vendor tree).
  `build`, `dist`, `third_party`, `testdata` and directories whose name starts with `.` hold
  code people write, so they are in scope. One function decides this for the
  submit coverage rule, the check, the gates and the Web code view.
- **A declared path that matches no file** is listed as `missing_path`
  when the part has other files. A part with neither files nor an earlier
  source count is listed as unimplemented.
- **Symbolic links and submodules.** The check lists a commit with every
  path's mode. Marshal follows relative links that resolve to regular files
  in the same tree. Broken or outside links, submodules and indexed files
  unavailable in the working tree are reported as unread, with the reason.
- **Large files.** Import extraction streams source files one at a time
  up to 16 MiB, including generated code. Larger files are counted as
  unread and reported with the reason. Manifest and source-anchor reads
  have a 512 KiB limit.
- **Go modules.** Requirements, workspace membership and applicable
  replacements determine which module an import uses. A local replacement
  uses the replaced module's import path, even if its `go.mod` declares a
  different path. An in-tree replacement directory without a `go.mod` yields
  `go_module_mismatch`. A remote replacement is external even if the tree
  contains a module with the original name.
- **Go build constraints.** Marshal reads imports across platforms and
  build tags, and charges a package use to the owners of files that can
  build with the importer. Findings can say `(only in builds with windows)`.
  A malformed `//go:build` header is reported as unparsed.
- **Go files ignored by the toolchain.** File names beginning with `_` or
  `.` stay in ownership scope and are skipped for import resolution.
  An import-section parse error under `testdata` or a directory beginning
  with `_` or `.` is reported as a note.

### Marshal writes the dependencies

A model groups the code into parts, names them and explains them. It never
writes a dependency or an import connection: Marshal reads the code and
writes them into every draft when it is submitted. One plain function does
this (`archconform.Compile`); it runs no model and no project code, and the
same draft over the same files always compiles the same.

- **What Marshal writes.** For the submitted grouping over the working
  tree: each part's `dependencies` as the exact set of uses between parts
  that the imports show; one `connections` entry of kind `import` per use
  (protocol `import`, and `carries` lists the imported names used most);
  `source_files` per part and `compiled.snapshot`, a digest of the paths
  in the snapshot with their modes and object IDs.
- **Dependencies follow the evidence.** Marshal adds observed uses and drops
  unused dependencies. When rechecking a compiled draft, it keeps an
  existing dependency if unread source or an unresolved import could hide
  its use. The submit answer lists counts and examples of added and dropped
  dependencies under `compiled`.
- **Connections a model states** are kept as kind `runtime`: HTTP, a queue,
  a database, a subprocess, or what a dependency carries in plain words. A
  stated connection needs no dependency. The text rule (a non-empty
  `carries`) applies to stated connections only.
- **Planned uses.** `planned_dependencies` names a part that the goal's work
  will use and the code does not use yet. It allows exactly that pair, so
  the work can be built, and Marshal makes it a dependency once the import
  exists.
- **Exact grants.** In a compiled architecture a dependency allows exactly
  the pair it names. A dependency between two areas does not allow the parts
  inside them.
- **Self-check.** Marshal checks the compiled draft against the same
  snapshot before it is kept, so a freshly submitted architecture never
  reads DRIFTED for a dependency. What the check could not decide is counted
  in the answer.
- **Accept compiles again.** Accept refuses the draft if dependency pairs
  or source-file counts changed or a path or reference check fails. The
  refusal lists the differences so you can submit a revised architecture.
- **Size.** A compiled architecture over the 64 KiB cap is refused with a
  message that asks for fewer, coarser parts.
- **Labels.** The NOW diagram and the review in the Web Board's Architecture
  section mark what Marshal read as **Extracted from code** and a model's words
  as **Stated by a model**. A planned use is marked planned.

### What the check notices after the code changes

The check of a compiled architecture reads both directions: what the code
does that the architecture does not allow, and what the architecture states
that the code no longer does.

- **A dependency the code no longer uses** is out of date, not wrong. It is
  listed apart, as `unused_dependency`, in a sync list (`sync` in the JSON
  report). It is never a failed rule and never an undecided one: the status
  stays what it was and nothing is blocked, in Auto and in Manual alike.
  `marshal architecture check` prints the list under "Out of date", and the
  Board shows the count beside the status. Marshal omits a dependency from
  this list if unread source or an unknown import could hide its use.
- **An emptied part** is a failure, `emptied_part`: the part had source
  files when the architecture was accepted and owns none now. A leftover
  note or configuration file in its folder does not change that. A part
  that never had a source file is planned, as before.
- **Symbol anchors.** A source anchor or a lifecycle `source` names code as
  `path#Symbol`, and a method as `path#Type.Method`
  (`internal/store/db.go#DB.Query`). It holds while the file declares the
  symbol, wherever in the file that is, so added or removed lines above it
  change nothing. A renamed or deleted symbol, or a deleted file, is the
  failure `missing_anchor`. Marshal stores no line for it; a line shown
  beside it is read from the file at that moment. Go declarations are read
  with Go's own parser (functions, methods, types with their fields and
  interface methods, constants, variables). TypeScript, JavaScript and
  Python are scanned with comments and strings masked, including supported
  multiline declarations. This covers functions, classes and their
  members, interfaces, types, enums, top-level values, and member
  assignments such as `app.handle = ...`. Marshal also scans declarations
  inside Vue and Svelte scripts. Submit refuses symbols in languages it
  cannot check.
- **Submit names unresolved references.** In a compiled draft, a source
  anchor can name a file, line, symbol or directory. A lifecycle `source`
  must name a file, line or symbol. Submit reports blank and repository-root
  anchors, missing files and symbols, and invalid lines with their reasons.
  A path written in backticks in the purpose, a responsibility, an
  invariant, a prohibited change, a
  stated connection or a lifecycle label must exist too; a path inside a
  declared place where nothing is built yet is planned and is accepted.
  Anchors marked `needs review` are admitted as counted unknowns. Accept
  checks the references again.
- **Legacy architectures** keep the rules they were accepted under: a
  `path:line` cite must name lines that exist, any other anchor text is not
  checked, and `#` has no meaning there.

### Marshal writes the next revision from the code

After the code changes, Marshal can write the next revision of the accepted
architecture itself. No model is asked for structure, and the same files
always give the same revision:

- **Kept as accepted:** the grouping, every identifier and every text.
- **Written from the code:** each part's dependencies and source-file
  count. Marshal drops unused dependencies when the import evidence is
  sufficient.
- **A formerly populated part with no source or active children** is
  marked removed, with its lifecycles. A part that never had source stays
  as a plan.
- **A listed path that matches no file** can be dropped from a formerly
  populated part when another path remains and the hierarchy still covers
  its children.
- **Source no part owns** gets a new part at its directory, named from the
  path and described as **Not described** with the files Marshal counted.
- **A sentence whose code is gone** is kept and marked: a source anchor or
  lifecycle source that no longer resolves becomes
  `needs review: <the anchor> (<why>)`, and a path in backticks that no
  longer exists loses its backticks. A marked anchor is undecided
  (`unverified_anchor`), not a failure, until somebody rewrites it.
- **A new use is your decision.** Marshal never decides whether a new
  dependency is right. A use of another part the accepted architecture does
  not allow is listed with the import sites behind it and left out. You
  allow it in this revision when the code needs it; a
  revision is registered only when no such use is left undecided.

The result is an ordinary next revision: it is validated, shown and accepted
through the same path as a revision the Marshal submits, and it names what
it changed in its revision reason. For a legacy architecture the same
function writes the revision that holds it to the exact rules, with the
dependencies the code has; a use the legacy architecture's own dependency
lists did not allow is still left to you.

When default Auto has integrated its tasks and is waiting for delivery,
the Web Board offers a revision from the integrated commit. Accept the
revision in the Web Board's **Architecture** section, then retry delivery
from Home. Until then, the target branch stays at its approved base.

- `marshal architecture sync` prints what the revision would change.
  `--allow from:to` allows one new use (repeat it for more) and
  `--register` makes a changed revision pending after it passes admission
  and all new uses are decided, provided no other draft is waiting. The
  command is available in the default edition.
- On the Board's Architecture page, **Review generated revision** appears
  when the check found something such a revision settles: a dependency the
  code no longer uses, source no part owns, a part with no source left, a
  cited place that is gone, a new use, or a legacy architecture. With a new
  use the page offers **List the new uses** and **Allow them and review
  generated revision**. The action registers the revision for you to review
  and accept in the Web Board's **Architecture** section. Nothing is offered
  in the terminal Board, and nothing is forced in Manual or in Auto.

### The change check reads the whole tree when resolution can change

In Auto, the change check compares the touched source in the base and
candidate commits. For a compiled architecture it checks **both whole
trees** when a recorded resolver or scope input changes in either tree,
when a path is added, removed or changes type, or when a Go build
constraint changes. Inputs include files such as `pytest.ini`,
`pnpm-workspace.yaml`, `pnpm-lock.yaml` and `go.work`, and indirect inputs
such as inherited TypeScript settings. The comparison includes source
links whose targets changed or were edited, and treats source newly in
scope as added for ownership checks.

The check reports new undeclared uses even in untouched files and
returns a change in Auto under the enforce policy. It also catches new
unowned source and parts that lose their last counted source file, even
with a README left in place. A blocking unknown (`unparsed`,
`no_go_module` or `unread`) can return the change if it affects a
touched file or is new in an untouched file. An unresolved individual
import is an unknown in the whole-tree report. Legacy architectures keep
their earlier change check.

### Marshal drafts the structure itself

In the default edition, open **Architecture** on the Web Board or choose `architecture` from **Ctrl+K**
on the terminal Board. The Marshal chat must be running, the project must
have source, and there must be no accepted or pending architecture.
Marshal drafts the structure from the working tree without a model.

- **Parts are directories.** Marshal starts with the top-level directories
  and then opens the largest part into its own directories, again and again.
  The files directly in an opened directory form one part (`dir/*`), so a
  package directory is never split. A chain of directories that hold one
  directory and no source file is one part, listed by its first directory
  with `go.mod`, `package.json` or `pyproject.toml`, or by the top of the
  chain.
- **Limits.** The draft has at most 90 parts and 48 KiB once compiled.
  The encoded arguments for sending it back with names have a 15 KiB budget.
  A directory whose parts would not fit stays one part and the
  next largest is tried. A project with more top-level directories than
  that keeps the largest ones and puts the rest into one part named `rest`.
- **Facts only.** Every identifier comes from a path (`internal/app` becomes
  `internal-app`; the root's own files become `root`). Every responsibility
  starts with **Not described** and holds only what Marshal counted: the
  files and their languages. Dependencies are written by the same compile
  step as for any draft, so the draft is never DRIFTED at the files it was
  made from. The same files always give the same draft.
- **Memory.** Every entry of your memory inventory is listed as context
  only. A structure-only draft makes nothing binding.

The draft is the pending architecture like any other. You can accept it as
structure only. The Marshal is asked, through its inbox, to name and describe
the parts: it may merge sibling parts, must keep the paths, and submits the
result through the usual tool, where Marshal writes the dependencies again.
This runs only when you open the architecture; nothing is drafted in the
background. It needs the Marshal chat open, because your Accept is bound to
the chat's session.

`marshal architecture create` prints the same draft in a terminal, and
`marshal architecture create --register` makes it the pending architecture
when none is accepted or waiting. The governed edition prints the draft and
registers nothing.

Beside the status, the Board's architecture view shows three figures, so a
coarse grouping is seen for what it is: how many parts own source, the share
of the source files the largest part holds, and the share of the uses
between directories that cross a part boundary. `marshal architecture check`
prints the same line. A contract with one huge part, or with parts that
never meet, can be VERIFIED and still check little.

A client that calls Marshal's tools itself asks for the draft with the proposal
`{"action":"stage","stage":"architecture"}`. The stage does not change a draft that
already waits; ask the Marshal in the chat to name and describe its parts.

### Legacy architectures

An architecture accepted before the compiled mark keeps the released rules,
and the check, the CLI and the Board say **legacy**. When several parts name
the same most-specific path, each owns the file. A file is in a task if any
owner is in that task, and an import is allowed if any pair of owners is
allowed. Import targets are matched to the nearest declared part at or
above the target, with file extensions also tried.

The legacy ownership rule covers every source file
in a language Marshal knows, tests and examples included, except under
`vendor`, `node_modules`, `third_party`, `dist`, `build`, `testdata`,
`__pycache__` and directories whose name starts with `.`. Of those,
`vendor`, `node_modules`, `testdata` and `__pycache__` never hold the
project's own code and are not read at all. A `build`, `dist`,
`third_party` or dot-directory can hold real code (a Go package named
`build`, for example). Its source is not held to the ownership rule, but its
imports are read at hand-in, merge and delivery and in the whole-tree check
wherever a component owns the file. The whole-tree check counts that source
as `skipped_source` and stays PARTIAL while there is any. A file there that
cannot be read or parsed keeps the tree PARTIAL but does not return work.

A Python absolute import counts as a use when the checked commit has the
module (`a/b.py`), regular package (`a/b/__init__.py`) or a folder of Python
files below the top level (`a/b/`). A standard-library module that shares a
top-level folder's name is not a use. Python reads a backslash-continued
statement as one line. The legacy whole-tree check reports
`unresolved_import` once per file for imports it cannot resolve that may
name project code, such as a path alias or base-URL path in an enclosing
`tsconfig` or `jsconfig`, a workspace package by name, or a Python package
that needs another directory on the import path. If a guessed regular
expression or string may hide a relative import, the file counts as
unparsed. A committed symbolic link or submodule counts as unread.

The next revision Marshal submits is compiled. It must give each path one
owner and cover the additional source in the exact scope.

New contract drafts carry `explicit_dependencies: true`. Each component's
`dependencies` list, which Marshal writes, is then its complete allow-list
(with its `planned_dependencies`), and an empty list means the component may
use no other component. A contract accepted before this
field keeps its earlier dependency rule: if it declares no dependency at
all, a hand-in, merge or delivery that adds a use of another component is
still returned, but uses already in the code are only recorded and keep the
whole-tree check PARTIAL. The next revision you accept makes the lists
explicit.

`marshal architecture check [--commit REV]` checks a whole commit (`HEAD` by
default). It reads the code from Git objects, not from the working tree, and
needs no model provider. It opens the project's Marshal state read-only, as
a client: it never takes over the project, so it never finishes an
interrupted merge, and a bad `--commit` is refused before anything is
opened. The accepted architecture lives in that local state, so in a fresh
clone without it the command says Marshal is not set up, creates nothing and
exits 2. It is a local check, not a CI gate, until the architecture lives in
the repository. It checks one whole tree; there is no `--base`/`--candidate`
change check yet. Inside a run, the hand-in, merge and delivery checks
compare each change with its base.
The Board keeps the result per commit and architecture, so an unchanged
`HEAD` is not read again.
Every file is checked; nothing stops at a file count. It prints one state:

| State | Meaning | Exit status |
|---|---|---|
| VERIFIED | Every rule Marshal checks passed for this tree | 0 |
| PARTIAL | No rule failed, but at least one could not be decided | 10 |
| DRIFTED | At least one rule failed | 11 |
| UNCHECKED | There is no accepted architecture, or this edition has none | 12 |

A rule that cannot be decided is never a pass. Examples are source over
16 MiB, a Go import section that does not parse, Go source that no `go.mod`
covers, source in a language whose imports are not read, an import Marshal
does not resolve yet, a component with no file, an anchor that names no
file, and a legacy contract with undeclared uses or with source under a
`build`, `dist`, `third_party` or dot-directory. VERIFIED covers the rules
above for imports read from source text. Resolution available only to a
build tool may reveal other uses. An anchor whose line
reference is malformed (`calc.go:0`, `calc.go:8-2`) fails.
`--json` prints the full report with every finding and every undecided rule.
The `marshal_architecture_conformance` tool returns the same state with its
lists capped for display and the rest counted.

When the architecture reviewer cites a file line such as `calc.py:2`, that
file and line must exist in the reviewed commit. The lines are counted as
the file is read, so a cite into a large file is never loaded whole. A cite that does not
resolve, or that is malformed (`calc.py:0`), refuses the review, and only
resolved cites count as evidence.

### Measuring the engine

`tools/archbench` is a development tool, not part of the product. It runs
the same exported functions the product runs and writes what they return as
JSON, so an outside scorer can compare Marshal's result with an independent
truth (a language's own toolchain, run by the scorer, never by Marshal).
`archbench dump <repo> <out.json>` extracts every import site of a commit
and checks it under one part per directory; `archbench check <repo>
<contract.json>` checks a contract and prints the sync list; `archbench
submit` compiles a draft; `archbench create <repo> <out.json>` drafts a
structure-only architecture; `archbench sync <repo> <accepted.json>
<out.json>` writes the next revision of an accepted architecture from the
code; `archbench uses` lists every use between parts
with the import sites behind it; and `archbench symbols` lists the
declarations a symbol anchor can name. It carries a small corpus of synthetic
projects with a hand-written truth (`archbench fixtures`), and its tests hold
the engine to that truth exactly: nothing wrong and nothing missed.

When an architecture is activated at Accept, Marshal checks again that it
covers every source file and that its anchors resolve: source added, or a
cited file removed, since it was submitted refuses the activation and is
kept as an event.

Each worker receives one valid JSON slice of the architecture for its task.
The slice contains the task's components with the components inside them,
what each may use, the project's invariants and prohibited changes, the
components it may use, the names of the components that use it, and a map of
every other component. A slice over 24 KiB leaves out whole sections in a
fixed order and names them in `omitted`: dependency notes and lifecycles,
then dependency paths, then the system map and consumer names, then the
task's own descriptions. Paths, allowed dependencies, invariants and
prohibited changes are never left out. If they alone exceed 48 KiB, an Auto
task is refused with `TASK_SCOPE_TOO_BROAD` and the size of each component;
split it into narrower tasks. Manual work is not refused. The required
project context packet for a task also carries only the task's components,
the components containing them and those they may use, and names the rest.

The current workspace carries a live drift badge. **DRIFTED** means the
whole-tree check of the checked commit failed a rule (the same DRIFTED that
`marshal architecture check` reports: an undeclared use of another part,
source that belongs to no part, or an anchor that does not resolve), or a
Manual run recorded drift that is not closed yet. A legacy contract's
undeclared uses are undecided, not failures, so they do not raise it.
**PENDING** means the code could not be checked. **PARTIAL** means no drift
was found; it is not a full verification, because imports are read from
source text and not every rule is checked yet. The badge never says VERIFIED,
and saved revisions carry none. Manual drift clears when you close its
findings with evidence.

A handed-in or merged file whose imports cannot be decided is never a pass:
what it uses is unknown. That is a file whose imports cannot be read (a
comment, string or template literal that never ends), a Go file that no
`go.mod` covers, or a file over 16 MiB. The hand-in and change checks
stream source one file at a time up to that limit. In Auto under the
enforce policy, the hand-in or merge is returned. A Manual hand-in keeps
it as a warning and carries on.
In a legacy check, a `go.mod` edit that moves a module triggers a reread
of every Go file in the run.

In Auto under the enforce policy, a merge publishes only under the
architecture it was checked against. If
another architecture is accepted after the check and before the publish, the
merge publishes nothing and is checked again on the next try. Recovery of an
interrupted merge checks it again and publishes it only if the result
matches what was journaled. If the accepted architecture cannot be read, an
Auto brief, hand-in, merge or delivery stops instead of going on without it.

In Manual mode, review turns carry no architecture verdict, so a Manual task
is never returned for drift and drift never reaches the chat. A mismatch a
reviewer reports anyway is recorded as Manual drift and flagged on the
Board, like drift the hand-in, merge and delivery checks record.

Hand-in, merge and delivery conformance, architecture reviewer mismatches, and
design critiques are
stored as local findings when produced. Stable delivery identities deduplicate
retries and retain provenance, including candidate commits and review delivery
identities. Free-form design critique remains advisory on the whole-map scope;
it is never interpreted as a passing verdict.

Element aliases preserve anchors across renames. Changes to element declarations,
paths, or area membership invalidate older evidence. Removed or unresolved anchors
remain visible in the whole-map findings, marked stale. Evidence with unknown
freshness is also marked stale. The Board displays stale status alongside the
retained lifecycle disposition without verified styling; stale evidence does not
become current merely because a producer was rerun or a result was omitted.
