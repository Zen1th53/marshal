//go:build linux || darwin

package tmuxshim

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestMain(m *testing.M) { os.Exit(Main(m)) }

const guardChildEnv = "MARSHAL_TEST_GUARD_CHILD"

// TestGuardChild is what the guarded process of TestMainFailsAfterACall runs.
func TestGuardChild(t *testing.T) {
	mode := os.Getenv(guardChildEnv)
	if mode == "" {
		t.Skip("only runs as a child process")
	}
	for _, name := range []string{"TMUX", "TMUX_PANE"} {
		if value, ok := os.LookupEnv(name); ok {
			t.Errorf("%s=%q reached the tests", name, value)
		}
	}
	dir := os.Getenv("TMUX_TMPDIR")
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 || dir == "/somewhere" {
		t.Errorf("TMUX_TMPDIR %q is not a private directory: %v", dir, err)
	}
	if mode == "call" {
		// The caller ignores the failure, as a careless test would.
		_ = exec.Command("/bin/sh", "-c", "tmux list-sessions").Run()
	}
}

func TestMainFailsAfterACall(t *testing.T) {
	for _, tc := range []struct {
		mode string
		code int
	}{{"quiet", 0}, {"call", 1}} {
		t.Run(tc.mode, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestGuardChild$", "-test.v")
			cmd.Env = append(os.Environ(), guardChildEnv+"="+tc.mode, "TMUX=/somewhere/default,1,0", "TMUX_PANE=%1", "TMUX_TMPDIR=/somewhere")
			out, err := cmd.CombinedOutput()
			code := 0
			if err != nil {
				code = exitCode(err)
			}
			if code != tc.code || !strings.Contains(string(out), "--- PASS: TestGuardChild") {
				t.Fatalf("exit %d, want %d with the test itself passing:\n%s", code, tc.code, out)
			}
			if named := strings.Contains(string(out), `tmux was called: tmux ["list-sessions"]`); named != (tc.mode == "call") {
				t.Fatalf("the call was named: %v\n%s", named, out)
			}
		})
	}
}

// guarded packages have no test that needs tmux.
var guarded = []string{"app", "cli", "integration", "mcp", "permission", "tui", "workerlaunch"}

func TestGuardedPackagesDoNotLookForTmux(t *testing.T) {
	for _, name := range guarded {
		files, err := filepath.Glob(filepath.Join("..", "..", name, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no source of %s: %v", name, err)
		}
		usesMain := false
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, use := range tmuxLookups(t, file, src) {
				t.Errorf("%s %s", file, use)
			}
			usesMain = usesMain || strings.Contains(string(src), "tmuxshim.Main(m)")
		}
		if !usesMain {
			t.Errorf("%s does not run its tests under the guard", name)
		}
	}
}

// tmuxLookups reads a file whatever its build tags are.
func tmuxLookups(t *testing.T, name string, src []byte) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, spec := range file.Imports {
		path, _ := strconv.Unquote(spec.Path.Value)
		if strings.Contains(path+"/", "/internal/tmux/") {
			found = append(found, "imports "+path)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		callee, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		program := 0
		switch callee.Sel.Name {
		case "LookPath", "Command":
		case "CommandContext":
			program = 1
		default:
			return true
		}
		if len(call.Args) <= program {
			return true
		}
		if lit, ok := call.Args[program].(*ast.BasicLit); ok && lit.Kind == token.STRING {
			if value, _ := strconv.Unquote(lit.Value); filepath.Base(value) == "tmux" {
				found = append(found, "looks for tmux")
			}
		}
		return true
	})
	return found
}

func TestTmuxLookupsAreSeen(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`import _ "example.org/x/internal/tmux/tmuxtest"`, "imports example.org/x/internal/tmux/tmuxtest"},
		{`import _ "example.org/x/internal/tmux"`, "imports example.org/x/internal/tmux"},
		{`import _ "example.org/x/internal/testutil/tmuxshim"`, ""},
		{`var _, _ = exec.LookPath("tmux")`, "looks for tmux"},
		{`var _ = exec.Command("/usr/bin/tmux", "-V")`, "looks for tmux"},
		{`var _ = exec.CommandContext(ctx, "tmux")`, "looks for tmux"},
		{`var _ = filepath.Join(dir, "tmux")`, ""},
	} {
		got := strings.Join(tmuxLookups(t, "p.go", []byte("//go:build governed\n\npackage p\n"+tc.src+"\n")), "; ")
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.src, got, tc.want)
		}
	}
}
