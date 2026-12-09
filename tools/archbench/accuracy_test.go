package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// requirePython311 skips where python3 is older than the benchmark needs
// (tomllib is in the standard library from 3.11).
func requirePython311(t *testing.T) {
	t.Helper()
	if err := exec.Command("python3", "-c", "import sys; sys.exit(0 if sys.version_info >= (3, 11) else 1)").Run(); err != nil {
		t.Skip("the accuracy benchmark needs python3 3.11 or newer")
	}
}

func TestAccuracyMetrics(t *testing.T) {
	requirePython311(t)
	cmd := exec.Command("python3", "-B", "-m", "unittest", "accuracy_test.py")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("accuracy metric tests: %v\n%s", err, out)
	}
}

func TestAccuracyScoresARealDraftBelowOne(t *testing.T) {
	requirePython311(t)
	root := t.TempDir()
	fixture := Fixture{Files: map[string]string{
		"client/entry.py":       "from pkg import child\n",
		"pkg/__init__.py":       "value = 1\n",
		"pkg/child/__init__.py": "value = 2\n",
	}}
	if err := materialize(fixture, root); err != nil {
		t.Fatal(err)
	}
	tree, err := commitTree(context.Background(), root, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	draft, contract, err := createContract(tree)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"parts": draft.Parts, "contract": contract})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "draft.json")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-B", "-c", `
import json
from pathlib import Path
import sys
from accuracy_metrics import score
from accuracy_truth import python_graph

root, draft_path = map(Path, sys.argv[1:])
files = ["client/entry.py", "pkg/__init__.py", "pkg/child/__init__.py"]
truth = dict(python_graph(root, files), files=files)
result = score(truth, json.loads(draft_path.read_text()), None)
assert not result["exact"], result
assert result["coverage"]["value"] == 1, result
assert result["precision"]["value"] == 1, result
assert result["recall"]["value"] == 0.5, result
`, root, file)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("score real draft: %v\n%s", err, out)
	}
}
