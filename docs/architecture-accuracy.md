# Architecture accuracy benchmark

Marshal v0.7.3, commit `3cccd34f0acc400a6dfd37a43b5830cb0134ae5d`, measured on 2026-12-09.
Darwin arm64, Apple M4 Max, 14 cores (10 Performance and 4 Efficiency), 36 GB. go1.26.11 darwin/arm64, Python 3.14.6, Node v26.5.0, TypeScript 5.9.3.

## Results

| Repository | Language | Source files | Source lines | Coverage | Precision | Recall | Exact | Seconds | Peak MiB |
| --- | --- | ---: | ---: | --- | --- | --- | --- | ---: | ---: |
| spf13/cobra | Go | 36 | 16,765 | 100.00% (36/36) | 100.00% (1/1) | 100.00% (1/1) | yes | 0.52 | 34.2 |
| gin-gonic/gin | Go | 99 | 24,556 | 100.00% (99/99) | 100.00% (15/15) | 100.00% (15/15) | yes | 0.21 | 35.6 |
| prometheus/prometheus | Go | 1,048 | 479,975 | 100.00% (1048/1048) | 100.00% (231/231) | 100.00% (231/231) | yes | 1.39 | 48.1 |
| pallets/itsdangerous | Python | 15 | 1,712 | 100.00% (15/15) | 100.00% (1/1) | 100.00% (1/1) | yes | 0.16 | 32.1 |
| psf/requests | Python | 37 | 12,032 | 100.00% (37/37) | 100.00% (3/3) | 100.00% (3/3) | yes | 0.19 | 36.5 |
| pallets/flask | Python | 83 | 18,392 | 100.00% (83/83) | 100.00% (20/20) | 80.00% (20/25) | no | 0.21 | 37.0 |
| django/django | Python | 3,054 | 562,674 | 100.00% (3054/3054) | 99.22% (254/256) | 98.45% (254/258) | no | 2.76 | 92.7 |
| pandas-dev/pandas | Python | 1,555 | 767,978 | 100.00% (1555/1555) | 100.00% (234/234) | 99.15% (234/236) | no | 1.23 | 98.4 |
| colinhacks/zod | JS/TS | 526 | 104,992 | 100.00% (526/526) | 100.00% (84/84) | 100.00% (84/84) | yes | 0.75 | 36.9 |
| expressjs/express | JS/TS | 142 | 22,046 | 100.00% (142/142) | 100.00% (55/55) | 100.00% (55/55) | yes | 0.24 | 34.5 |
| vitejs/vite | JS/TS | 1,713 | 117,690 | 100.00% (1713/1713) | 100.00% (105/105) | 97.22% (105/108) | no | 1.78 | 45.5 |
| microsoft/TypeScript | JS/TS | 32,798 | 3,062,957 | 100.00% (32798/32798) | 88.00% (22/25) | 100.00% (22/22) | no | 38.68 | 175.0 |
| sharkdp/fd | Rust | 25 | 9,543 | 100.00% (25/25) | — | — | — | 0.21 | 32.6 |
| kubernetes/kubernetes | Go | 18,392 | 5,717,913 | 76.06% (13989/18392) | 100.00% (219/219) | 100.00% (219/219) | no | 28.35 | 176.9 |

### Aggregates

| Group | Created / pinned | Graphs scored | Exact / pinned | Median coverage | Median precision | Median recall | Median seconds | Median peak MiB |
| --- | ---: | ---: | ---: | --- | --- | --- | --- | --- |
| Go | 4/4 | 4 | 3/4 | 100.00% (4) | 100.00% (4) | 100.00% (4) | 0.96 | 41.9 |
| JS/TS | 4/4 | 4 | 2/4 | 100.00% (4) | 100.00% (4) | 100.00% (4) | 1.27 | 41.2 |
| Overall | 14/14 | 13 | 7/14 | 100.00% (14) | 100.00% (13) | 100.00% (13) | 0.64 | 36.9 |
| Python | 5/5 | 5 | 2/5 | 100.00% (5) | 100.00% (5) | 99.15% (5) | 0.21 | 37.0 |
| Rust | 1/1 | 0 | 0/1 | 100.00% (1) | — (0) | — (0) | 0.21 | 32.6 |

