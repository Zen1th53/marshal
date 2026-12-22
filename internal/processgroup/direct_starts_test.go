package processgroup

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// directStarts lists every place that starts a process without the starter
// thread and does not wait for it on the spot, with the reason. Commands run
// with Run, Output or CombinedOutput are waited for by their caller and are not
// listed.
var directStarts = map[string]string{
	"internal/app/architecture_cites_extreme.go architectureBlobLines":     "git, read to its end on the spot",
	"internal/archtree/archtree.go visitBlobs":                             "git, read to its end on the spot",
	"internal/browser/open.go Open":                                        "hands a link to the user's browser, which must outlive Marshal",
	"internal/cli/serve_start.go ensureServe":                              "starts the host itself, which must outlive the terminal",
	"internal/codeevidence/materialize.go openCatFile":                     "git, stopped by the reader that opened it",
	"internal/execution/workspace_files.go gitFiles":                       "git, read to its end on the spot",
	"internal/processgroup/parent_unix.go superviseGroup":                  "a supervisor starts its one child; its own thread lasts",
	"internal/processgroup/process_linux.go superviseUntil":                "a supervisor starts its one child; its own thread lasts",
	"internal/processgroup/starter.go Start":                               "the starter thread",
	"internal/testutil/ptyharness/harness.go start":                        "test support",
	"internal/tmux/control.go startClient":                                 "tmux control client, removed together with tmux",
	"internal/worker/honeypot.go Check":                                    "git, read to its end on the spot",
	"internal/workerlaunch/socket_supervisor_linux.go runWorkerSupervisor": "a supervisor starts its one child; its own thread lasts",
	"internal/app/egress.go startRunEgress":                                "not a process: the network proxy of a run",
}

func TestEveryDirectStartHasAReason(t *testing.T) {
	root := filepath.Join("..", "..")
	found := map[string]bool{}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() && entry.Name() == "testdata" {
				return filepath.SkipDir
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				where := filepath.ToSlash(name)
				if fn, ok := decl.(*ast.FuncDecl); ok {
					where += " " + fn.Name.Name
				}
				ast.Inspect(decl, func(node ast.Node) bool {
					if call, ok := node.(*ast.CallExpr); ok && startsProcess(call) {
						found[where] = true
					}
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for where := range found {
		if directStarts[where] == "" {
			t.Errorf("%s starts a process directly. Use processgroup.Start, or add it here with the reason.", where)
		}
	}
	for where := range directStarts {
		if !found[where] {
			t.Errorf("%s starts nothing any more; remove it from the list", where)
		}
	}
}

func startsProcess(call *ast.CallExpr) bool {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	switch selector.Sel.Name {
	case "Start": // exec.Cmd's takes no arguments
		return len(call.Args) == 0
	case "StartProcess", "ForkExec":
		return true
	}
	return false
}
