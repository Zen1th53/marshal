## What the benchmark measures

The benchmark runs the default edition of `marshal --json architecture create`
on pinned public repositories. It compares the emitted file assignments and
directed dependencies with reference graphs built independently. Creation runs
without a model. The benchmark does not score descriptions, planner-chosen
groups, algorithms, execution paths, runtime dependency injection, network
calls, or links between processes. The Rust row measures ownership and shows
what Marshal reports with no import resolver for that language.

The corpus was selected before any Marshal results were examined. Each checkout
is shallow and uses the listed commit on a local branch. The harness uses
Marshal's project initializer with knowledge indexing deferred. It commits only
the three Marshal setup YAML files in the scratch clone. The reference inventory
comes from the original pinned Git tree. All regular tracked Go, Python,
JavaScript and TypeScript source files are counted on supported rows, including
tests, generated files, and vendored source. The Rust row counts regular tracked
Rust files. Symlinks and submodules are excluded. Text lines are physical lines,
including an unterminated final line, in files with no NUL byte.

## Reference graphs

- **Go**. For each module, `go list -json -mod=readonly ./...` identifies
  packages and active source and test files. This uses Linux/amd64, cgo disabled,
  the installed toolchain, and module mode with workspace discovery disabled.
  Explicit imports of in-module packages outside the wildcard, such as a
  package under `testdata`, are listed separately. The Go parser identifies
  import sites in the listed files. A target package
  contributes the owners of its active non-test files. When listing fails, the
  reference parses imports and matches module paths and package directories
  without build selection. The per-module method and reason are recorded.
  Module fallbacks do not execute project code.
- **Python**. The standard `ast` parser reads static `import` and `from`
  statements and literal absolute calls to an imported `importlib.import_module`.
  It indexes packages below each nearest `pyproject.toml` and the root,
  using declared setuptools and pytest paths followed by `src`, the project
  directory and `tests`. It recognizes simple literal `sys.path` edits rooted
  at the file, resolves relative names from the importing package, and includes
  explicitly named bases and submodules. It omits implicit package initializers,
  computed imports and installed modules.
- **JavaScript and TypeScript**. The TypeScript 5.9.3 parser and compiler module
  resolver read imports, re-exports, import types, literal dynamic imports and
  literal `require` calls. The resolver uses the nearest `tsconfig.json` or
  `jsconfig.json` and their tracked extensions. It makes packages declared by
  npm or pnpm workspaces available through a virtual `node_modules`, including
  their tracked package manifests. It does not install project dependencies or
  run project code. There is no project-specific bundler or runtime configuration
  beyond what this resolver reads.

## Scoring

- **Coverage** = source files with one owner / reference source files. A file
  matches an exact path, a direct-files selector, or an enclosing directory,
  in that order. The closest enclosing directory wins. A tie at the winning
  specificity counts as multiple owners. A file with no match is unowned.
- **Dependency lift**. For each reference import, pair every owning source part
  with every owning target part. Remove same-part edges and deduplicate pairs.
  An import without an owner at either endpoint produces no part-edge.
- **Precision** = edges in both graphs / edges declared by Marshal. **Recall**
  = edges in both graphs / lifted reference edges. A false positive is a
  Marshal-only edge and a false negative is a reference-only edge. Each
  repository JSON lists these edges, the available import sites and the observed
  cause categories. A missing denominator is shown as a dash. When both graph
  sets are empty, both scores are 100% by convention.
- **Exact** requires 100% coverage, precision and recall. An unsupported or failed
  graph has no exact verdict. Coarse grouping can hide dependencies inside a part.
  The report includes part counts and the largest part's file share.
- **Unknowns** count import sites with a specifier in Marshal's check report
  using the created grouping. A site is resolved by the reference when its file,
  line and specifier match an internal reference import. Python submodule
  specifiers may add a suffix. The JSON also records the count of distinct
  internal reference import sites. Unknown file-level rules such as
  unread files and unavailable language adapters are counted separately.
- **Truncation** records observed import reads refused by the 16 MiB file limit.
  The 90-part, 48 KiB draft and 15 KiB naming limits coarsen the partition.
  Directory groups coalesced = max(0, distinct in-scope source directories
  minus emitted parts). This measures coarsening against one part per
  directory. It does not apportion which budget caused each merge.
  Unowned files are shown separately with Marshal's scope reason where present.
  The 48-entry folder limit applies to the model's separate source snapshot.
  The command measured here reads the working tree and has no 48-entry folder cap.
- **Determinism** compares the bytes of both JSON outputs, removing known
  top-level timestamp fields if present. The v0.7.3 output contains no such fields.
  A failed second run leaves determinism unmeasured.
- **Cost** is elapsed wall time and peak resident memory of the first CLI
  invocation, using the OS child process resource record. Peak memory covers the
  Marshal process without adding simultaneously running child processes.
  Both runs are limited to 15 minutes and recorded individually. Clone,
  initialization, compiler setup, reference extraction and drift checks are
  outside the timing. Measurements use a local filesystem and a warm build
  cache. Each median is across one value per repository with that measurement.
- **Drift**. Repositories with a reference graph and at most 2,000 source files
  are eligible. A fresh scratch clone registers and accepts the measured
  grouping through Marshal. From seed 713, choose up to five distinct pairs
  absent from both graphs with an eligible source and target. Python candidates
  must resolve from the source file's own roots. This excludes a first-pass
  candidate that used the Flask tutorial's bare package name from another
  project. For each pair,
  make independent commits from the baseline with a new import or a comment
  edit in the same source file. If fewer than five new pairs exist, fill the
  five comment trials with other source files selected using the same seed. A detection is a new
  undeclared-dependency finding for that file and ordered pair. A false alarm
  is any new finding after the comment edit. Rates divide those counts by
  completed import and comment trials, respectively. Existing baseline findings
  are subtracted by exact finding identity. Candidate availability, failures,
  and completed trials are reported separately.

## Reproduce

Use the repository root on macOS or Linux with Git, Go 1.26.11, Python 3.11 or
later, Node.js and npm. Allow network access for the pinned shallow fetches, Go
modules and the pinned TypeScript install. Provide an empty scratch directory
outside the checkout and a writable Go cache.

```sh
export GOCACHE=/path/to/go-cache
go run ./tools/archbench accuracy /path/to/archbench-scratch
```

The command builds Marshal from the v0.7.3 production source, verifies the
production sources against the pinned release, and writes `summary.json`,
`architecture-accuracy.md`, and one `results/<owner>--<repository>/result.json` per row
under the scratch directory. Raw CLI output, the independent graph, and
mutation checks are kept beside the result for each repository.
