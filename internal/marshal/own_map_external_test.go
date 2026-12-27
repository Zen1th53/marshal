//go:build external

package marshal

import (
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The map of a real project of over a thousand files: this repository itself, as far as it is
// Go. The engine groups the files by their folders, names three lines that the code does not have
// and forgets two files. The lines of the map are the imports of the code, not one more or less.
func TestMapOfThisRepository(t *testing.T) {
	const module = "github.com/Zen1th53/marshal/"
	top, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, below := range []string{"cmd", "internal", "tools"} {
		err := filepath.WalkDir(filepath.Join(top, below), func(file string, e os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if e.IsDir() && e.Name() == "testdata" { // projects of their own, which Go leaves out too
				return filepath.SkipDir
			}
			if !e.IsDir() && path.Ext(file) == ".go" {
				data, err := os.ReadFile(file)
				if err != nil {
					return err
				}
				name, _ := filepath.Rel(top, file)
				files[filepath.ToSlash(name)] = string(data)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	mod, err := os.ReadFile(filepath.Join(top, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}

	// No claim covers cmd/marshal/main.go and go.mod: these two the engine forgot.
	claims := map[string]string{"treecheck": "tools/treecheck/", "deadcheck": "tools/deadcheck/"}
	partOf := func(file string) string {
		parts := strings.Split(file, "/")
		if parts[0] == "cmd" {
			return "cmd"
		}
		return parts[1]
	}
	var want []string
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if parts := strings.Split(name, "/"); parts[0] == "internal" {
			claims[parts[1]] = "internal/" + parts[1] + "/"
		}
		read, err := parser.ParseFile(token.NewFileSet(), name, files[name], parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range read.Imports {
			to, _ := strconv.Unquote(one.Path.Value)
			if to, ours := strings.CutPrefix(to, module); ours {
				if line := partOf(name) + ">" + partOf(to+"/x.go"); partOf(name) != partOf(to+"/x.go") && !slices.Contains(want, line) {
					want = append(want, line)
				}
			}
		}
	}
	slices.Sort(want)
	if len(files) < 900 || len(claims) != 13 || len(want) < 11 {
		t.Fatalf("%d files, %d parts, %d lines", len(files), len(claims), len(want))
	}
	files["go.mod"] = string(mod)
	w := plant(t, files)
	t.Setenv("MARSHAL_PLAYED_ENGINE", draws(t, claims, `{"from":"web","to":"terminal","label":"shows the same"}`,
		`{"from":"settings","to":"engines","label":"names them"}`, `{"from":"treecheck","to":"marshal","label":"checks it"}`))
	w.restart()
	w.onMap("create", nil)
	s := w.sheet("the map", func(s sheet) bool { return len(s.Parts) >= len(claims) })
	got, stated := s.drawn()
	for i, l := range got { // a forgotten file stands in a part that is named by a number
		if from, to, _ := strings.Cut(l, ">"); strings.HasPrefix(from, "folder-") {
			got[i] = "cmd>" + to
		}
	}
	in := 0
	for _, p := range s.Parts {
		in += p.File_count
	}
	t.Logf("%d files in %d parts, %d lines", in, len(s.Parts), len(got))
	code := len(files) - 1 // go.mod is no code, so nothing is drawn for it
	if in != code || len(stated) != 0 || len(s.Parts) != len(claims)+1 {
		t.Errorf("%d of %d files, only named %v", in, code, stated)
	}
	w.sameLines("lines between the parts", got, want)
}
