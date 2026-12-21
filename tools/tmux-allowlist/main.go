// tmux-allowlist checks that no new production file starts to use tmux. The
// files that use it today are listed in files.txt, and the list only shrinks:
// an unlisted file that uses tmux fails the check, and so does a listed file
// that no longer does. It reads source files and changes nothing.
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
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	listFile    = "tools/tmux-allowlist/files.txt"
	tmuxPackage = "github.com/Zen1th53/marshal/internal/tmux"
)

// scanned holds the production source. Developer tools are not part of the
// product and are left out.
var scanned = []string{"internal", "cmd"}

// skipped directories are the tmux package itself and the stand-in tmux that
// tests put on PATH.
var skipped = map[string]bool{
	"internal/tmux":              true,
	"internal/testutil/tmuxshim": true,
}

// notTmux names files where a command word means something else. A file here
// is still checked for every other kind of use.
var notTmux = map[string]string{
	"internal/testutil/processcheck/process.go": "new-session", // a child in its own process session
}

// seams are the names through which code reaches tmux without importing the
// package: the injected command runner, and the record of live tmux panes.
var seams = map[string]bool{
	"chatRunner":      true,
	"activeTmuxAgent": true,
	"tmuxActiveWins":  true,
}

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
		path, _ := strconv.Unquote(spec.Path.Value)
		if path == tmuxPackage || strings.HasPrefix(path, tmuxPackage+"/") {
			found["imports "+strings.TrimPrefix(path, "github.com/Zen1th53/marshal/")] = true
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if seams[n.Name] {
				found["uses "+n.Name] = true
			}
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				text, _ := strconv.Unquote(n.Value)
				if word := commandWord(text); word != "" && notTmux[name] != word {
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
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 1 && fields[0] == "tmux" {
			fields = fields[1:]
		}
		if len(fields) > 0 && commandWords[fields[0]] {
			return fields[0]
		}
	}
	return ""
}

// runsTmux reports a call such as exec.Command("tmux", …) or
// exec.LookPath("tmux").
func runsTmux(call *ast.CallExpr) bool {
	fn, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "Command" && fn.Sel.Name != "CommandContext" && fn.Sel.Name != "LookPath" {
		return false
	}
	for i, arg := range call.Args {
		if lit, ok := arg.(*ast.BasicLit); ok && i < 2 && lit.Value == `"tmux"` {
			return true
		}
	}
	return false
}

// scan returns every production file under root that uses tmux, whatever
// edition or system it is built for.
func scan(root string) (map[string][]string, error) {
	found := map[string][]string{}
	for _, dir := range scanned {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if d.IsDir() {
				if skipped[rel] || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			how, err := uses(rel, src)
			if len(how) > 0 {
				found[rel] = how
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

func readList(r io.Reader) ([]string, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if len(files) > 0 && files[len(files)-1] >= line {
			return nil, fmt.Errorf("%s: %s is repeated or out of order", listFile, line)
		}
		files = append(files, line)
	}
	return files, nil
}

// check compares the files that use tmux with the list and returns one line
// per difference.
func check(found map[string][]string, list []string) []string {
	var problems []string
	listed := map[string]bool{}
	for _, file := range list {
		listed[file] = true
		if found[file] == nil {
			problems = append(problems, fmt.Sprintf("%s no longer uses tmux; remove it from %s", file, listFile))
		}
	}
	for file, how := range found {
		if !listed[file] {
			problems = append(problems, fmt.Sprintf("%s is a new use of tmux (%s); do it without tmux", file, strings.Join(how, ", ")))
		}
	}
	sort.Strings(problems)
	return problems
}

func run(root string, list bool, out io.Writer) error {
	found, err := scan(root)
	if err != nil {
		return err
	}
	if list {
		var files []string
		for file := range found {
			files = append(files, file)
		}
		sort.Strings(files)
		for _, file := range files {
			fmt.Fprintf(out, "%s: %s\n", file, strings.Join(found[file], ", "))
		}
		return nil
	}
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(listFile)))
	if err != nil {
		return err
	}
	defer f.Close()
	allowed, err := readList(f)
	if err != nil {
		return err
	}
	if problems := check(found, allowed); len(problems) > 0 {
		return fmt.Errorf("%s", strings.Join(problems, "\n"))
	}
	fmt.Fprintf(out, "%d production files use tmux; none is new\n", len(found))
	return nil
}

func main() {
	root := flag.String("root", ".", "repository root")
	list := flag.Bool("list", false, "print every file that uses tmux and how, without comparing")
	flag.Parse()
	if err := run(*root, *list, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