## Pinned revisions

| Repository | Commit | Tracked files | Tracked text lines |
| --- | --- | ---: | ---: |
| spf13/cobra | `adbc8813901bba65827259daa8e22ff94ec1f30e` | 66 | 19922 |
| gin-gonic/gin | `eb4d4b52e5a0cf794e915ac2a62f0b0e3c631fa8` | 130 | 29512 |
| prometheus/prometheus | `646552db48a98789cc54f85709b3fa9aebbf1631` | 1782 | 645716 |
| pallets/itsdangerous | `672971d66a2ef9f85151e53283113f33d642dabd` | 50 | 4385 |
| psf/requests | `76dfda3dbbe33933fa68700320ad889a3b97aa6a` | 128 | 19462 |
| pallets/flask | `49943b5a94413a530761350f04e896f76e8d620e` | 236 | 36338 |
| django/django | `772fe0ac781c31cba6827337dcaeb7f08b7473b2` | 7105 | 1124767 |
| pandas-dev/pandas | `bfb9d5d8ff1a817e86a613f05033c9dd4407a8d1` | 2697 | 1101285 |
| colinhacks/zod | `9758cb66f47e82328f80ca59974dad0707f9ed48` | 742 | 142223 |
| expressjs/express | `43fca52d28a422c8be48fd489cbd4f2d6152bab6` | 216 | 27358 |
| vitejs/vite | `f6409546af8c321e4c70bd8dbe2fa5391a529981` | 3027 | 175771 |
| microsoft/TypeScript | `ead0cb347317c6bb635f7d44934bf5526b2cced5` | 69827 | 6724762 |
| sharkdp/fd | `10f33263de173eb636121cc16827d29fbbef27ee` | 61 | 14459 |
| kubernetes/kubernetes | `471bc4539b3d7d4d3d2e550e5048706be691615a` | 32114 | 7598629 |

## Ownership, unresolved imports and grouping

| Repository | Unowned | Ties | Parts | Largest part files / assigned | Coalesced directory groups | Reads refused by size | Unresolved / resolved by reference | Identical runs |
| --- | ---: | ---: | ---: | --- | ---: | ---: | --- | --- |
| spf13/cobra | 0 | 0 | 2 | 25/36 | 0 | 0 | 0 / 0 | yes |
| gin-gonic/gin | 0 | 0 | 8 | 40/99 | 0 | 0 | 0 / 0 | yes |
| prometheus/prometheus | 0 | 0 | 59 | 176/1048 | 117 | 0 | 4 / 0 | yes |
| pallets/itsdangerous | 0 | 0 | 3 | 8/15 | 0 | 0 | 0 / 0 | yes |
| psf/requests | 0 | 0 | 6 | 19/37 | 0 | 0 | 3 / 0 | yes |
| pallets/flask | 0 | 0 | 21 | 23/83 | 0 | 0 | 31 / 29 | yes |
| django/django | 0 | 0 | 38 | 2026/3054 | 653 | 0 | 595 / 1 | yes |
| pandas-dev/pandas | 0 | 0 | 60 | 1145/1586 | 125 | 0 | 317 / 15 | yes |
| colinhacks/zod | 0 | 0 | 53 | 91/526 | 0 | 0 | 39 / 0 | yes |
| expressjs/express | 0 | 0 | 38 | 71/142 | 0 | 0 | 3 / 0 | yes |
| vitejs/vite | 0 | 0 | 68 | 1165/1742 | 660 | 0 | 426 / 85 | yes |
| microsoft/TypeScript | 0 | 0 | 67 | 7277/32798 | 560 | 0 | 13054 / 6 | yes |
| sharkdp/fd | 0 | 0 | 6 | 14/25 | 0 | 0 | 0 / — | yes |
| kubernetes/kubernetes | 4403 | 0 | 38 | 8092/13992 | 3276 | 0 | 1 / 0 | yes |

Marshal includes group counts in the creation output. It has no explicit field for truncation.
pandas-dev/pandas has 31 source files with no import adapter.
sharkdp/fd has 25 source files with no import adapter.
kubernetes/kubernetes has 4,403 unowned files under a Go vendor tree (vendor/modules.txt).
kubernetes/kubernetes has 3 source files with no import adapter.

