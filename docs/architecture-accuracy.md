# Static import and file-ownership benchmark

Marshal v0.7.3, commit `3cccd34f0acc400a6dfd37a43b5830cb0134ae5d`, measured on 2026-12-09.
Darwin arm64, Apple M4 Max, 14 cores (10 Performance and 4 Efficiency), 36 GB. go1.26.11 darwin/arm64, Python 3.14.6, Node v26.5.0, TypeScript 5.9.3.

For the live end-to-end trials, see [Scale and accuracy](scale-and-accuracy.md).

## Results

The language column names the primary language. Source counts include all supported extensions for each scored checkout.

| Repository | Language | Source files | Source lines | Parts | Edges (Marshal / reference) | Coverage | Precision | Recall | Exact | Marshal status | Run 1 (s) | Run 2 (s) | Run 1 peak (MiB) |
| --- | --- | ---: | ---: | ---: | --- | --- | --- | --- | --- | --- | ---: | ---: | ---: |
| spf13/cobra | Go | 36 | 16,765 | 2 | 1 / 1 (fewer than 5) | 100.00% (36/36) | 100.00% (1/1) | 100.00% (1/1) | yes | VERIFIED | 0.52 | 0.18 | 34.2 |
| gin-gonic/gin | Go | 99 | 24,556 | 8 | 15 / 15 | 100.00% (99/99) | 100.00% (15/15) | 100.00% (15/15) | yes | VERIFIED | 0.21 | 0.19 | 35.6 |
| prometheus/prometheus | Go | 1,048 | 479,975 | 59 | 231 / 231 | 100.00% (1048/1048) | 100.00% (231/231) | 100.00% (231/231) | yes | PARTIAL | 1.39 | 1.23 | 48.1 |
| pallets/itsdangerous | Python | 15 | 1,712 | 3 | 1 / 1 (fewer than 5) | 100.00% (15/15) | 100.00% (1/1) | 100.00% (1/1) | yes | VERIFIED | 0.16 | 0.17 | 32.1 |
| psf/requests | Python | 37 | 12,032 | 6 | 3 / 3 (fewer than 5) | 100.00% (37/37) | 100.00% (3/3) | 100.00% (3/3) | yes | PARTIAL | 0.19 | 0.18 | 36.5 |
| pallets/flask | Python | 83 | 18,392 | 21 | 20 / 25 | 100.00% (83/83) | 100.00% (20/20) | 80.00% (20/25) | no | PARTIAL | 0.21 | 0.23 | 37.0 |
| django/django | Python | 3,054 | 562,674 | 38 | 256 / 258 | 100.00% (3054/3054) | 99.22% (254/256) | 98.45% (254/258) | no | PARTIAL | 2.76 | 2.75 | 92.7 |
| pandas-dev/pandas | Python | 1,555 | 767,978 | 60 | 234 / 236 | 100.00% (1555/1555) | 100.00% (234/234) | 99.15% (234/236) | no | PARTIAL | 1.23 | 1.22 | 98.4 |
| colinhacks/zod | JS/TS | 526 | 104,992 | 53 | 84 / 84 | 100.00% (526/526) | 100.00% (84/84) | 100.00% (84/84) | yes | PARTIAL | 0.75 | 0.75 | 36.9 |
| expressjs/express | JS/TS | 142 | 22,046 | 38 | 55 / 55 | 100.00% (142/142) | 100.00% (55/55) | 100.00% (55/55) | yes | PARTIAL | 0.24 | 0.25 | 34.5 |
| vitejs/vite | JS/TS | 1,713 | 117,690 | 68 | 105 / 108 | 100.00% (1713/1713) | 100.00% (105/105) | 97.22% (105/108) | no | PARTIAL | 1.78 | 1.51 | 45.5 |
| microsoft/TypeScript | JS/TS | 32,798 | 3,062,957 | 67 | 25 / 22 | 100.00% (32798/32798) | 88.00% (22/25) | 100.00% (22/22) | no | PARTIAL | 38.68 | 39.89 | 175.0 |
| sharkdp/fd | Rust | 25 | 9,543 | 6 | — | 100.00% (25/25) | — | — | — | PARTIAL | 0.21 | 0.17 | 32.6 |
| kubernetes/kubernetes | Go | 18,392 | 5,717,913 | 38 | 219 / 219 | 76.06% (13989/18392) | 100.00% (219/219) | 100.00% (219/219) | no | PARTIAL | 28.35 | 26.66 | 176.9 |

