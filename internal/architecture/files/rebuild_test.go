package files

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDeepSourceScan(t *testing.T) {
	root := t.TempDir()
	const dir = "packages/svelte/tests/hydration/samples/rich-select"
	sample := filepath.Join(root, dir)
	if err := os.MkdirAll(sample, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("testdata/main.svelte")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sample, "main.svelte"), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(sample, filepath.Join(root, "alias")); err != nil {
		t.Skip(err)
	}
	tree, err := Folder(t.Context(), root)
	if err != nil || len(tree.Files) != 1 {
		t.Fatal(tree, err)
	}
	paths := []string{dir + "/main.svelte", "alias/main.svelte", dir + "/main.svelte"}
	var read []bool
	err = tree.Each(t.Context(), paths, func(p string, b []byte, problem string) {
		read = append(read, problem == "" && string(b) == string(data))
	})
	if err != nil || !slices.Equal(read, []bool{true, false, true}) {
		t.Fatal(read, err)
	}
}
