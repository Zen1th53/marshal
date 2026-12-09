"""Render a Markdown report from the summary."""
from collections import Counter
from pathlib import Path

from accuracy_metrics import percent, rate


def parts_and_edges(row):
    precision, recall = row.get("precision"), row.get("recall")
    if not precision or not recall:
        return f'{row.get("parts", "—")} | —'
    declared, reference = precision["denominator"], recall["denominator"]
    count = f'{row["parts"]} | {declared} / {reference}'
    return count + (" (fewer than 5)" if min(declared, reference) < 5 else "")


def aggregate_notes(report):
    overall = report["aggregates"]["Overall"]
    subset = overall["at_least_five_edges"]
    return (f'Pooled across the {overall["scored"]} dependency-scored repositories, precision was '
            f'{rate(overall["pooled_precision"])} and recall was {rate(overall["pooled_recall"])}. '
            f'Among the {subset["repositories"]} repositories with at least 5 edges in each graph, '
            f'{subset["exact"]} were exact. Median precision was {percent(subset["median_precision"])} '
            f'and median recall was {percent(subset["median_recall"])} in that subset.')


def render(report):
    m = report["metadata"]
    hardware = (m["machine"].replace("Chip: ", "").replace("Total Number of Cores: ", "")
                .replace(" (", " cores (", 1).replace("Memory: ", ""))
    toolchain = m["go"].removeprefix("go version ")
    text = [
        "# Static import and file-ownership benchmark", "",
        f'Marshal {m["marshal_version"]}, commit `{m["marshal_commit"]}`, measured on {m["date"]}.',
        f'{hardware}. {toolchain}, Python {m["python"]}, Node {m["node"]}, TypeScript {m["typescript"]}.',
        "", "## Results", "",
        "The language column names the primary language. Source counts include all supported extensions for each scored checkout.",
        "",
        "| Repository | Language | Source files | Source lines | Parts | Edges (Marshal / reference) | Coverage | Precision | Recall | Exact | Marshal status | Run 1 (s) | Run 2 (s) | Run 1 peak (MiB) |",
        "| --- | --- | ---: | ---: | ---: | --- | --- | --- | --- | --- | --- | ---: | ---: | ---: |",
    ]
    for row in report["repositories"]:
        if row.get("runs"):
            run = row["runs"][0]
            second = row["runs"][1]["seconds"] if len(row["runs"]) > 1 else None
            second = f"{second:.2f}" if second is not None else "—"
            cost = f'{run["seconds"]:.2f} | {second} | {run["peak_rss_bytes"] / 2**20:.1f}'
        else:
            cost = "— | — | —"
        name = row["repository"]
        if row["status"] != "ok":
            name += f' ({row["status"]})'
        text.append(f'| {name} | {row["language"]} | {format(row["files"], ",") if "files" in row else "—"} | {format(row["lines"], ",") if "lines" in row else "—"} | '
                    f'{parts_and_edges(row)} | {rate(row.get("coverage"))} | {rate(row.get("precision"))} | {rate(row.get("recall"))} | '
                    f'{"yes" if row.get("exact") else "no" if "precision" in row else "—"} | '
                    f'{row.get("marshal_status", "—")} | {cost} |')
    text.extend(["", "### Aggregates", "",
        "| Group | Created / pinned | Graphs scored | Exact / scored | Exact / pinned | Median coverage | Median precision | Median recall | Median run 1 (s) | Median run 1 peak (MiB) |",
        "| --- | ---: | ---: | ---: | ---: | --- | --- | --- | ---: | ---: |"])
    for lang, group in report["aggregates"].items():
        medians = " | ".join(f'{percent(group[k]["median"])} ({group[k]["repositories"]})'
                             for k in ("coverage", "precision", "recall"))
        seconds = group["seconds"]["median"]
        memory = group["peak_rss_bytes"]["median"]
        cost = f"{seconds:.2f} | {memory / 2**20:.1f}" if seconds is not None else "— | —"
        scored = f'{group["exact"]}/{group["scored"]}' if group["scored"] else "—"
        text.append(f'| {lang} | {group["created"]}/{group["repositories"]} | {group["scored"]} | {scored} | '
                    f'{group["exact"]}/{group["repositories"]} | {medians} | {cost} |')
    text.extend(["", aggregate_notes(report), "", "## Pinned revisions", "",
        "| Repository | Commit | Regular tracked files | Tracked text lines |",
        "| --- | --- | ---: | ---: |"])
    for row in report["repositories"]:
        text.append(f'| {row["repository"]} | `{row["commit"]}` | {row.get("repository_files", "—")} | '
                    f'{row.get("repository_lines", "—")} |')
    text.extend(["", "## Ownership, unresolved imports and grouping", "",
        "| Repository | Unowned | Ties | Parts | Largest part files / assigned | Coalesced directory groups | Cross-part / cross-directory import sites | Reads refused by size | Unresolved sites / resolved by reference | Other unknowns | Identical runs |",
        "| --- | ---: | ---: | ---: | --- | ---: | --- | ---: | --- | --- | --- |"])
    for row in report["repositories"]:
        group = row.get("grouping") or {}
        unknowns = row.get("unknowns", {})
        cut = row.get("truncation", {})
        share = f'{group["largest_files"]}/{group["files"]}' if group else "—"
        unknown = (f'{unknowns["count"]} / {unknowns["resolved_by_reference"] if unknowns["resolved_by_reference"] is not None else "—"}'
                   if unknowns else "—")
        other = ", ".join(f"{count} ({kind})" for kind, count in sorted(unknowns.get("other", {}).items()))
        crossing = f'{group["crossing_uses"]}/{group["directory_uses"]}' if group else "—"
        same = {True: "yes", False: "no", None: "—"}[row.get("deterministic")]
        text.append(f'| {row["repository"]} | {row.get("unowned", "—")} | {row.get("multiple", "—")} | '
                    f'{row.get("parts", "—")} | {share} | {cut.get("directory_groups_coalesced", "—")} | '
                    f'{crossing} | {cut.get("size_limited_files", "—")} | {unknown} | {other or "—"} | {same} |')
    text.extend(["", "Marshal includes group counts in the creation output. It has no explicit field for truncation."])
    for row in report["repositories"]:
        for reason, count in row.get("unowned_by_scope_reason", {}).items():
            text.append(f'{row["repository"]} has {count:,} unowned files under {reason}.')
        unsupported = row.get("unknowns", {}).get("other", {}).get("no_adapter", 0)
        if unsupported:
            text.append(f'{row["repository"]} has {unsupported:,} source files with no import adapter.')
    text.extend(["", "## File and import diagnostics", "",
        "| Repository | In-scope coverage | Import-target recall | Reference sites with an unowned endpoint |",
        "| --- | --- | --- | ---: |"])
    for row in report["repositories"]:
        text.append(f'| {row["repository"]} | {rate(row.get("in_scope_coverage"))} | '
                    f'{rate(row.get("site_target_recall"))} | {row.get("reference_sites_without_owners", "—")} |')
    text.extend(["", "Import-target recall matches the source file, line and target file or Go package "
        "directory before part-level grouping. Marshal status comes from its own checks. "
        "Exact is the benchmark verdict, so it can occur alongside a PARTIAL status.",
        "", "### Python package initializer check", "",
        "Adding implicit parent initializers for resolvable absolute dotted Python imports changes the following results.",
        "", "| Repository | Precision with initializers | Recall with initializers |",
        "| --- | --- | --- |"])
    for row in report["repositories"]:
        variant = row.get("with_python_initializers")
        if variant and (variant["precision"] != row["precision"] or variant["recall"] != row["recall"]):
            text.append(f'| {row["repository"]} | {rate(variant["precision"])} | {rate(variant["recall"])} |')
    text.extend(["", "## Drift trials", "",
        "| Repository | Candidate pairs | Baseline | Detected | False alarms | Status |",
        "| --- | ---: | --- | --- | --- | --- |"])
    for row in report["repositories"]:
        drift = row.get("drift", {})
        status = drift.get("status", row["status"])
        if "reason" in drift:
            status += f' ({drift["reason"]})'
        text.append(f'| {row["repository"]} | {drift.get("candidate_pairs", "—")} | '
                    f'{drift.get("baseline_status", "—")} | {rate(drift.get("detection"))} | '
                    f'{rate(drift.get("false_alarm"))} | {status} |')
    overall = report["aggregates"]["Overall"]
    text.extend(["", f'Marshal detected {rate(overall["detection"])} of the synthetic added imports. '
                 f'Trailing comment edits produced {rate(overall["false_alarm"])} false alarms. '
                 'These counts apply to the selected mutations and checkout sizes listed above.'])
    text.extend(["", "## Error classes", "",
        "Counts show distinct part-edges per class. One edge can have sites in multiple classes.", "",
        "| Disagreement | Class | Part-edges |", "| --- | --- | ---: |"])
    for key, label in (("false_positives", "Marshal-only"), ("false_negatives", "Reference-only")):
        counts = Counter()
        for row in report["repositories"]:
            counts.update(row.get(key + "_causes", {}))
        for cause, n in counts.most_common():
            text.append(f"| {label} | {cause} | {n} |")
    text.extend(["", "A difference can reflect the chosen build or reference model. "
                 "The Go parser fallback considers source from multiple build variants without checking which variants can coexist. "
                 "The TypeScript reference resolves tracked declarations and source; generated package exports "
                 "and repository-specific test tooling can change the runtime target. "
                 "The Python reference scores repository-local modules under the documented search paths. "
                 "Crossing into a module initializer can count as a separate edge from the imported submodule.",
])
    interpretations = {
        "django/django": "Marshal missed three explicitly named package initializer edges and one edge from a script that changes the import path. The reference missed two script edges that resolve with the workflow's configured Python path.",
        "pandas-dev/pandas": "Existing subpackages behind a lazy package attribute remain unresolved.",
        "vitejs/vite": "Three dependencies with explicit local links remain unresolved.",
        "pallets/flask": "Marshal left five edges unresolved. The reference resolves the examples' Flask distribution imports to the checkout copy, so those five scores depend on the reference's search paths.",
        "microsoft/TypeScript": "Three extra edges use source exports under a custom condition absent from the reference compiler configuration. Two of the imports are in tests that enable the condition at runtime.",
    }
    observed = [row["repository"] for row in report["repositories"]
                if row.get("false_positives") or row.get("false_negatives")]
    if observed:
        text.append("")
        text.extend(f"- **{repo}**. {interpretations[repo]}" for repo in observed if repo in interpretations)
    notes = [(row["repository"], reason, n) for row in report["repositories"]
             for reason, n in row.get("reference_note_counts", {}).items() if reason != "go list"]
    if notes:
        text.extend(["", "Reference diagnostics by repository and count", ""])
        text.extend(f"- {repo}, {n} × {reason}." for repo, reason, n in notes)
    if go_check := report.get("go_toolchain_check"):
        text.extend(["", "### Go toolchain check", "",
            f'The Go reference ran again for Kubernetes and TypeScript with Go {go_check["go"]}, '
            "Linux/amd64, cgo disabled and network module fetching disabled. The same modules fell "
            "back to the parser because their packages still failed to load.",
            "", "| Repository | Modules using the parser fallback | Precision | Recall |",
            "| --- | ---: | --- | --- |"])
        for row in go_check["repositories"]:
            text.append(f'| {row["repository"]} | {row["fallback"]}/{row["modules"]} | '
                        f'{rate(row["precision"])} | {rate(row["recall"])} |')
    missing = [row for row in report["repositories"] if row["status"] != "ok"]
    if missing:
        text.extend(["", "Creation failures and rows without a run", ""])
        text.extend(f'- {row["repository"]} ({row["status"]}). {row.get("reason", "")}' for row in missing)
    if audit := report.get("spot_check"):
        verdicts = Counter(item["verdict"] for item in audit["decisions"])
        if audit.get("first_pass"):
            basis = (f'No large repository had ten edges of each kind. Seed {audit["seed"]} selected '
                     'ten from each first-pass disagreement class across the corpus.')
        else:
            basis = (f'Seed {audit["seed"]} selected ten edges of each kind on {audit["repository"]}.')
        text.extend(["", "## First-pass manual spot check", "", basis,
            ", ".join(f'{count} {label}' for label, count in sorted(verdicts.items())) + ".", "",
            "| Repository | Disagreement | Part-edge | Verdict | Evidence |", "| --- | --- | --- | --- | --- |"])
        for decision in audit["decisions"]:
            kind = "Marshal-only" if decision["category"] == "false_positives" else "Reference-only"
            text.append(f'| {decision["repository"]} | {kind} | {decision["source"]} → {decision["target"]} | '
                        f'{decision["verdict"]} | {decision["evidence"]} |')
        if audit.get("correction"):
            text.extend(["", audit["correction"]])
        text.extend(["", "The reference parsers use independent code. They were corrected after looking "
            "at disagreements in this corpus. Shared omissions could survive that process. "
            "These measurements have no held-out validation."])
    if review := report.get("disagreement_review"):
        verdicts = Counter(item["verdict"] for item in review)
        text.extend(["", "## Review of the published disagreements", "",
            f'The review inspected all {len(review)} distinct part-edge disagreements. '
            f'{verdicts["Marshal"]} were Marshal misses and {verdicts["Build context"]} '
            'depended on the build or import context. The benchmark counts every disagreement.',
            "", "| Repository | Disagreement | Part-edge | Verdict | Evidence |",
            "| --- | --- | --- | --- | --- |"])
        for decision in review:
            kind = "Marshal-only" if decision["category"] == "false_positives" else "Reference-only"
            text.append(f'| {decision["repository"]} | {kind} | {decision["source"]} → {decision["target"]} | '
                        f'{decision["verdict"]} | {decision["evidence"]} |')
    method = Path(__file__).with_name("accuracy_method.md").read_text()
    return "\n".join(text) + "\n\n" + method