### Aggregates

| Group | Created / pinned | Graphs scored | Exact / scored | Exact / pinned | Median coverage | Median precision | Median recall | Median run 1 (s) | Median run 1 peak (MiB) |
| --- | ---: | ---: | ---: | ---: | --- | --- | --- | ---: | ---: |
| Go | 4/4 | 4 | 3/4 | 3/4 | 100.00% (4) | 100.00% (4) | 100.00% (4) | 0.96 | 41.9 |
| JS/TS | 4/4 | 4 | 2/4 | 2/4 | 100.00% (4) | 100.00% (4) | 100.00% (4) | 1.27 | 41.2 |
| Overall | 14/14 | 13 | 7/13 | 7/14 | 100.00% (14) | 100.00% (13) | 100.00% (13) | 0.64 | 36.9 |
| Overall (dependency scored) | 13/13 | 13 | 7/13 | 7/13 | 100.00% (13) | 100.00% (13) | 100.00% (13) | 0.75 | 37.0 |
| Python | 5/5 | 5 | 2/5 | 2/5 | 100.00% (5) | 100.00% (5) | 99.15% (5) | 0.21 | 37.0 |
| Rust | 1/1 | 0 | — | 0/1 | 100.00% (1) | — (0) | — (0) | 0.21 | 32.6 |

Pooled across the 13 dependency-scored repositories, precision was 99.60% (1244/1249) and recall was 98.89% (1244/1258). Among the 10 repositories with at least 5 edges in each graph, 4 were exact. Median precision was 100.00% and median recall was 100.00% in that subset.

## Pinned revisions

| Repository | Commit | Regular tracked files | Tracked text lines |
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

| Repository | Unowned | Ties | Parts | Largest part files / assigned | Coalesced directory groups | Cross-part / cross-directory import sites | Reads refused by size | Unresolved sites / resolved by reference | Other unknowns | Identical runs |
| --- | ---: | ---: | ---: | --- | ---: | --- | ---: | --- | --- | --- |
| spf13/cobra | 0 | 0 | 2 | 25/36 | 0 | 11/11 | 0 | 0 / 0 | — | yes |
| gin-gonic/gin | 0 | 0 | 8 | 40/99 | 0 | 31/31 | 0 | 0 / 0 | — | yes |
| prometheus/prometheus | 0 | 0 | 59 | 176/1048 | 117 | 1946/2378 | 0 | 4 / 0 | 2 (unparsed) | yes |
| pallets/itsdangerous | 0 | 0 | 3 | 8/15 | 0 | 23/23 | 0 | 0 / 0 | — | yes |
| psf/requests | 0 | 0 | 6 | 19/37 | 0 | 29/29 | 0 | 3 / 0 | — | yes |
| pallets/flask | 0 | 0 | 21 | 23/83 | 0 | 137/137 | 0 | 31 / 29 | — | yes |
| django/django | 0 | 0 | 38 | 2026/3054 | 653 | 7116/7983 | 0 | 595 / 1 | 1 (unparsed) | yes |
| pandas-dev/pandas | 0 | 0 | 60 | 1145/1586 | 125 | 4969/6016 | 0 | 317 / 15 | 31 (no_adapter) | yes |
| colinhacks/zod | 0 | 0 | 53 | 91/526 | 0 | 665/665 | 0 | 39 / 0 | 2 (unparsed) | yes |
| expressjs/express | 0 | 0 | 38 | 71/142 | 0 | 142/142 | 0 | 3 / 0 | — | yes |
| vitejs/vite | 0 | 0 | 68 | 1165/1742 | 660 | 895/1174 | 0 | 426 / 85 | — | yes |
| microsoft/TypeScript | 0 | 0 | 67 | 7277/32798 | 560 | 573/15462 | 0 | 13054 / 6 | 52 (unparsed), 38 (unresolved_import) | yes |
| sharkdp/fd | 0 | 0 | 6 | 14/25 | 0 | 0/0 | 0 | 0 / — | 25 (no_adapter) | yes |
| kubernetes/kubernetes | 4403 | 0 | 38 | 8092/13992 | 3276 | 27995/60976 | 0 | 1 / 0 | 3 (no_adapter) | yes |

