"""Record the measured disagreements and attach matching manual reviews."""
import json

from accuracy import HERE, write_json


CATEGORIES = ("false_positives", "false_negatives")


def identity(edge):
    return tuple(edge[field] for field in ("repository", "commit", "category", "source", "target"))


def record(scratch, rows, report):
    edges = [dict(edge, repository=row["repository"], commit=row["commit"], category=category)
             for row in rows for category in CATEGORIES for edge in row.get(category, ())]
    if edges:
        write_json(scratch / "disagreements.json", edges)
    notes_path = HERE / "corpus/spot-review.json"
    if not notes_path.exists():
        return
    notes = json.loads(notes_path.read_text())
    final = notes.pop("final_review", [])
    pins = {(row["repository"], row["commit"]) for row in rows}
    if all((decision["repository"], decision["commit"]) in pins for decision in notes["decisions"]):
        report["spot_check"] = notes
    if final and {identity(edge) for edge in edges} == {identity(decision) for decision in final}:
        report["disagreement_review"] = final
