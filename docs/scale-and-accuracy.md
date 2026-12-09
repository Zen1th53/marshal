# Scale and accuracy

## Summary

Kubernetes was the largest repository on which a goal was delivered, with 32,119 tracked files. In the v0.7.5 live trial goal 1 was delivered without a restart; in v0.7.4 one of two goals needed a restart. Goal 2 of the v0.7.5 trial has no result, because the trial was stopped when the test machine's disk ran low. Larger repositories were not tried. In v0.7.5 Django delivered both goals, and quitting and restarting twice while an architecture revision waited for Accept offered the same revision again with the confirmed requirements kept. In v0.7.4 a restart lost them.

The live trials measured one run per version per repository, using fresh shallow clones, the same class of Apple-silicon laptop running macOS, and Claude Code as the planner.

## Architecture accuracy (v0.7.3)

Marshal v0.7.3 (commit `3cccd34f`) was measured on 9 December 2026. The benchmark compared deterministic architecture creation with an independent reference on 14 pinned public repositories. It was not re-measured because the import resolvers did not change in v0.7.4.

The repository names link to the pinned commits. The language column gives the primary
language. The inventory includes all supported source extensions in each scored checkout.
Time is the wall time of the first architecture creation command in each checkout.

| Repository and pinned commit | Language | Source files | Parts | Edges (Marshal / reference) | Coverage | Precision | Recall | Exact | Marshal status | Run 1 (s) |
| --- | --- | ---: | ---: | --- | --- | --- | --- | --- | --- | ---: |
| [spf13/cobra](https://github.com/spf13/cobra/tree/adbc8813901bba65827259daa8e22ff94ec1f30e) | Go | 36 | 2 | 1 / 1 (fewer than 5) | 100.00% (36/36) | 100.00% (1/1) | 100.00% (1/1) | yes | VERIFIED | 0.52 |
| [gin-gonic/gin](https://github.com/gin-gonic/gin/tree/eb4d4b52e5a0cf794e915ac2a62f0b0e3c631fa8) | Go | 99 | 8 | 15 / 15 | 100.00% (99/99) | 100.00% (15/15) | 100.00% (15/15) | yes | VERIFIED | 0.21 |
| [prometheus/prometheus](https://github.com/prometheus/prometheus/tree/646552db48a98789cc54f85709b3fa9aebbf1631) | Go | 1,048 | 59 | 231 / 231 | 100.00% (1048/1048) | 100.00% (231/231) | 100.00% (231/231) | yes | PARTIAL | 1.39 |
| [pallets/itsdangerous](https://github.com/pallets/itsdangerous/tree/672971d66a2ef9f85151e53283113f33d642dabd) | Python | 15 | 3 | 1 / 1 (fewer than 5) | 100.00% (15/15) | 100.00% (1/1) | 100.00% (1/1) | yes | VERIFIED | 0.16 |
| [psf/requests](https://github.com/psf/requests/tree/76dfda3dbbe33933fa68700320ad889a3b97aa6a) | Python | 37 | 6 | 3 / 3 (fewer than 5) | 100.00% (37/37) | 100.00% (3/3) | 100.00% (3/3) | yes | PARTIAL | 0.19 |
| [pallets/flask](https://github.com/pallets/flask/tree/49943b5a94413a530761350f04e896f76e8d620e) | Python | 83 | 21 | 20 / 25 | 100.00% (83/83) | 100.00% (20/20) | 80.00% (20/25) | no | PARTIAL | 0.21 |
| [django/django](https://github.com/django/django/tree/772fe0ac781c31cba6827337dcaeb7f08b7473b2) | Python | 3,054 | 38 | 256 / 258 | 100.00% (3054/3054) | 99.22% (254/256) | 98.45% (254/258) | no | PARTIAL | 2.76 |
| [pandas-dev/pandas](https://github.com/pandas-dev/pandas/tree/bfb9d5d8ff1a817e86a613f05033c9dd4407a8d1) | Python | 1,555 | 60 | 234 / 236 | 100.00% (1555/1555) | 100.00% (234/234) | 99.15% (234/236) | no | PARTIAL | 1.23 |
| [colinhacks/zod](https://github.com/colinhacks/zod/tree/9758cb66f47e82328f80ca59974dad0707f9ed48) | JS/TS | 526 | 53 | 84 / 84 | 100.00% (526/526) | 100.00% (84/84) | 100.00% (84/84) | yes | PARTIAL | 0.75 |
| [expressjs/express](https://github.com/expressjs/express/tree/43fca52d28a422c8be48fd489cbd4f2d6152bab6) | JS/TS | 142 | 38 | 55 / 55 | 100.00% (142/142) | 100.00% (55/55) | 100.00% (55/55) | yes | PARTIAL | 0.24 |
| [vitejs/vite](https://github.com/vitejs/vite/tree/f6409546af8c321e4c70bd8dbe2fa5391a529981) | JS/TS | 1,713 | 68 | 105 / 108 | 100.00% (1713/1713) | 100.00% (105/105) | 97.22% (105/108) | no | PARTIAL | 1.78 |
| [microsoft/TypeScript](https://github.com/microsoft/TypeScript/tree/ead0cb347317c6bb635f7d44934bf5526b2cced5) | JS/TS | 32,798 | 67 | 25 / 22 | 100.00% (32798/32798) | 88.00% (22/25) | 100.00% (22/22) | no | PARTIAL | 38.68 |
| [sharkdp/fd](https://github.com/sharkdp/fd/tree/10f33263de173eb636121cc16827d29fbbef27ee) | Rust | 25 | 6 | — | 100.00% (25/25) | — | — | — | PARTIAL | 0.21 |
| [kubernetes/kubernetes](https://github.com/kubernetes/kubernetes/tree/471bc4539b3d7d4d3d2e550e5048706be691615a) | Go | 18,392 | 38 | 219 / 219 | 76.06% (13989/18392) | 100.00% (219/219) | 100.00% (219/219) | no | PARTIAL | 28.35 |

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

Architecture was exact on 7 of the 13 repositories with dependency scores, out of 14 pinned repositories.
The Rust repository had coverage measured and no dependency verdict.
All 14 repositories produced byte-identical architecture JSON across two runs each.
Marshal reported PARTIAL in 11 of 14 repositories, including 4 of the 7 exact rows.
PARTIAL reflects Marshal's own checks, including unresolved imports. Exact reflects
agreement with the reference at the part level.

- **Coverage** is the share of reference source files assigned to exactly one part.
- **Precision** is the share of Marshal's directed connections between parts that also appear in the reference.
- **Recall** is the share of the reference's directed connections between parts that also appear in Marshal's draft.

Exact requires 100% on all three metrics. Precision and recall count distinct directed
connections between parts, so imports within a part and imports involving an unassigned file
do not produce reference connections. If either graph has zero connections, its
dependency score is undefined and the result cannot be exact. The separate import-target
recall in the method page checks source locations and targets before grouping.

- **Flask**. The reference resolves the examples' installed Flask dependency to the checkout, leaving five reference-only connections.
- **Django**. Explicit package initializers and a script that modifies the import path account for four missing connections. The two Marshal-only script connections resolve under the Python path set by the workflows.
- **pandas**. Two connections to subpackages behind a lazy package attribute were unresolved by Marshal.
- **Vite**. Marshal left three explicitly linked local fixture dependencies unresolved.
- **TypeScript**. Marshal included three connections under a custom export condition absent from the reference compiler configuration. Two of the imports are in tests that enable that condition at runtime.
- **Kubernetes**. Marshal left 4,403 of 18,392 benchmark source files unassigned, all in a Go vendor tree. Among the in-scope benchmark source files, coverage was
  13,989 of 13,989 files. The Go reference excludes vendored imports, and 33 of
  40 Kubernetes Go modules fell back to parsing without build selection.
- **fd**. Marshal has no Rust import resolver, so the benchmark gives this repository no exact verdict.

The benchmark excludes planner-written descriptions, planner-chosen groupings, partition
quality, and map readability. It has no held-out corpus. The reference was corrected
after inspecting first-pass disagreements, and the published scores count all 19
remaining disagreements. The reference does not cover unbuilt workspace targets, Vue
or Svelte files, dynamic runtime links, or Go builds beyond the stated settings.

Counting implicit parent package initializers in absolute Python imports lowered Django's
recall from 254/258 to 254/282 connections and pandas' from 234/236 to 234/256 connections.
Running the Go reference with Go 1.27.0 and module fetching disabled left the TypeScript
and Kubernetes scores and fallback counts the same.

See the [static import and file-ownership benchmark](architecture-accuracy.md) for the
reference method, per-repository diagnostics, both creation timings, drift trials,
the disagreement review, and reproduction details.

### By language

Pooled over each language's repositories:

| Language | Repositories | Part graph exact | Part-edge precision | Part-edge recall | Single-import recall |
| --- | ---: | ---: | ---: | ---: | ---: |
| Go | 4 | 3 of 4 | 100.00% (466/466) | 100.00% (466/466) | 99.92% (63,633/63,687) |
| Python | 5 | 2 of 5 | 99.61% (512/514) | 97.90% (512/523) | 92.72% (16,622/17,927) |
| JavaScript/TypeScript | 4 | 2 of 4 | 98.88% (266/269) | 98.88% (266/269) | 96.71% (18,533/19,164) |
| Rust and other languages | 1 | not scored | not resolved | not resolved | not resolved |

Marshal resolves dependencies for Go, Python and JavaScript/TypeScript. In other languages it assigns files to parts and reports the dependencies as not resolved.

## Whole product on large repositories (live trials)

The live source counts cover only `.py` files in Django and `.go` files in Kubernetes.
The architecture benchmark also counts other supported source extensions.
The live Kubernetes tracked-file count includes 5 symlinks that the benchmark excludes.
A dash marks a measurement with no result reported here.

| Measurement | Django v0.7.3 | Django v0.7.4 | Django v0.7.5 | Kubernetes v0.7.3 | Kubernetes v0.7.4 | Kubernetes v0.7.5 |
| --- | --- | --- | --- | --- | --- | --- |
| Tracked files | 7,105 files | 7,105 files | 7,105 files | 32,119 files | 32,119 files | 32,119 files |
| Source lines | 532,868 Python lines in 2,943 files | 532,868 Python lines | — | 5,716,171 Go lines in 18,383 files | 5,716,171 Go lines in 18,383 files | — |
| Repository size on disk (shallow clone) | 74 MB | 74 MB | — | 411 MB | 411 MB | — |
| Time to a usable Board | about 25 s | — | — | about 70 s | about 40 s | — |
| Background indexing | — | — | — | more than 8 min, ran again after restart | about 2.5 min | — |
| Search index | — | — | — | 1.1 GB | about 194 MB | 194 MB |
| Architecture draft or map | about 1.5 min, 38 parts, 256 connections | — | — | about 1 min, 38 parts, 219 connections | 19 parts, 27 connections. The largest part, staging, held 58% of source files. | — |
| Planning | Worked when the goal came first | Proceeded without refusal after architecture was accepted before the first goal | — | No plan approved | Plan approved about 2.5 min after the goal was given | — |
| Goal 1 (one small function with tests) | Delivered in about 19 min, exactly 2 files changed | Delivered in about 11 min, exactly 2 files changed | Delivered in about 12 min | Undelivered. Planning did not complete in 60 min. | Delivered in about 29 min, exactly 2 files changed (+57 lines), with a table-driven test. The final check stopped twice and passed after a restart and resume. | Delivered in about 32 min with no restart. The owner only confirmed the requirements and accepted the architecture. |
| Goal 1 review and final check | Review about 4 min, final check about 7 min | Review about 4 min, final check about 3 min | — | — | — | Final check about 10 min |
| Goal 2 (two tasks in parallel) | Delivered in about 22 min, 4 files changed | Delivered after the goal was given again following a restart | Delivered in about 20 min. The owner quit Marshal twice while the architecture revision waited for Accept, and each restart offered the same revision again with the confirmed requirements kept. | Not run | Delivered in about 17 min across two packages, 4 files changed (+91 lines), with no scan-limit stop | Started, and two parallel tasks began building. The trial was stopped because the test machine's disk ran low, so there is no result. |
| Peak memory of Marshal | about 260 MB | about 214 MB | — | about 640 MB | about 355 MB | — |
| Marshal data on disk (`.marshal`) | up to about 760 MB during the parallel goal, about 390 MB after delivery | about 385 MB at the end, including 363 MB of checkpoints | six checkpoints took 61 MB, against 363 MB in v0.7.4 | 1.1 GB search index | up to 3.0 GB, 579 MB after goal 1 closed. Each worker checkout used 358 MB plus its own copy of the search index, about 180 MB. | 201 MB after delivery, peak 2.1 GB while two workers were building |
| Restart to a usable Board | about 14 s | — | — | about 15 s | about 16 s, with no full re-index | — |

### What limited it

#### v0.7.5

- **Disk.** Each live task keeps a worktree, a second checkout and a copy of the search index. On Kubernetes that was about 0.9 GB per task. The `.marshal` folder peaked at 2.1 GB while two workers were building, and the trial was stopped because the test machine's disk ran low.
- **Time.** On Kubernetes the build started 4 to 5 min after the architecture was accepted. A final check takes 7 to 12 min.

#### v0.7.4

- **Kubernetes.** The scan limit can still stop a final check under load in a repository with 32,000 files. In goal 1 the check stopped twice with “This folder is too large to scan. The scan reached its 10-second time limit” and passed only after the owner quit Marshal and resumed the run with `/marshal resume`. The first build asked for approval twice in Auto.
- **Django.** The owner quit Marshal on purpose while the Board was waiting for them to accept goal 2's architecture revision. After restart, the pending revision and confirmed requirements were lost. The owner discarded the draft by hand and gave the goal again. Marshal delivered it without offering the revision again.
- **Disk and map.** Disk use grows with each worker checkout. Connection lines still bundle together on the Kubernetes map and are hard to follow.

#### v0.7.3

- **Kubernetes.** A fixed 10-second project scan limit blocked the context read the planner needed, so no plan could be approved. Marshal reported “This folder is too large to scan. The scan reached its 10-second time limit.” Indexing ran for more than 8 min at about one full CPU core, produced a 1.1 GB index, and ran again after a restart. Planning proceeded in v0.7.4, and the index was about 194 MB with no full re-index after restart.
- **Django.** Accepting an architecture before giving the first goal blocked planning for that project. Starting with the goal worked. The same accept-before-goal sequence worked in v0.7.4. In v0.7.3 the final check of a 5-line change took about 7 min and review took about 4 min. Each worker checkout is a full copy of the repository.
- **Both.** The 38-part map was hard to read in both trials because many connections crossed. The largest part held 8,092 of 13,992 assigned source files in Kubernetes (about 58%) and 2,026 of 3,054 assigned source files in Django (about 66%). The live Board reported 5,709 Kubernetes files and 768 Django files belonged to no part.

### What this means

Django, with 7,105 tracked files, was the largest repository on which a goal was delivered in v0.7.3. The largest was Kubernetes, with 32,119 tracked files: one of two goals needed a restart in v0.7.4, and goal 1 was delivered without a restart in v0.7.5. The live trials did not cover any repository between those sizes or above Kubernetes.

Fixes are in progress, and this page will be re-measured.

## Reproduce

Run the architecture benchmark from the Marshal repository root with a writable Go
cache and an empty scratch directory outside the checkout. See the [benchmark
prerequisites](architecture-accuracy.md#reproduce).

```sh
export GOCACHE=/path/to/go-cache
go run ./tools/archbench accuracy /path/to/archbench-scratch
```

For the v0.7.3 live trials, shallow-clone Django and Kubernetes at the revisions linked
in the architecture table. Start Marshal v0.7.3 in each checkout in Auto with Claude
Code as the planner. Time startup to a usable Board and open Architecture to inspect
the draft. Confirm the requirements when asked.

1. In Django, ask Marshal to add `django.utils.text.count_words(value)` with tests.
   Give this goal before accepting the architecture for delivery. After delivery,
   ask it to add `django.utils.html.strip_spaces(value)` and
   `django.utils.text.initials(value)` with tests as two tasks in parallel.
2. In Kubernetes, follow the trial order and accept the architecture before giving
   the goal. Ask Marshal to add `TruncateMiddle(s string, max int) string` to an
   existing string utility under `pkg/util` with a table-driven test. Ask it to
   shorten strings to at most `max` characters, retaining the start and end around
   `...`, and check only that package with `go test -run TestTruncateMiddle`.
   The trial stopped waiting for planning after 60 min.

Record elapsed time, changed files, Marshal's peak memory and the size of
`.marshal`. Restart Marshal and time how long it takes to reach a usable Board.
Live trials depend on the provider and are not deterministic.