Marshal includes group counts in the creation output. It has no explicit field for truncation.
pandas-dev/pandas has 31 source files with no import adapter.
sharkdp/fd has 25 source files with no import adapter.
kubernetes/kubernetes has 4,403 unowned files under a Go vendor tree (vendor/modules.txt).
kubernetes/kubernetes has 3 source files with no import adapter.

## File and import diagnostics

| Repository | In-scope coverage | Import-target recall | Reference sites with an unowned endpoint |
| --- | --- | --- | ---: |
| spf13/cobra | 100.00% (36/36) | 100.00% (12/12) | 0 |
| gin-gonic/gin | 100.00% (99/99) | 100.00% (31/31) | 0 |
| prometheus/prometheus | 100.00% (1048/1048) | 97.93% (2558/2612) | 0 |
| pallets/itsdangerous | 100.00% (15/15) | 100.00% (73/73) | 0 |
| psf/requests | 100.00% (37/37) | 97.50% (117/120) | 0 |
| pallets/flask | 100.00% (83/83) | 90.32% (280/310) | 0 |
| django/django | 100.00% (3054/3054) | 89.89% (9431/10492) | 0 |
| pandas-dev/pandas | 100.00% (1555/1555) | 96.96% (6721/6932) | 0 |
| colinhacks/zod | 100.00% (526/526) | 98.57% (966/980) | 0 |
| expressjs/express | 100.00% (142/142) | 100.00% (160/160) | 0 |
| vitejs/vite | 100.00% (1707/1707) | 85.52% (1973/2307) | 0 |
| microsoft/TypeScript | 100.00% (32798/32798) | 98.20% (15434/15717) | 0 |
| sharkdp/fd | 100.00% (25/25) | — | — |
| kubernetes/kubernetes | 100.00% (13989/13989) | 100.00% (61032/61032) | 0 |

Import-target recall matches the source file, line and target file or Go package directory before part-level grouping. Marshal status comes from its own checks. Exact is the benchmark verdict, so it can occur alongside a PARTIAL status.

### Python package initializer check

Adding implicit parent initializers for resolvable absolute dotted Python imports changes the following results.

| Repository | Precision with initializers | Recall with initializers |
| --- | --- | --- |
| django/django | 99.22% (254/256) | 90.07% (254/282) |
| pandas-dev/pandas | 100.00% (234/234) | 91.41% (234/256) |

## Drift trials

| Repository | Candidate pairs | Baseline | Detected | False alarms | Status |
| --- | ---: | --- | --- | --- | --- |
| spf13/cobra | 0 | VERIFIED | — (0/0) | 0.00% (0/5) | fewer eligible import pairs |
| gin-gonic/gin | 5 | VERIFIED | 100.00% (5/5) | 0.00% (0/5) | ok |
| prometheus/prometheus | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| pallets/itsdangerous | 5 | VERIFIED | 100.00% (5/5) | 0.00% (0/5) | ok |
| psf/requests | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| pallets/flask | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| django/django | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| pandas-dev/pandas | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| colinhacks/zod | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| expressjs/express | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| vitejs/vite | 5 | PARTIAL | 100.00% (5/5) | 0.00% (0/5) | ok |
| microsoft/TypeScript | — | — | — | — | not selected (requires a reference graph and at most 3,500 source files) |
| sharkdp/fd | — | — | — | — | not selected (requires a reference graph and at most 3,500 source files) |
| kubernetes/kubernetes | — | — | — | — | not selected (requires a reference graph and at most 3,500 source files) |

Marshal detected 100.00% (50/50) of the synthetic added imports. Trailing comment edits produced 0.00% (0/55) false alarms. These counts apply to the selected mutations and checkout sizes listed above.

## Error classes

Counts show distinct part-edges per class. One edge can have sites in multiple classes.

| Disagreement | Class | Part-edges |
| --- | --- | ---: |
| Marshal-only | reference has no matching import site | 5 |
| Reference-only | Marshal left import unresolved | 11 |
| Reference-only | target or part attribution differs | 3 |

A difference can reflect the chosen build or reference model. The Go parser fallback considers source from multiple build variants without checking which variants can coexist. The TypeScript reference resolves tracked declarations and source; generated package exports and repository-specific test tooling can change the runtime target. The Python reference scores repository-local modules under the documented search paths. Crossing into a module initializer can count as a separate edge from the imported submodule.

