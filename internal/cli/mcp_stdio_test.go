package cli

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/statepath"
	"golang.org/x/sys/unix"
)

const mcpDiscovery = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"codex-mcp-client"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
`

func TestMCPDiscoveryWithLiveOwner(t *testing.T) {
	root := cliRepo(t).Path()
	layout, err := app.BootstrapWithOptions(t.Context(), root, app.BootstrapOptions{DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := app.OpenWithOptions(t.Context(), root, app.Options{RequireLifecycleOwner: true, DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	db, err := sql.Open("sqlite", layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(t.Context(), "ROLLBACK")
	index := filepath.Join(layout.RuntimeDir, "knowledge", "index-v1.db")
	for _, args := range [][]string{{"mcp", "serve", "--stdio"}, {"mcp", "stdio"}} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		var stdout, stderr bytes.Buffer
		start := time.Now()
		code := Execute(ctx, root, args, strings.NewReader(mcpDiscovery), &stdout, &stderr)
		cancel()
		elapsed := time.Since(start)
		t.Logf("%v discovery and shutdown took %v (%d response bytes)", args, elapsed, stdout.Len())
		if code != 0 || !strings.Contains(stdout.String(), `"serverInfo"`) || !strings.Contains(stdout.String(), `"tools":[`) || bytes.Count(stdout.Bytes(), []byte{'\n'}) != 2 {
			t.Fatalf("%v discovery exited %d: stdout=%q stderr=%q", args, code, stdout.String(), stderr.String())
		}
		if elapsed > 3*time.Second {
			t.Fatalf("%v waited %v for a SQLite writer during discovery or shutdown", args, elapsed)
		}
		if _, err := os.Stat(index); !os.IsNotExist(err) {
			t.Fatalf("%v ran source indexing during MCP discovery: %v", args, err)
		}
		if !owner.IsLifecycleOwner() {
			t.Fatal("MCP discovery changed lifecycle ownership")
		}
	}
}

func TestMCPDiscoveryCancelsGitConfigRead(t *testing.T) {
	root := cliRepo(t).Path()
	if _, err := app.Bootstrap(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	// A FIFO with no data stands in for a Git config read that never returns.
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := unix.Mkfifo(config, 0600); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(config, os.O_RDWR|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	defer os.Remove(config)
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	done := make(chan string, 1)
	go func() {
		var stdout, stderr bytes.Buffer
		Execute(ctx, root, []string{"mcp", "serve", "--stdio"}, strings.NewReader(mcpDiscovery), &stdout, &stderr)
		done <- stdout.String() + stderr.String()
	}()
	select {
	case output := <-done:
		if !strings.Contains(output, "context deadline exceeded") || strings.Contains(output, "serverInfo") {
			t.Fatalf("hung Git read did not cancel MCP startup: %s", output)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("MCP discovery did not cancel its Git command")
	}
}

func TestMCPDiscoveryFailsWithinBudgetWhenSQLiteIsLocked(t *testing.T) {
	root := cliRepo(t).Path()
	layout, err := app.Bootstrap(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", layout.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// Exclusive rollback-mode transactions block even readers. Ordinary WAL
	// writers do not reproduce that condition.
	for _, stmt := range []string{"PRAGMA journal_mode=DELETE", "BEGIN EXCLUSIVE"} {
		if _, err := conn.ExecContext(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	var stdout, stderr bytes.Buffer
	if code := Execute(t.Context(), root, []string{"mcp", "serve", "--stdio"}, strings.NewReader(mcpDiscovery), &stdout, &stderr); code == 0 || stdout.Len() != 0 {
		t.Fatalf("locked MCP discovery exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if elapsed := time.Since(start); elapsed > stdioMCPStartupTimeout+2*time.Second || !strings.Contains(stderr.String(), "database is locked") && !strings.Contains(stderr.String(), "deadline exceeded") {
		t.Fatalf("locked MCP initialization took %v: %s", elapsed, stderr.String())
	}
	if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if code := Execute(t.Context(), root, []string{"mcp", "serve", "--stdio"}, strings.NewReader(mcpDiscovery), &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), `"tools":[`) {
		t.Fatalf("MCP restart exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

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
