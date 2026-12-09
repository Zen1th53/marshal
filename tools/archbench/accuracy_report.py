"""Render a Markdown report from the summary."""
from collections import Counter
from pathlib import Path

from accuracy_metrics import percent, rate


def render(report):
    m = report["metadata"]
    hardware = (m["machine"].replace("Chip: ", "").replace("Total Number of Cores: ", "")
                .replace(" (", " cores (", 1).replace("Memory: ", ""))
    toolchain = m["go"].removeprefix("go version ")
    text = [
        "# Architecture accuracy benchmark", "",
        f'Marshal {m["marshal_version"]}, commit `{m["marshal_commit"]}`, measured on {m["date"]}.',
        f'{hardware}. {toolchain}, Python {m["python"]}, Node {m["node"]}, TypeScript {m["typescript"]}.',
        "", "## Results", "",
        "| Repository | Language | Source files | Source lines | Coverage | Precision | Recall | Exact | Seconds | Peak MiB |",
        "| --- | --- | ---: | ---: | --- | --- | --- | --- | ---: | ---: |",
    ]
    for row in report["repositories"]:
        if row.get("runs"):
            run = row["runs"][0]
            cost = f'{run["seconds"]:.2f} | {run["peak_rss_bytes"] / 2**20:.1f}'
        else:
            cost = "— | —"
        name = row["repository"]
        if row["status"] != "ok":
            name += f' ({row["status"]})'
        text.append(f'| {name} | {row["language"]} | {format(row["files"], ",") if "files" in row else "—"} | {format(row["lines"], ",") if "lines" in row else "—"} | '
                    f'{rate(row.get("coverage"))} | {rate(row.get("precision"))} | {rate(row.get("recall"))} | '
                    f'{"yes" if row.get("exact") else "no" if "precision" in row else "—"} | {cost} |')
    text.extend(["", "### Aggregates", "",
        "| Group | Created / pinned | Graphs scored | Exact / pinned | Median coverage | Median precision | Median recall | Median seconds | Median peak MiB |",
        "| --- | ---: | ---: | ---: | --- | --- | --- | --- | --- |"])
    for lang, group in report["aggregates"].items():
        medians = " | ".join(f'{percent(group[k]["median"])} ({group[k]["repositories"]})'
                             for k in ("coverage", "precision", "recall"))
        seconds = group["seconds"]["median"]
        memory = group["peak_rss_bytes"]["median"]
        cost = f"{seconds:.2f} | {memory / 2**20:.1f}" if seconds is not None else "— | —"
        text.append(f'| {lang} | {group["created"]}/{group["repositories"]} | {group["scored"]} | '
                    f'{group["exact"]}/{group["repositories"]} | {medians} | {cost} |')
    text.extend(["", "## Pinned revisions", "",
        "| Repository | Commit | Tracked files | Tracked text lines |",
        "| --- | --- | ---: | ---: |"])
    for row in report["repositories"]:
        text.append(f'| {row["repository"]} | `{row["commit"]}` | {row.get("repository_files", "—")} | '
                    f'{row.get("repository_lines", "—")} |')
    text.extend(["", "## Ownership, unresolved imports and grouping", "",
        "| Repository | Unowned | Ties | Parts | Largest part files / assigned | Coalesced directory groups | Reads refused by size | Unresolved / resolved by reference | Identical runs |",
        "| --- | ---: | ---: | ---: | --- | ---: | ---: | --- | --- |"])
    for row in report["repositories"]:
        group = row.get("grouping") or {}
        unknowns = row.get("unknowns", {})
        cut = row.get("truncation", {})
        share = f'{group["largest_files"]}/{group["files"]}' if group else "—"
        unknown = (f'{unknowns["count"]} / {unknowns["resolved_by_reference"] if unknowns["resolved_by_reference"] is not None else "—"}'
                   if unknowns else "—")
        same = {True: "yes", False: "no", None: "—"}[row.get("deterministic")]
        text.append(f'| {row["repository"]} | {row.get("unowned", "—")} | {row.get("multiple", "—")} | '
                    f'{row.get("parts", "—")} | {share} | {cut.get("directory_groups_coalesced", "—")} | '
                    f'{cut.get("size_limited_files", "—")} | {unknown} | {same} |')
    text.extend(["", "Marshal includes group counts in the creation output. It has no explicit field for truncation."])
    for row in report["repositories"]:
        for reason, count in row.get("unowned_by_scope_reason", {}).items():
            text.append(f'{row["repository"]} has {count:,} unowned files under {reason}.')
        unsupported = row.get("unknowns", {}).get("other", {}).get("no_adapter", 0)
        if unsupported:
            text.append(f'{row["repository"]} has {unsupported:,} source files with no import adapter.')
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
    text.extend(["", f'All completed trials detected {rate(overall["detection"])} of the added imports. '
                 f'Comment edits produced {rate(overall["false_alarm"])} false alarms.'])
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
        "django/django": "Named package initializers and a script that changes the import path account for the missing edges. The two extra script edges depend on the path used to launch the scripts.",
        "pandas-dev/pandas": "Existing subpackages behind a lazy package attribute remain unresolved.",
        "vitejs/vite": "Three dependencies with explicit local links remain unresolved.",
        "pallets/flask": "The example projects depend on Flask as a distribution. The reference points to the checkout copy.",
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
        text.extend(["", "## Manual spot check", "", basis,
            ", ".join(f'{count} {label}' for label, count in sorted(verdicts.items())) + ".", "",
            "| Repository | Disagreement | Part-edge | Verdict | Evidence |", "| --- | --- | --- | --- | --- |"])
        for decision in audit["decisions"]:
            kind = "Marshal-only" if decision["category"] == "false_positives" else "Reference-only"
            text.append(f'| {decision["repository"]} | {kind} | {decision["source"]} → {decision["target"]} | '
                        f'{decision["verdict"]} | {decision["evidence"]} |')
        if audit.get("correction"):
            text.extend(["", audit["correction"]])
    method = Path(__file__).with_name("accuracy_method.md").read_text()
    return "\n".join(text) + "\n\n" + method