- **pallets/flask**. Marshal left five edges unresolved. The reference resolves the examples' Flask distribution imports to the checkout copy, so those five scores depend on the reference's search paths.
- **django/django**. Marshal missed three explicitly named package initializer edges and one edge from a script that changes the import path. The reference missed two script edges that resolve with the workflow's configured Python path.
- **pandas-dev/pandas**. Existing subpackages behind a lazy package attribute remain unresolved.
- **vitejs/vite**. Three dependencies with explicit local links remain unresolved.
- **microsoft/TypeScript**. Three extra edges use source exports under a custom condition absent from the reference compiler configuration. Two of the imports are in tests that enable the condition at runtime.

Reference diagnostics by repository and count

- gin-gonic/gin, 1 × go list included explicitly imported packages outside ./....
- prometheus/prometheus, 1 × go/parser fallback (no packages).
- django/django, 1 × Python AST parse failed.
- vitejs/vite, 1 × ambiguous workspace package name.
- vitejs/vite, 1 × tsconfig error 5024.
- vitejs/vite, 1 × tsconfig error 5083.
- microsoft/TypeScript, 2 × TypeScript parser threw Error.
- microsoft/TypeScript, 2 × go/parser fallback (newer toolchain required).
- kubernetes/kubernetes, 33 × go/parser fallback (newer toolchain required).

### Go toolchain check

The Go reference ran again for Kubernetes and TypeScript with Go 1.27.0, Linux/amd64, cgo disabled and network module fetching disabled. The same modules fell back to the parser because their packages still failed to load.

| Repository | Modules using the parser fallback | Precision | Recall |
| --- | ---: | --- | --- |
| microsoft/TypeScript | 2/2 | 88.00% (22/25) | 100.00% (22/22) |
| kubernetes/kubernetes | 33/40 | 100.00% (219/219) | 100.00% (219/219) |

## First-pass manual spot check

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

The reference parsers use independent code. They were corrected after looking at disagreements in this corpus. Shared omissions could survive that process. These measurements have no held-out validation.

## Review of the published disagreements

The review inspected all 19 distinct part-edge disagreements. 9 were Marshal misses and 10 depended on the build or import context. The benchmark counts every disagreement.

