"""Select the reproducible discrepancy sample and attach manual decisions."""
import json
import random

from accuracy import HERE, write_json

SEED = 713
PER_CLASS = 10
PREFERRED = ("microsoft/TypeScript", "kubernetes/kubernetes", "django/django",
             "pandas-dev/pandas", "prometheus/prometheus")


def sample(rows):
    by_name = {row["repository"]: row for row in rows}
    for name in PREFERRED:
        row = by_name.get(name, {})
        if min(len(row.get("false_positives", ())), len(row.get("false_negatives", ()))) >= PER_CLASS:
            rng = random.Random(SEED)
            entries = []
            for category in ("false_positives", "false_negatives"):
                population = sorted(row[category], key=lambda edge: (edge["source"], edge["target"]))
                entries.extend(dict(edge, category=category) for edge in rng.sample(population, PER_CLASS))
            return dict(repository=name, commit=row["commit"], seed=SEED, sample=entries)
    return None


def record(scratch, rows, report):
    selection = sample(rows)
    if selection is not None:
        write_json(scratch / "spot-sample.json", selection)
    notes_path = HERE / "corpus/spot-review.json"
    if not notes_path.exists():
        return
    notes = json.loads(notes_path.read_text())
    if selection is None:
        pins = {(row["repository"], row["commit"]) for row in rows}
        if notes.get("first_pass") and all(
            (decision["repository"], decision["commit"]) in pins for decision in notes["decisions"]
        ):
            report["spot_check"] = notes
        return
    fields = ("category", "source", "target")
    chosen = [tuple(edge[field] for field in fields) for edge in selection["sample"]]
    reviewed = [tuple(edge[field] for field in fields) for edge in notes["decisions"]]
    if (notes["repository"], notes["commit"], reviewed) == (selection["repository"], selection["commit"], chosen):
        report["spot_check"] = notes