## Drift trials

| Repository | Candidate pairs | Baseline | Detected | False alarms | Status |
| --- | ---: | --- | --- | --- | --- |
| spf13/cobra | 0 | VERIFIED | — (0/0) | 0.00% (0/5) | fewer eligible import pairs |
| gin-gonic/gin | 5 | VERIFIED | 100.00% (5/5) | 0.00% (0/5) | ok |
| prometheus/prometheus | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| pallets/itsdangerous | 5 | VERIFIED | 100.00% (5/5) | 0.00% (0/5) | ok |
| psf/requests | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| pallets/flask | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| django/django | — | — | — | — | not selected (requires a reference graph and at most 2000 source files) |
| pandas-dev/pandas | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| colinhacks/zod | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| expressjs/express | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| vitejs/vite | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| microsoft/TypeScript | — | — | — | — | not selected (requires a reference graph and at most 2000 source files) |
| sharkdp/fd | — | — | — | — | not selected (requires a reference graph and at most 2000 source files) |
| kubernetes/kubernetes | — | — | — | — | not selected (requires a reference graph and at most 2000 source files) |

All completed trials detected 100.00% (45/45) of the added imports. Comment edits produced 0.00% (0/50) false alarms.

## Error classes

Counts show distinct part-edges per class. One edge can have sites in multiple classes.

| Disagreement | Class | Part-edges |
| --- | --- | ---: |
| Marshal-only | reference has no matching import site | 5 |
| Reference-only | Marshal left import unresolved | 11 |
| Reference-only | target or part attribution differs | 3 |

A difference can reflect the chosen build or reference model. The Go parser fallback considers source from multiple build variants without checking which variants can coexist. The TypeScript reference resolves tracked declarations and source; generated package exports and repository-specific test tooling can change the runtime target. The Python reference scores repository-local modules under the documented search paths. Crossing into a module initializer can count as a separate edge from the imported submodule.

- **pallets/flask**. The example projects depend on Flask as a distribution. The reference points to the checkout copy.
- **django/django**. Named package initializers and a script that changes the import path account for the missing edges. The two extra script edges depend on the path used to launch the scripts.
- **pandas-dev/pandas**. Existing subpackages behind a lazy package attribute remain unresolved.
- **vitejs/vite**. Three dependencies with explicit local links remain unresolved.
- **microsoft/TypeScript**. Three extra edges use source exports under a custom condition absent from the reference compiler configuration. Two of the imports are in tests that enable the condition at runtime.

Reference diagnostics by repository and count

- gin-gonic/gin, 1 × go list included explicitly imported packages outside ./....
- prometheus/prometheus, 1 × go/parser fallback (no packages).
- django/django, 1 × Python AST parse failed.
- vitejs/vite, 1 × .
- vitejs/vite, 1 × tsconfig error 5024.
- vitejs/vite, 1 × tsconfig error 5083.
- microsoft/TypeScript, 2 × TypeScript parser threw Error.
- microsoft/TypeScript, 2 × go/parser fallback (newer toolchain required).
- kubernetes/kubernetes, 33 × go/parser fallback (newer toolchain required).

## Manual spot check

No large repository had ten edges of each kind. Seed 713 selected ten from each first-pass disagreement class across the corpus.
3 Build context, 7 Marshal, 10 Reference.