| Repository | Disagreement | Part-edge | Verdict | Evidence |
| --- | --- | --- | --- | --- |
| pallets/flask | Reference-only | examples-celery-src → src-flask | Build context | `examples/celery/src/task_app/__init__.py:3` imports Flask, which `examples/celery/pyproject.toml:7` declares as a distribution dependency. |
| pallets/flask | Reference-only | examples-javascript-js_example → src-flask | Build context | `examples/javascript/js_example/__init__.py:1` imports Flask, which `examples/javascript/pyproject.toml:9` declares as a distribution dependency. |
| pallets/flask | Reference-only | examples-javascript-tests → src-flask | Build context | `examples/javascript/tests/test_js_example.py:2` imports the distribution declared in `examples/javascript/pyproject.toml:9`. |
| pallets/flask | Reference-only | examples-tutorial-flaskr → src-flask | Build context | `examples/tutorial/flaskr/__init__.py:3` imports Flask, which `examples/tutorial/pyproject.toml:10` declares as a distribution dependency. |
| pallets/flask | Reference-only | examples-tutorial-tests → src-flask | Build context | `examples/tutorial/tests/test_auth.py:2` imports the distribution declared in `examples/tutorial/pyproject.toml:10`. |
| django/django | Marshal-only | scripts-pr_limit → scripts | Build context | `scripts/pr_limit/check_pr.py:25` reaches `scripts/github.py` with the `PYTHONPATH` set in `.github/workflows/check_pr_limit.yml:39`. |
| django/django | Marshal-only | scripts-pr_quality → scripts | Build context | `scripts/pr_quality/check_pr.py:34` reaches `scripts/github.py` with the `PYTHONPATH` set in `.github/workflows/check_pr_quality.yml:51`. |
| django/django | Reference-only | django-forms → django-db | Marshal | `django/forms/models.py:55` names `django.db`, whose initializer loads before the imported submodule. |
| django/django | Reference-only | django-templatetags → django | Marshal | `django/templatetags/static.py:3` loads `django/__init__.py` as well as the template package. |
| django/django | Reference-only | django-views → django-db | Marshal | `django/views/generic/dates.py:6` and `django/views/generic/detail.py:2` name the package with the initializer `django/db/__init__.py`. |
| django/django | Reference-only | scripts → tests | Marshal | `scripts/check_migrations.py:7` adds the tests directory before importing its `runtests.py` on line 9. |
| pandas-dev/pandas | Reference-only | pandas-core → pandas-io-json | Marshal | `pandas/core/generic.py:2684` imports the JSON subpackage. It has a tracked initializer and is available through `pandas/io/__init__.py`. |
| pandas-dev/pandas | Reference-only | pandas-core → pandas-io-sql | Marshal | `pandas/core/generic.py:3200` imports the SQL subpackage. It has a tracked initializer and is available through `pandas/io/__init__.py`. |
| vitejs/vite | Reference-only | packages-vite-src-node-__tests__-fixtures → packages-vite-src-node-__tests__-packages | Marshal | `packages/vite/src/node/__tests__/fixtures/runner-import/vite.config.outside-pkg-import.mts:1` imports the parent fixture linked in `packages/vite/src/node/__tests__/package.json:6`. |
| vitejs/vite | Reference-only | packages-vite-src-node-ssr-runtime-__tests__-fixtures → packages-vite-src-node-ssr-runtime-__tests__-fixtures-cjs-external | Marshal | `packages/vite/src/node/ssr/runtime/__tests__/fixtures/cjs-external-existing.js:1` imports the CJS fixture linked in `packages/vite/src/node/ssr/runtime/__tests__/package.json:9`. |
| vitejs/vite | Reference-only | packages-vite-src-node-ssr-runtime-__tests__-fixtures → packages-vite-src-node-ssr-runtime-__tests__-fixtures-esm-external | Marshal | `packages/vite/src/node/ssr/runtime/__tests__/fixtures/esm-external-existing.js:1` imports the ESM fixture linked in `packages/vite/src/node/ssr/runtime/__tests__/package.json:10`. |
| microsoft/TypeScript | Marshal-only | packages-typescript-scripts → packages-typescript-src | Build context | `packages/typescript/scripts/checkPublicApi.test.ts:1` imports the filesystem entry point. The export at `packages/typescript/package.json:66` selects tracked source under the custom condition and built output by default. |
| microsoft/TypeScript | Marshal-only | packages-typescript-test → packages-typescript-wasip1-wasm | Build context | `packages/typescript/test/browser/smoke.test.ts:1` imports the WASM workspace package. Its manifest selects tracked source under the custom condition used by the test command in `packages/typescript/package.json`. |
| microsoft/TypeScript | Marshal-only | packages-vscode-typescript → packages-typescript-src | Build context | `packages/vscode-typescript/src/extension.ts:1` imports the VS Code entry point. The export at `packages/typescript/package.json:46` selects tracked source under the custom condition and built output by default. |

## What the benchmark measures

The benchmark runs the default edition of `marshal --json architecture create`
on pinned public repositories. It compares the emitted file assignments and
directed dependencies with reference graphs built independently. Creation runs
without a model. The benchmark measures static import resolution and ownership
under the emitted partition. Planner-written descriptions, planner-chosen
groups, partition cohesion and readability, algorithms, and runtime behavior
are outside its scope. Part-edge scores cannot show errors inside a part or
extra or missing import sites on an edge already present in both graphs.
Vue, Svelte, C, C++, and Cython files, imports through reflection or
configuration strings, and runtime links between processes are outside
the reference. The Rust row measures ownership without a dependency verdict.

The corpus contains pinned public Go, Python, and JavaScript/TypeScript projects
of different sizes, plus one Rust project to show ownership for an unsupported
import language. The manifest defines the measured set. Django and Requests
overlap projects used in Marshal development tests. The corpus has no independent
holdout or random sampling scheme. The separate reference parsers were corrected
after inspecting first-pass disagreements on this corpus. That process can miss
errors shared by the reference and Marshal.

