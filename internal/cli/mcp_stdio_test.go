package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/statepath"
)

func TestMCPServeRestoresStatePermissions(t *testing.T) {
	root := cliRepo(t).Path()
	layout, err := app.Bootstrap(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	for path, mode := range map[string]os.FileMode{layout.RuntimeDir: 0o755, layout.Database: 0o644} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	input := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}` + "\n")
	var stdout, stderr bytes.Buffer
	code := Execute(t.Context(), root, []string{"mcp", "serve", "--stdio"}, input, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), `"serverInfo"`) {
		t.Fatalf("mcp serve exit = %d, stdout = %q, stderr = %q", code, stdout.String(), stderr.String())
	}
	if want := "Marshal's state folder was readable by others; restored 2 entries to owner-only: .marshal, .marshal/state.db.\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
	for path, want := range map[string]os.FileMode{layout.RuntimeDir: 0o700, layout.Database: 0o600} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %04o, want %04o", path, got, want)
		}
	}
}

func TestMCPServePrintsStartupRefusal(t *testing.T) {
	root := cliRepo(t).Path()
	if err := os.Symlink(t.TempDir(), statepath.Path(root)); err != nil {
		t.Fatal(err)
	}
	for _, flags := range [][]string{nil, {"--json"}} {
		var stdout, stderr bytes.Buffer
		args := append([]string{"mcp", "serve", "--stdio"}, flags...)
		code := Execute(t.Context(), root, args, strings.NewReader(""), &stdout, &stderr)
		if code == 0 || !strings.Contains(stderr.String(), "state namespace is not a real directory") || strings.Count(stderr.String(), "\n") != 1 {
			t.Fatalf("args = %v, exit = %d, stderr = %q", args, code, stderr.String())
		}
	}
}
