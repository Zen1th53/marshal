"""Ownership, graph comparison, and report rendering."""
from collections import Counter, defaultdict
from pathlib import PurePosixPath
from statistics import median


def fraction(num, den):
    return {"numerator": num, "denominator": den, "value": num / den if den else None}


def ownership(components, files):
    """Most specific path wins. Duplicate owners at that specificity tie."""
    direct, explicit = defaultdict(set), defaultdict(set)
    for part in components:
        if part.get("removed"):
            continue
        for selector in part["paths"]:
            if selector == "*" or selector.endswith("/*"):
                direct[selector[:-2] or "."].add(part["id"])
            else:
                explicit[selector].add(part["id"])
    result = {}
    for file in files:
        ancestors = list(PurePosixPath(file).parents)
        result[file] = (explicit.get(file) or direct.get(str(ancestors[0])) or
                        next((explicit[str(parent)] for parent in ancestors
                              if str(parent) in explicit), set()))
    return result


def lift(reference, owners):
    targets = defaultdict(set)
    for file, pkg in reference.get("file_packages", {}).items():
        if file.endswith(".go") and not file.endswith("_test.go"):
            targets[str(PurePosixPath(file).parent)].update(owners[file])
    edges = defaultdict(list)
    for site in reference["sites"]:
        target = site["target"]
        for a in sorted(owners.get(site["file"], ())):
            for b in sorted(owners.get(target, targets[target])):
                if a != b:
                    edges[a, b].append(site)
    return edges


def score(reference, draft, evidence):
    files = reference["files"]
    components = draft["contract"]["components"]
    owners = ownership(components, files)
    unowned = [file for file in files if not owners[file]]
    ties = [file for file in files if len(owners[file]) > 1]
    reported = {(part["id"], to) for part in components if not part.get("removed")
                for to in part.get("dependencies", ()) if part["id"] != to}
    result = dict(coverage=fraction(len(files) - len(unowned) - len(ties), len(files)),
                  unowned=unowned, multiple=ties, parts=draft["parts"],
                  marshal_status=draft.get("status"), grouping=draft.get("grouping"),
                  reported_edges=len(reported), exact=False,
                  draft_bytes=draft.get("bytes"), naming_bytes=draft.get("naming_bytes"))
    truth = lift(reference, owners) if reference.get("sites") is not None else None
    diagnostic = (evidence or {}).get("report", {})
    scope = (evidence or {}).get("excluded", {})
    marshal_files = (evidence or {}).get("files", {})
    unknown = diagnostic.get("unknown") or []
    unresolved = [f for f in unknown if f.get("import")]
    source_set = set(files)
    reference_sites = defaultdict(list)
    for site in reference.get("sites") or ():
        reference_sites[site["file"], site["line"]].append(site)

    def matched(site):
        spec = site.get("import", site.get("spec"))
        candidates = reference_sites[site["file"], site.get("line", 0)]
        return [r for r in candidates if r["spec"] == spec or
                r["spec"].startswith(spec + ".")]

    if truth is not None:
        result["reference_import_sites"] = len({(s["file"], s["line"], s["spec"]) for s in reference["sites"]})
    if evidence is not None:
        result["unknowns"] = dict(count=len(unresolved), reasons=dict(Counter(
            f.get("reason", f["kind"]) for f in unresolved)),
            resolved_by_reference=(sum(bool(matched(f)) for f in unresolved)
                                   if truth is not None else None),
            other=dict(Counter(f["kind"] for f in unknown if not f.get("import"))))
        result["unresolved_sites"] = unresolved
        result["unowned_by_scope_reason"] = dict(Counter(scope.get(f, "no matching path") for f in unowned))
        in_scope = set(marshal_files) | {f["file"] for f in unknown if f["kind"] == "no_adapter"}
        dirs = {str(PurePosixPath(f).parent) for f in in_scope if f not in scope}
        cap = [f["file"] for f in unknown if f["kind"] == "unread" and
               ("larger than" in f.get("reason", "") or "16 MiB" in f.get("reason", ""))]
        result["truncation"] = dict(size_limited_files=sorted(set(cap)),
                                    flat_source_directories=len(dirs),
                                    directory_groups_coalesced=max(0, len(dirs) - draft["parts"]),
                                    explicit_flag=draft.get("truncated"))
    if truth is None:
        return result

    evidence_edges = defaultdict(list)
    for site in diagnostic.get("findings") or ():
        if site.get("kind") == "undeclared_dependency":
            evidence_edges[site.get("part"), site.get("uses")].append(site)

    def fp_cause(site):
        file = site["file"]
        if file not in source_set:
            return "other source language"
        if file.endswith(".go") and file not in reference.get("file_packages", {}):
            return "Go file outside reference build"
        if matched(site):
            return "target or part attribution differs"
        return "reference has no matching import site"

    def fn_cause(site):
        if site["file"] in scope or site["target"] in scope:
            return "Marshal scope exclusion"
        facts = marshal_files.get(site["file"])
        if evidence is None:
            return "diagnostics unavailable"
        if not facts or not facts["read"]:
            return "Marshal did not read source"
        candidates = [f for f in facts.get("sites") or () if f.get("line") == site["line"]]
        if any(f.get("unknown") for f in candidates):
            return "Marshal left import unresolved"
        if any(f.get("external") for f in candidates):
            return "Marshal treated import as external"
        if candidates:
            return "target or part attribution differs"
        return "Marshal has no matching import site"

    def differences(pairs, details, classify):
        return [dict(source=a, target=b, causes=sorted({classify(s) for s in details[a, b]})
                     or ["no corresponding diagnostic site"], sites=details[a, b])
                for a, b in sorted(pairs)]

    tp = len(truth.keys() & reported)
    precision, recall = fraction(tp, len(reported)), fraction(tp, len(truth))
    if not reported and not truth:
        precision["value"] = recall["value"] = 1.0
    result.update(precision=precision, recall=recall,
                  true_edges=len(truth),
                  false_positives=differences(reported - truth.keys(), evidence_edges, fp_cause),
                  false_negatives=differences(truth.keys() - reported, truth, fn_cause),
                  exact=bool(files and not unowned and not ties and truth.keys() == reported))
    return result


