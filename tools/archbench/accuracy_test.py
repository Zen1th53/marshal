from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

from accuracy import HERE, canonical
from accuracy_metrics import score
from accuracy_truth import python_graph


class AccuracyTest(unittest.TestCase):
    def setUp(self):
        self.scratch = tempfile.TemporaryDirectory()
        self.addCleanup(self.scratch.cleanup)
        self.repo = Path(self.scratch.name)
        self.files = ["app/__init__.py", "app/a.py", "lib/__init__.py", "lib/b.py", "lost.py"]
        for file in self.files:
            path = self.repo / file
            path.parent.mkdir(exist_ok=True)
            path.write_text("from lib import b\n" if file == "app/a.py" else "")
        self.truth = dict(python_graph(self.repo, self.files), files=self.files)
        self.parts = [
            dict(id="app", paths=["app"], dependencies=["lib"]),
            dict(id="lib", paths=["lib"], dependencies=[]),
            dict(id="lost", paths=["lost.py"], dependencies=[]),
        ]

    def test_exact(self):
        result = score(self.truth, dict(parts=3, contract=dict(components=self.parts)), None)
        self.assertTrue(result["exact"])
        self.assertEqual(result["recall"]["value"], 1)
        self.assertEqual(result["precision"]["denominator"], 1)

    def test_finds_missed_edge_false_edge_tie_and_unowned_file(self):
        self.parts[0]["dependencies"] = []
        self.parts[1]["dependencies"] = ["app"]
        self.parts[2]["paths"] = ["app/a.py", "app/__init__.py"]
        self.parts[0]["paths"].append("app/__init__.py")
        result = score(self.truth, dict(parts=3, contract=dict(components=self.parts)), None)
        self.assertFalse(result["exact"])
        self.assertEqual(result["unowned"], ["lost.py"])
        self.assertEqual(result["multiple"], ["app/__init__.py"])
        self.assertEqual(result["coverage"]["numerator"], 3)
        self.assertEqual(result["coverage"]["denominator"], 5)
        self.assertEqual(result["precision"]["value"], 0)
        self.assertEqual(result["recall"]["value"], 0)
        self.assertEqual(result["false_positives"][0]["source"], "lib")
        self.assertEqual(result["false_negatives"][0]["source"], "lost")

    def test_single_part_does_not_earn_an_exact_dependency_score(self):
        parts = [dict(id="all", paths=["."], dependencies=[])]
        result = score(self.truth, dict(parts=1, contract=dict(components=parts)), None)
        self.assertEqual(result["coverage"]["value"], 1)
        self.assertIsNone(result["precision"]["value"])
        self.assertIsNone(result["recall"]["value"])
        self.assertFalse(result["exact"])

    def test_absolute_import_has_separate_ancestor_sites(self):
        (self.repo / "app/a.py").write_text("import lib.b\n")
        graph = python_graph(self.repo, self.files)
        self.assertEqual([site["target"] for site in graph["sites"]], ["lib/b.py"])
        self.assertEqual([site["target"] for site in graph["python_ancestor_sites"]],
                         ["lib/__init__.py"])

    def test_go_package_lifts_to_all_active_production_owners(self):
        truth = dict(files=["a/main.go", "b/first.go", "b/second.go", "b/third_test.go"],
                     file_packages={"a/main.go": "ex/a", "b/first.go": "ex/b",
                                    "b/second.go": "ex/b", "b/third_test.go": "ex/b"},
                     sites=[dict(file="a/main.go", target="b", line=3, spec="ex/b")])
        components = [dict(id=f"{i}", paths=[file], dependencies=[])
                      for i, file in enumerate(truth["files"])]
        result = score(truth, dict(parts=4, contract=dict(components=components)), None)
        self.assertEqual(result["recall"]["denominator"], 2)
        self.assertEqual({edge["target"] for edge in result["false_negatives"]}, {"1", "2"})

    def test_byte_comparison_is_strict_except_known_timestamps(self):
        self.assertNotEqual(canonical(b'{"parts":1}'), canonical(b'{ "parts": 1 }'))
        self.assertEqual(canonical(b'{"timestamp":1,"parts":1}'),
                         canonical(b'{"timestamp":2,"parts":1}'))

    def test_ts_reference_compiles(self):
        if shutil.which("node"):
            subprocess.run(("node", "--check", HERE / "accuracy_ts.cjs"), check=True)


if __name__ == "__main__":
    unittest.main()
