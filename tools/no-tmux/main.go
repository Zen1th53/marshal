// no-tmux checks that nothing in the repository uses tmux: no product code, no
// test and no developer tool, whatever edition or system it is built for. It
// reads Go source and changes nothing.
//
// Naming tmux stays allowed: workers are kept away from the owner's own tmux,
// the saved records of earlier versions are read, and Marshal draws well inside
// a tmux the owner started. Running it, or importing a package that does, is not.
package main

import (
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const module = "github.com/Zen1th53/marshal/"

// skipped directories hold the stand-in that proves nothing calls tmux, and
// this check with its planted examples.
var skipped = map[string]bool{
	"internal/testutil/tmuxshim": true,
	"tools/no-tmux":              true,
}

// ordinary words are tmux commands too; they count only after the program name.
var ordinary = map[string]bool{"new-session": true, "source-file": true}

var commandWords = wordSet(`
	attach-session bind-key break-pane capture-pane copy-mode delete-buffer
	detach-client display-menu display-message display-popup has-session
	if-shell join-pane kill-pane kill-server kill-session kill-window
	link-window list-buffers list-clients list-keys list-panes list-sessions
	list-windows load-buffer move-pane move-window new-session new-window
	paste-buffer pipe-pane refresh-client rename-session rename-window
	resize-pane resize-window respawn-pane respawn-window run-shell
	save-buffer select-layout select-pane select-window send-keys
	send-prefix set-buffer set-environment set-hook set-option
	set-window-option show-buffer show-environment show-hooks show-options
	show-window-options source-file split-window start-server swap-pane
	swap-window switch-client unbind-key unlink-window`)

func wordSet(s string) map[string]bool {
	set := map[string]bool{}
	for _, w := range strings.Fields(s) {
		set[w] = true
	}
	return set
}

// uses says how one Go file uses tmux, or returns nil.
func uses(name string, src []byte) ([]string, error) {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	found := map[string]bool{}
	for _, spec := range file.Imports {
		imported, _ := strconv.Unquote(spec.Path.Value)
		if strings.HasPrefix(imported+"/", module+"internal/tmux/") {
			found["imports "+strings.TrimPrefix(imported, module)] = true
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				text, _ := strconv.Unquote(n.Value)
				if word := commandWord(text); word != "" {
					found["names the tmux command "+word] = true
				}
			}
		case *ast.CallExpr:
			if runsTmux(n) {
				found["runs tmux"] = true
			}
		}
		return true
	})
	var out []string
	for use := range found {
		out = append(out, use)
	}
	sort.Strings(out)
	return out, nil
}

// commandWord returns the tmux command that begins a line of text, with or
// without the program name in front. A command mentioned inside a sentence is
// prose, not a use.
func commandWord(text string) string {
	for line := range strings.SplitSeq(text, "\n") {
		fields := strings.Fields(line)
		named := len(fields) > 1 && fields[0] == "tmux"
		if named {
			fields = fields[1:]
		}
		if len(fields) > 0 && commandWords[fields[0]] && (named || !ordinary[fields[0]]) {
			return fields[0]
		}
	}
	return ""
}

// runsTmux reports a call such as exec.Command("tmux", …) or
// exec.LookPath("/usr/bin/tmux").
func runsTmux(call *ast.CallExpr) bool {
	fn, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "Command" && fn.Sel.Name != "CommandContext" && fn.Sel.Name != "LookPath" {
		return false
	}
	for i, arg := range call.Args {
		if lit, ok := arg.(*ast.BasicLit); ok && i < 2 && lit.Kind == token.STRING {
			if text, _ := strconv.Unquote(lit.Value); path.Base(text) == "tmux" {
				return true
			}
		}
	}
	return false
}

// check returns one line for each Go file under root that uses tmux, and how
// many files it read.
func check(root string) (problems []string, files int, err error) {
	err = filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			hidden := rel != "." && strings.HasPrefix(d.Name(), ".")
			if skipped[rel] || hidden || d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			if rel == "internal/tmux" {
				problems = append(problems, "internal/tmux is back; Marshal works without tmux")
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		files++
		how, err := uses(rel, src)
		if len(how) > 0 {
			problems = append(problems, fmt.Sprintf("%s uses tmux (%s); do it without tmux", rel, strings.Join(how, ", ")))
		}
		return err
	})
	return problems, files, err
}

func run(root string, out io.Writer) error {
	problems, files, err := check(root)
	if err != nil {
		return err
	}
	if files == 0 {
		return fmt.Errorf("no Go file under %s", root)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, "\n"))
	}
	fmt.Fprintf(out, "%d Go files read; none uses tmux\n", files)
	return nil
}

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()
	if err := run(*root, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
