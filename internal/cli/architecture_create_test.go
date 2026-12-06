package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/archconform"
)

// structureProject is an initialised project with source in two directories.
func structureProject(t *testing.T) string {
	t.Helper()
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	root := cliRepo(t).Path()
	for name, text := range map[string]string{
		"go.mod":            "module example.com/shop\n\ngo 1.22\n",
		"main.go":           "package main\n\nimport \"example.com/shop/store\"\n\nfunc main() { store.Open() }\n",
		"store/store.go":    "package store\n\nfunc Open() {}\n",
		"store/sql/sql.go":  "package sql\n",
		"store/sql/sql2.go": "package sql\n",
	} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, stderr, code := runCLI(t, root, "init"); code != 0 {
		t.Fatalf("init exited %d: %s", code, stderr)
	}
	return root
}

// The draft is made from the files alone and printing it changes nothing.
func TestArchitectureCreatePrintsTheStructureDraft(t *testing.T) {
	root := structureProject(t)
	stdout, stderr, code := runCLI(t, root, "architecture", "create")
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{"Structure-only architecture draft: 3 parts, drafted from the code with no model", "Grouping: 3 parts; the largest (store-sql) holds 50% of the source files; 100% of the uses between directories cross a part boundary",
		"root       * (1 files)  uses store", "store      store/* (1 files)", "store-sql  store/sql (2 files)", "Printed only"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("missing %q in\n%s", want, stdout)
		}
	}
	stdout, _, code = runCLI(t, root, "--json", "architecture", "create")
	var draft app.StructureDraft
	if code != 0 || json.Unmarshal([]byte(stdout), &draft) != nil {
		t.Fatalf("json exit %d: %q", code, stdout)
	}
	if draft.Parts != 3 || draft.Registered || draft.Digest == "" || draft.Contract.Compiled == nil || !archconform.StructureOnly(draft.Contract) || draft.Status == archconform.Drifted {
		t.Fatalf("draft = %+v", draft)
	}
	again, _, _ := runCLI(t, root, "--json", "architecture", "create")
	if again != stdout {
		t.Fatalf("a second run gave another draft:\n%s\n%s", stdout, again)
	}
	if _, _, code = runCLI(t, root, "architecture", "create", "extra"); code != 2 {
		t.Fatalf("an extra argument exited %d", code)
	}
}
