# v0.5.0

v0.5.0 includes every fix of v0.4.13; see its release notes.

## Added

- **Project memory you confirm.** Marshal keeps what the Marshal and workers
  save as they work: decisions, requirements, preferences and notes. In the
  default edition workers can recall what the Marshal saved at once; what a
  worker proposes waits in a review queue. Nothing binds until you confirm
  it. Workers then get your confirmed decisions, requirements and
  preferences as binding memory, and a new provider session starts with
  them. The default edition's project contract can require only confirmed
  memory.
- **A Memory tab on the Web Board.** It lists memory by category and state,
  with a search box and an **Awaiting confirmation** view. A record opens in
  full, with where it came from. **Confirm as owner memory**, **Edit**,
  **Reject** (for a candidate) and **Tombstone** each show a preview, then
  **Confirm change**.
- **Confirm in the terminal.** `3` on the Board opens the Memory view. In
  **REVIEW QUEUE**, `a` keeps a candidate and `r` rejects it, each after
  `Enter`. In **AWAITING YOUR CONFIRMATION**, `a` shows the whole record and
  `Enter` confirms it, only after you have read it to the end (`j`, `k`,
  `PgDn`, `PgUp` scroll). `i` shows a record's details. **CONFIRMED BY YOU**
  lists what you confirmed. Editing and tombstoning are on the Web Board and
  the CLI.
- **Memory on the command line.** `marshal memory list` (with `--category=`
  and `--view=`), `show`, `confirm`, `edit`, `reject`, `tombstone
  --reason=TEXT` and `status`. `marshal memory review-legacy` lists what
  agents saved earlier, and `--confirm` confirms it in one pass.
- **Memory categories**: decision, requirement, preference, architecture,
  done and note. Only decisions, requirements and preferences bind workers;
  every screen says so when you confirm another category.
- **`marshal architecture check` (default edition).** Checks a commit (`HEAD`,
  or `--commit REV`) against the architecture you accepted, with no model
  provider, and changes nothing. Each source file must belong to one part,
  and a part may use another only through a declared dependency. The result
  is one of:
  - **VERIFIED** (exit 0): every rule Marshal checks passed.
  - **PARTIAL** (exit 10): no rule failed, but some could not be decided. It
    is never reported as a pass.
  - **DRIFTED** (exit 11): the code does not match the architecture.
  - **UNCHECKED** (exit 12): there is no accepted architecture to check.
  - **PENDING**: on the Web Board only, when the check could not run.
- **A drift badge on the Web Board's Architecture view**: **DRIFTED**,
  **PARTIAL** or **PENDING**, with the reason. It never says VERIFIED.

## Changed

- **Auto checks every merge and the delivery (default edition).** Hand-ins
  were checked before; now each merge and the delivered result are checked
  too, over the whole run. A task that adds a use of another part without a
  declared dependency is returned. A failed delivery check stops before your
  branch moves and says why. Only drift the run introduced counts. Code or an
  architecture that cannot be read is returned or stops the work instead of
  passing. Set `architecture-conformance` to `warn` to record drift without
  returning work; a plan that requires the project contract stays on
  `enforce`.
- **Manual only records drift.** Nothing is forced in Manual mode: drift is
  never returned, never stops a merge or delivery, and never goes into the
  chat. It shows as findings and the **DRIFTED** badge on the Web Board.
- **An empty dependency list means no dependency.** An architecture whose
  parts declare no dependencies no longer lets every import pass. Every
  revision must cover the whole project, not only the first.
- **Editing memory never rewrites a record.** It saves a new confirmed record
  that replaces the old one. A tombstone retires a record and needs a reason;
  the record stays in the history.
- **Changing confirmed memory makes the project contract out of date (default
  edition).** When the project has an accepted contract, work waits after a
  confirm, edit or tombstone until the Marshal submits the contract again and
  you accept it.
- **Larger limits.** A memory body may be 16 KiB, up from 4 KiB. Confirmed
  memory shares a budget of 256 records and 112 KiB; `marshal memory status`
  shows the share in use and warns at 80%.

## Fixed

- Decisions the Marshal saved could never become binding. You can now
  confirm them.
- Memory text an agent wrote can no longer pose as your confirmed memory in a
  worker brief, a briefing or a provider switch: each entry stays on one line.
- `marshal memory list`, `show`, `candidates` and `recall` print titles on one
  line, without escape sequences.
- An import inside a comment or a string is no longer a use of another part,
  and an import of a Python standard-library module is no longer drift.
- The whole-project architecture check no longer stops at 4,000 files, and a
  changed file with a non-ASCII name is checked.

## Known limits

- **The architecture check reads static imports only.** It reads them from
  source text. A link over HTTP, a queue or a shared database is not seen, so
  VERIFIED does not cover it.
- **Go is read best.** TypeScript, JavaScript, Vue, Svelte and Python are
  read less completely: path aliases, workspace package names and some Python
  package layouts are not resolved and keep the result PARTIAL. Other
  languages, such as Rust, Java, C and C++, get file ownership only: their
  imports are not read.
- **The check is local, not a CI gate.** The accepted architecture lives in
  the project's local Marshal state. In a clone without it the command says
  Marshal is not set up and exits 2. The governed edition has no accepted
  architecture: there the command prints UNCHECKED, and no hand-in, merge or
  delivery is checked against one.
- **Not all confirmed memory binds workers.** Notes, done items and
  architecture records do not. When a worker's brief is too long, binding
  memory is shortened to a list of IDs the worker looks up.

## Security

- **The terminal check on memory commands is a mitigation, not a security
  boundary.** `marshal memory confirm`, `edit`, `promote`, `review-legacy
  --confirm` and a `tombstone` of confirmed memory run only at an interactive
  terminal: they show the whole text and ask you to type part of the ID. This
  stops an agent's tool call or a pipe. It does not stop a determined agent:
  any program running as your OS user, a provider chat included, can open a
  pseudo-terminal and pass, or write the state database directly. The real
  boundary is the OS account.
- **Confirmed memory travels on the command line of Claude Code and Codex
  sessions**, so other local accounts can read it with `ps` while a session
  runs. Keep secrets out of memory you confirm, titles included.