| Repository | Disagreement | Part-edge | Verdict | Evidence |
| --- | --- | --- | --- | --- |
| expressjs/express | Marshal-only | examples-vhost → root | Reference | `examples/vhost/index.js:7` loads the repository entry point at `index.js:11`. The compiler host lost the directory path. |
| expressjs/express | Marshal-only | examples-params → root | Reference | `examples/params/index.js:8` loads the repository entry point at `index.js:11`. The compiler host lost the directory path. |
| expressjs/express | Marshal-only | examples-static-files → root | Reference | `examples/static-files/index.js:7` loads the repository entry point at `index.js:11`. The compiler host lost the directory path. |
| gin-gonic/gin | Marshal-only | render → testdata | Reference | `render/render_test.go:19` explicitly imports `testdata/protoexample/test.pb.go`. The initial wildcard omitted that package. |
| expressjs/express | Marshal-only | examples-view-constructor → root | Reference | `examples/view-constructor/index.js:7` loads the repository entry point at `index.js:11`. The compiler host lost the directory path. |
| expressjs/express | Marshal-only | examples-content-negotiation → root | Reference | `examples/content-negotiation/index.js:3` loads the repository entry point at `index.js:11`. The compiler host lost the directory path. |
| expressjs/express | Marshal-only | examples-ejs → root | Reference | `examples/ejs/index.js:7` loads the repository entry point at `index.js:11`. The compiler host lost the directory path. |
| gin-gonic/gin | Marshal-only | binding → testdata | Reference | `binding/binding_test.go:21` explicitly imports `testdata/protoexample/test.pb.go`. The initial wildcard omitted that package. |
| expressjs/express | Marshal-only | examples-resource → root | Reference | `examples/resource/index.js:7` loads the repository entry point at `index.js:11`. The compiler host lost the directory path. |
| expressjs/express | Marshal-only | examples-multi-router-controllers → root | Reference | `examples/multi-router/controllers/api_v1.js:3` loads the repository entry point at `index.js:11`. The compiler host lost the directory path. |
| pallets/flask | Reference-only | examples-javascript-js_example → src-flask | Build context | `examples/javascript/js_example/__init__.py:1`. The example declares an installed Flask dependency. The reference chooses the checkout copy. |
| pandas-dev/pandas | Reference-only | pandas-core → pandas-io-sql | Marshal | `pandas/core/generic.py:3200`. The imported subpackage has an initializer at `pandas/io/sql/__init__.py`; Marshal leaves the package attribute unresolved. |
| django/django | Reference-only | django-templatetags → django | Marshal | `django/templatetags/static.py:3`. `from django import template` loads `django/__init__.py` as well as the template package; Marshal emits only the latter. |
| vitejs/vite | Reference-only | packages-vite-src-node-ssr-runtime-__tests__-fixtures → packages-vite-src-node-ssr-runtime-__tests__-fixtures-cjs-external | Marshal | `packages/vite/src/node/ssr/runtime/__tests__/fixtures/cjs-external-existing.js:1`. The enclosing fixture manifest explicitly links the CJS package in `package.json:9`. |
| pallets/flask | Reference-only | examples-tutorial-tests → src-flask | Build context | `examples/tutorial/tests/test_auth.py:2`. The tutorial declares Flask as a distribution dependency at `examples/tutorial/pyproject.toml:10`. |
| django/django | Reference-only | scripts → tests | Marshal | `scripts/check_migrations.py:9`. The script adds the tests directory at line 7 and imports its tracked `runtests.py`. |
| django/django | Reference-only | django-forms → django-db | Marshal | `django/forms/models.py:55`. The import loads `django/db/__init__.py` in addition to `django/db/models/__init__.py`. |
| vitejs/vite | Reference-only | packages-vite-src-node-__tests__-fixtures → packages-vite-src-node-__tests__-packages | Marshal | `packages/vite/src/node/__tests__/fixtures/runner-import/vite.config.outside-pkg-import.mts:1`. The enclosing test manifest explicitly links the parent fixture at `packages/vite/src/node/__tests__/package.json:6`. |
| vitejs/vite | Reference-only | packages-vite-src-node-ssr-runtime-__tests__-fixtures → packages-vite-src-node-ssr-runtime-__tests__-fixtures-esm-external | Marshal | `packages/vite/src/node/ssr/runtime/__tests__/fixtures/esm-external-existing.js:1`. The enclosing fixture manifest explicitly links the ESM package in `package.json:10`. |
| pallets/flask | Reference-only | examples-javascript-tests → src-flask | Build context | `examples/javascript/tests/test_js_example.py:2`. The example declares Flask as a distribution dependency at `examples/javascript/pyproject.toml:9`. |

The first-pass audit found two reference defects. Go now lists explicitly imported packages that the wildcard omits, and the TypeScript host normalizes directory paths before existence checks. The published results use the corrected graphs. Other reference changes added Python project roots and literal imports, and allowed the TypeScript parser to continue past two invalid fixtures.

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
