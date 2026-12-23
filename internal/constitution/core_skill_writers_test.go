package constitution_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// coreLists are the lists of core file names in other packages.
var coreLists = []string{"defaultProjectFiles", "initFiles", "OwnedFiles"}

var writingCalls = []string{"WriteFile", "Create", "CreateTemp", "OpenFile", "Rename", "Link", "Symlink", "Truncate"}

// Files that name a core skill and also write files, with what they write.
var knownWriters = map[string]string{
	"internal/app/project_defaults.go": "creates a missing copy in a new project, from the bytes in the binary, and never replaces one",
	"internal/cli/init_project.go":     "adds Marshal's folder to the repository's own exclude file",
	"internal/legal/export.go":         "writes the archive of legal texts where the owner asked for it",
	"internal/startup/probe.go":        "makes an empty file of its own to see whether the folder can be written",
}

// Core skills change only with a release: no tool that an agent can call names
// one, and no other code that names one writes files.
func TestNoToolWritesACoreSkill(t *testing.T) {
	root := filepath.Join("..", "..")
	var parsed, naming int
	writers := map[string]bool{}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			parsed++
			named, writes := usesCoreSkill(file)
			if !named {
				return nil
			}
			naming++
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			name = filepath.ToSlash(name)
			if strings.HasPrefix(name, "internal/mcp/") || strings.HasPrefix(name, "internal/proposalmcp/") || strings.HasPrefix(name, "internal/sessionmcp/") {
				t.Errorf("%s: a tool for agents names a core skill", name)
			}
			if writes {
				writers[name] = true
				if knownWriters[name] == "" {
					t.Errorf("%s names a core skill and writes files: nothing may write one after the setup of a project", name)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if parsed < 100 || naming < 5 {
		t.Fatalf("%d files read, %d of them name a core skill: this test looks in the wrong place", parsed, naming)
	}
	for name := range knownWriters {
		if !writers[name] {
			t.Errorf("%s is listed as a writer and is none any more", name)
		}
	}
}

func usesCoreSkill(file *ast.File) (named, writes bool) {
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.Ident:
			named = named || slices.Contains(coreLists, n.Name)
		case *ast.SelectorExpr:
			if pkg, ok := n.X.(*ast.Ident); ok && pkg.Name == "constitution" && slices.Contains([]string{
				"CoreMarshalProtocol", "CoreManualProtocol", "CoreCapabilities", "CorePackVersion", "CoreRuntimeVersion", "CoreEGMLock",
			}, n.Sel.Name) {
				named = true
			}
		case *ast.BasicLit:
			for _, skill := range constitution.CoreSkills() {
				named = named || skill.File && n.Kind == token.STRING && strings.Contains(n.Value, skill.Name)
			}
		case *ast.CallExpr:
			if call, ok := n.Fun.(*ast.SelectorExpr); ok && slices.Contains(writingCalls, call.Sel.Name) {
				if pkg, ok := call.X.(*ast.Ident); ok && (pkg.Name == "os" || pkg.Name == "unix" || pkg.Name == "syscall") {
					writes = true
				}
			}
		}
		return true
	})
	return named, writes
}

// No setting stands for a core skill, by its key or by a key made up for it.
func TestNoSettingWritesACoreSkill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	for _, skill := range constitution.CoreSkills() {
		for _, key := range []string{skill.Name, strings.ToLower(skill.Name), "core-skill:" + skill.Name} {
			if r, ok := settingscatalog.Registered(key); ok {
				t.Errorf("%q is the setting %+v", key, r)
			}
			if _, err := settingscatalog.ApplyPreference(path, key, "changed", "owner", 0); err == nil {
				t.Errorf("%q was saved as a setting", key)
			}
		}
	}
	if _, err := settingscatalog.ReadPreferences(path); err != nil {
		t.Fatal(err)
	}
	for _, r := range settingscatalog.Registry() {
		for _, skill := range constitution.CoreSkills() {
			if strings.EqualFold(r.Key, skill.Name) {
				t.Errorf("the setting %q has the name of a core skill", r.Key)
			}
		}
	}
}
