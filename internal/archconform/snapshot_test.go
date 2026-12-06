package archconform

import "testing"

func TestSnapshotRecordsResolutionInputs(t *testing.T) {
	files := map[string]string{
		"go.mod":              "module example.com/app\n",
		"go.work":             "go 1.26\nuse .\n",
		"vendor/modules.txt":  "",
		"package.json":        "{}",
		"pnpm-workspace.yaml": "packages: []\n",
		"lerna.json":          "{}",
		".npmrc":              "",
		"pnpm-lock.yaml":      "",
		"tsconfig.json":       `{"extends":"./config/options"}`,
		"config/options":      "{}",
		"vitest.config.mts":   "",
		"pyproject.toml":      "",
		"setup.cfg":           "",
		"setup.py":            "",
		"hatch.toml":          "",
		"pytest.ini":          "[pytest]\npythonpath = support\n",
		".pytest.ini":         "",
		"tox.ini":             "",
		"tests/conftest.py":   "",
		"docs/conf.py":        "import sys\nsys.path.insert(0, '../support')\nextensions = []\n",
		"pkg/__init__.py":     "from .exports import *\n",
		"pkg/exports.py":      "__all__ = []\n",
	}
	tree := memoryTree(files)
	tree.Files = append(tree.Files, "unrelated.py")
	snap, err := NewSnapshot(tree)
	if err != nil {
		t.Fatal(err)
	}
	for file := range files {
		if !snap.ResolutionInput(file) {
			t.Errorf("snapshot did not record %s", file)
		}
	}
	if snap.ResolutionInput("unrelated.py") {
		t.Error("snapshot recorded an unrelated source as a resolution input")
	}
}
