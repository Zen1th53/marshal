package auth

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// looseStateTree builds a state folder the way `chmod -R go+rwX .marshal`
// leaves one: every folder 0777, every file 0666, a read-only artifact 0444,
// an executable 0777, plus a symlink and a hard link that point outside it.
func looseStateTree(t *testing.T) (dir, outside string) {
	t.Helper()
	root := t.TempDir()
	dir = filepath.Join(root, ".marshal")
	outside = filepath.Join(root, "outside")
	for _, d := range []string{dir, outside, filepath.Join(dir, "knowledge"), filepath.Join(dir, "architecture", "review"), filepath.Join(dir, "briefing", "claude-1"), filepath.Join(dir, "runtime"), filepath.Join(dir, "worktrees", "task-1"), filepath.Join(dir, "branches", "T1"), filepath.Join(dir, "checkpoints", "cp-1")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]os.FileMode{
		"state.db":                          0o666,
		"knowledge/index-v1.db":             0o666,
		"knowledge/index-v1.db-wal":         0o666,
		"architecture/review/state.json":    0o666,
		"briefing/claude-1/claude_mcp.json": 0o666,
		"runtime/control-centre-binary":     0o777,
		"artifact-read-only":                0o444,
		"worktrees/task-1/main.go":          0o644,
		"branches/T1/run.sh":                0o755,
		"checkpoints/cp-1/notes.txt":        0o644,
	}
	for name, mode := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(outside, "secret")
	if err := os.WriteFile(target, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "runtime", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "linked-folder")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(target, filepath.Join(dir, "runtime", "hard")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dir, filepath.Join(dir, "knowledge"), filepath.Join(dir, "architecture"), filepath.Join(dir, "architecture", "review"), filepath.Join(dir, "briefing"), filepath.Join(dir, "briefing", "claude-1"), filepath.Join(dir, "runtime"), filepath.Join(dir, "worktrees"), filepath.Join(dir, "worktrees", "task-1"), filepath.Join(dir, "branches"), filepath.Join(dir, "checkpoints"), outside} {
		if err := os.Chmod(d, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	return dir, outside
}

// A restart after `chmod -R go+rwX .marshal` makes every entry the readers
// check private again, not only the folder and state.db: the knowledge
// index and the architecture review refused the rest, so the MCP tools
// failed and the architecture card vanished.
func TestRepairStatePermissionsWholeTree(t *testing.T) {
	dir, outside := looseStateTree(t)

	found, err := InspectStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".", "state.db", "knowledge", "knowledge/index-v1.db", "architecture/review/state.json", "briefing/claude-1/claude_mcp.json", "runtime/control-centre-binary", "worktrees"} {
		if !slices.Contains(found.Loose, want) {
			t.Errorf("inspect did not find %s: %v", want, found.Loose)
		}
	}
	if found.Fixed || found.Changed() {
		t.Fatal("inspect claims to have fixed something")
	}
	assertStateMode(t, filepath.Join(dir, "knowledge"), 0o777) // inspect changes nothing
	if !slices.Contains(found.Left, "runtime/hard") {
		t.Errorf("inspect did not name the hard link it leaves: %v", found.Left)
	}

	report, err := RepairStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Changed() {
		t.Fatal("repair changed nothing")
	}
	for path, want := range map[string]os.FileMode{
		".":                                 0o700,
		"state.db":                          0o600,
		"knowledge":                         0o700,
		"knowledge/index-v1.db":             0o600,
		"knowledge/index-v1.db-wal":         0o600,
		"architecture":                      0o700,
		"architecture/review":               0o700,
		"architecture/review/state.json":    0o600,
		"briefing/claude-1":                 0o700,
		"briefing/claude-1/claude_mcp.json": 0o600,
		"runtime/control-centre-binary":     0o700,
		"artifact-read-only":                0o400,
		"worktrees":                         0o700,
		// Worktree checkouts are the project's own files.
		"worktrees/task-1":         0o777,
		"worktrees/task-1/main.go": 0o644,
		// Task checkouts reach the project at merge, and a checkpoint's
		// digest covers its files' modes: the folders close, the files keep.
		"branches":                   0o700,
		"branches/T1/run.sh":         0o755,
		"checkpoints":                0o700,
		"checkpoints/cp-1/notes.txt": 0o644,
	} {
		assertStateMode(t, filepath.Join(dir, path), want)
	}
	// Nothing outside the folder changed through a link.
	assertStateMode(t, outside, 0o777)
	assertStateMode(t, filepath.Join(outside, "secret"), 0o644)
	if !slices.Contains(report.Left, "runtime/hard") {
		t.Errorf("repair did not name the hard link it left: %v", report.Left)
	}
	note := report.Notice(".marshal")
	if !strings.Contains(note, "restored") || !strings.Contains(note, "restored 17 entries") || !strings.Contains(note, ".marshal/runtime/hard") {
		t.Errorf("notice = %q", note)
	}

	again, err := RepairStatePermissions(dir)
	if err != nil || again.Changed() || len(again.Loose) != 0 {
		t.Fatalf("second repair = %+v, %v", again, err)
	}
	if got := again.Notice(".marshal"); strings.Contains(got, "restored") {
		t.Errorf("second notice claims a repair: %q", got)
	}
}

// A socket below the folder (a daemon's) is tightened like a file.
func TestRepairStatePermissionsSocket(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mx-perm-") // short enough for a socket path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Skip("unix socket unavailable:", err)
	}
	defer l.Close()
	if err := os.Chmod(sock, 0o777); err != nil {
		t.Fatal(err)
	}
	if _, err := RepairStatePermissions(dir); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(sock)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got&0o077 != 0 {
		t.Fatalf("socket mode = %04o, want owner-only", got)
	}
}

// A folder Marshal made with the usual 0755 inside a private state folder
// was never open to anyone: the repair tightens it without the notice that
// claims the state folder was readable by others, which showed on a fresh
// project's first start.
func TestRepairInsidePrivateFolderIsQuiet(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".marshal")
	if err := os.MkdirAll(filepath.Join(dir, "execution", "runs"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{filepath.Join(dir, "execution"), filepath.Join(dir, "execution", "runs")} {
		if err := os.Chmod(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	found, err := InspectStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if found.Exposed || !strings.Contains(found.Notice(".marshal"), "no other user can reach them") {
		t.Fatalf("inspect: exposed=%v notice %q", found.Exposed, found.Notice(".marshal"))
	}
	report, err := RepairStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Changed() || report.Exposed {
		t.Fatalf("repair = %+v", report)
	}
	if note := report.Notice(".marshal"); note != "" {
		t.Fatalf("a private folder's housekeeping produced a notice: %q", note)
	}
	assertStateMode(t, filepath.Join(dir, "execution", "runs"), 0o700)
}

// A tree whose folder alone was closed again after `chmod -R go+rwX` (what
// the 0.4.11 repair left) still holds entries others could write: that is
// reported, not tightened quietly.
func TestRepairHalfRepairedTreeIsReported(t *testing.T) {
	dir, _ := looseStateTree(t)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "state.db"), 0o600); err != nil {
		t.Fatal(err)
	}
	found, err := InspectStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !found.Exposed || !strings.Contains(found.Notice(".marshal"), "open to other users") {
		t.Fatalf("inspect: exposed=%v notice %q", found.Exposed, found.Notice(".marshal"))
	}
	report, err := RepairStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if note := report.Notice(".marshal"); !strings.Contains(note, "held entries open to others; restored") {
		t.Fatalf("repair notice = %q", note)
	}
	assertStateMode(t, filepath.Join(dir, "knowledge", "index-v1.db"), 0o600)
}
