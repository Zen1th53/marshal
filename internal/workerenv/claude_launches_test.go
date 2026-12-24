package workerenv_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Every place in the code that starts Claude Code for one turn names the tool
// servers it may load and keeps the services of the owner's account out. A new
// place that forgets it fails here.
func TestEveryClaudeLaunchNamesItsServers(t *testing.T) {
	// Flags of Claude Code that no other provider has.
	claudeOnly := []string{"--permission-mode", "--permission-prompts", "--permission-prompt-tool", "--input-format", "--restricted", "--strict-mcp-config"}
	// The arguments of a conversation; its launch adds the servers.
	conversation := filepath.Join("chattransport", "claude.go")

	// The adapter of the tests starts their scripts, never Claude Code.
	standIn := filepath.Join("..", "chattransport", "acp", "acptest")

	launches := map[string]int{}
	root := ".."
	services := map[string]bool{} // folders that name the switch for the services
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if path == standIn {
			return filepath.SkipDir
		}
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(source), "workerenv.NoClaudeServices") {
			services[filepath.Dir(path)] = true
		}
		if !strings.Contains(string(source), `"--output-format"`) {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, source, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			list, ok := n.(*ast.CompositeLit)
			if !ok {
				return true
			}
			var words []string
			for _, e := range list.Elts {
				if text, ok := e.(*ast.BasicLit); ok && text.Kind == token.STRING {
					word, _ := strconv.Unquote(text.Value)
					words = append(words, word)
				}
			}
			if !slices.Contains(words, "-p") || !slices.Contains(words, "--output-format") || !slices.ContainsFunc(claudeOnly, func(flag string) bool { return slices.Contains(words, flag) }) {
				return true
			}
			name, _ := filepath.Rel(root, path)
			launches[name]++
			if name != conversation && !slices.Contains(words, "--strict-mcp-config") {
				t.Errorf("%s starts Claude Code with every server of the owner: %q", name, words)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(launches) < 5 {
		t.Fatalf("found only %d places that start Claude Code: %v", len(launches), launches)
	}
	for name := range launches {
		if name != conversation && !services[filepath.Dir(filepath.Join(root, name))] {
			t.Errorf("%s leaves the services of the owner's account on", name)
		}
	}
}