def summary(metadata, rows):
    def compact(row):
        omitted = {"false_positives", "false_negatives", "unowned", "multiple",
                   "unresolved_sites", "reference_notes"}
        out = {key: val for key, val in row.items() if key not in omitted}
        if "reference_notes" in row:
            notes = row["reference_notes"]
            out["reference_note_counts"] = dict(Counter(note.partition(": ")[2] for note in notes))
        for key in ("false_positives", "false_negatives"):
            if key in row:
                out[key] = len(row[key])
                out[key + "_causes"] = dict(Counter(cause for edge in row[key] for cause in edge["causes"]))
        if "unowned" in row:
            out.update(unowned=len(row["unowned"]), multiple=len(row["multiple"]))
        if "drift" in row:
            out["drift"] = {key: val for key, val in row["drift"].items() if key != "cases"}
        if "truncation" in row:
            out["truncation"] = dict(row["truncation"],
                                     size_limited_files=len(row["truncation"]["size_limited_files"]))
        return out

    def aggregate(group):
        out = dict(repositories=len(group), created=sum(r["status"] == "ok" for r in group),
                   scored=sum("precision" in r for r in group), exact=sum(r.get("exact", False) for r in group))
        for metric in ("coverage", "precision", "recall"):
            values = [r[metric]["value"] for r in group if metric in r and r[metric]["value"] is not None]
            out[metric] = dict(median=median(values) if values else None, repositories=len(values))
        for key in ("seconds", "peak_rss_bytes"):
            samples = [r["runs"][0][key] for r in group if r.get("runs")]
            out[key] = dict(median=median(samples) if samples else None, repositories=len(samples))
        for metric in ("detection", "false_alarm"):
            samples = [r["drift"][metric] for r in group if r.get("drift", {}).get(metric)]
            out[metric] = fraction(sum(x["numerator"] for x in samples), sum(x["denominator"] for x in samples))
        return out

    groups = {lang: [row for row in rows if row["language"] == lang]
              for lang in dict.fromkeys(row["language"] for row in rows)}
    groups["Overall"] = rows
    return dict(metadata=metadata, repositories=[compact(row) for row in rows],
                aggregates={lang: aggregate(group) for lang, group in groups.items()})


def percent(value):
    return f"{100 * value:.2f}%" if value is not None else "—"


def rate(data):
    if data is None:
        return "—"
    return f'{percent(data["value"])} ({data["numerator"]}/{data["denominator"]})'


def markdown(report):
    from accuracy_report import render
    return render(report)