Each checkout is shallow and uses the listed commit on a local branch. The harness uses
Marshal's project initializer with knowledge indexing deferred. It commits only
the three Marshal setup YAML files in the scratch clone. The reference inventory
comes from the original pinned Git tree. All regular tracked Go, Python,
JavaScript and TypeScript source files are counted on supported rows regardless
of their primary language label, including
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
  without build selection, workspace replacements, or the explicit
  `testdata` lookup. The Go reference excludes vendored Go imports. Successful
  listings represent only the Linux/amd64, cgo-disabled build with default tags.
  The per-module method and reason are recorded.
  Module fallbacks do not execute project code.
- **Python**. The standard `ast` parser reads static `import` and `from`
  statements and literal absolute calls to an imported `importlib.import_module`.
  It indexes packages below each nearest `pyproject.toml` and the root,
  using declared setuptools and pytest paths followed by `src`, the project
  directory and `tests`. It recognizes simple literal `sys.path` edits rooted
  at the file, resolves relative names from the importing package, and includes
  explicitly named bases and submodules. It omits implicit package initializers,
  computed imports and installed modules. A separate comparison adds tracked
  ancestor package initializers when an absolute dotted name resolves. It
  does not simulate Python's runtime import state.
- **JavaScript and TypeScript**. The TypeScript 5.9.3 parser and compiler module
  resolver read imports, re-exports, import types, literal dynamic imports and
  literal `require` calls. The resolver uses the nearest `tsconfig.json` or
  `jsconfig.json` and their tracked extensions. It makes packages declared by
  npm or pnpm workspaces available through a virtual `node_modules`, including
  their tracked package manifests. It does not install project dependencies or
  run project code. There is no project-specific bundler or runtime configuration
  beyond what this resolver reads. Missing workspace outputs and unconfigured
  runtime export conditions remain outside reference resolution. For example,
  Marshal reports 35 unresolved workspace-entry sites in Zod where the build
  output is absent. The Vite checkout contains 26 Vue files and 7 Svelte files
  outside the benchmark's source extensions.

## Scoring

- **Coverage** = source files with one owner / reference source files. A file
  matches an exact path, a direct-files selector, or an enclosing directory,
  in that order. The closest enclosing directory wins. A tie at the winning
  specificity counts as multiple owners. A file with no match is unowned.
  In-scope coverage repeats the calculation after removing paths Marshal
  explicitly excludes. For Kubernetes, the main denominator includes 4,403
  unowned files under the Go vendor tree. Its grouping totals include 3 C
  files outside the benchmark inventory, giving 13,992 assigned files for
  grouping and 13,989 assigned files for coverage.
- **Dependency lift**. For each reference import, pair every owning source part
  with every owning target part. Remove same-part edges and deduplicate pairs.
  An import without an owner at either endpoint produces no part-edge.
- **Precision** = edges in both graphs / edges declared by Marshal. **Recall**
  = edges in both graphs / lifted reference edges. A false positive is a
  Marshal-only edge and a false negative is a reference-only edge. Each
  repository JSON lists these edges, the available import sites and the observed
  cause categories. An empty denominator leaves the score undefined. Pooled
  scores sum the matching edges and denominators across repositories. Each
  repository contributes equally to a median. The report gives a separate
  result for repositories with at least five edges in each graph.
- **Exact** requires 100% coverage, precision and recall. An unsupported or failed
  graph has no exact verdict. Empty graphs cannot earn an exact verdict.
  Coarse grouping can hide dependencies inside a part. The report includes
  part counts, the largest part's file share and how many diagnostic import
  sites across directories also cross parts.
- **Import-target recall** counts distinct tuples of source file, line and
  target file or Go package directory matched by Marshal's extraction, before
  grouping. The reference-site count with an unowned endpoint shows how many
  import sites lack an owner on at least one end.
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
  cache. There is no filesystem warm-up before run 1. The report shows both
  elapsed times, with cost medians based on run 1. Separate medians describe
  the repositories with dependency scores.
- **Drift**. Repositories with a reference graph and at most 3,500 source files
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
  and completed trials are reported separately. These are synthetic tests of
  resolvable mutations and trailing comment edits. The results cover those
  changes under the stated size limit.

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
The scratch directory also holds `disagreements.json` when any part-edges disagree.

For the Go toolchain check, rerun `tools/archbench/gotruth` on the same pinned
regular-file inventories with the Go 1.27.0 binary first on PATH,
`GOTOOLCHAIN=local` and `GOPROXY=off`. Keep Linux/amd64 and cgo disabled.
Replace only the Go sites and package metadata in the saved references
and score them against the original CLI outputs.
