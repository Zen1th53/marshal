package auth

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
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
		// Worktree checkouts are the project's own files: their modes stay,
		// but nobody else may write them (Git keeps no write bits).
		"worktrees/task-1":         0o755,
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
	if !strings.Contains(note, "restored") || !strings.Contains(note, "restored 18 entries") || !strings.Contains(note, ".marshal/runtime/hard") {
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
	// Exactly 0600, the mode doctor's socket row requires: clearing only
	// the group and other bits would leave 0700 and keep the launch blocked.
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("socket mode = %04o, want 0600", got)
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

// A state folder without its owner bits (0500) is not 0700: it is reported
// and repaired, although no other user can reach it.
func TestStateFolderModeMustBeExactly0700(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".marshal")
	if err := os.Mkdir(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	found, err := InspectStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if found.FolderMode != 0o500 || !slices.Equal(found.Loose, []string{"."}) || found.Exposed {
		t.Fatalf("inspect = %+v", found)
	}
	if notice := found.Notice(".marshal"); !strings.Contains(notice, "0500") {
		t.Fatalf("notice = %q", notice)
	}
	if _, err := RepairStatePermissions(dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("after repair: %v %v", info.Mode(), err)
	}
}

// What the walk could not inspect is named, never counted as private: an
// owned folder it cannot open, a folder past the depth limit and entries
// past the entry limit. A kept-mode folder is not walked on purpose and is
// not incomplete.
func TestStateWalkNamesWhatItDidNotInspect(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".marshal")
	closed := filepath.Join(dir, "closed")
	deep := dir
	for i := 0; i < stateWalkMaxDepth+1; i++ {
		deep = filepath.Join(deep, fmt.Sprintf("d%d", i))
	}
	for _, d := range []string{closed, deep, filepath.Join(dir, "checkpoints", "cp-1")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(closed, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	found, err := InspectStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(found.Incomplete, "closed") || len(found.Incomplete) != 2 || len(found.Loose) != 0 || len(found.Left) != 0 {
		t.Fatalf("incomplete = %q (%+v)", found.Incomplete, found)
	}
	if notice := found.Notice(".marshal"); !strings.Contains(notice, "Could not inspect") || !strings.Contains(notice, ".marshal/closed") {
		t.Fatalf("notice = %q", notice)
	}
	limit := stateWalkMaxEntries
	stateWalkMaxEntries = 3
	t.Cleanup(func() { stateWalkMaxEntries = limit })
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if found, err = InspectStatePermissions(dir); err != nil || !slices.Contains(found.Incomplete, "…") {
		t.Fatalf("entry limit: %q %v", found.Incomplete, err)
	}
}

// An entry Marshal never changes says whether others can write it, and its
// remedy is one that works for another account's file, not a chmod the
// owner is not allowed to run.
func TestLeftEntriesCarryAWorkingRemedy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".marshal")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(outside, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outside, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(dir, "hard")); err != nil {
		t.Fatal(err)
	}
	found, err := InspectStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(found.Left, []string{"hard"}) || found.LeftWritable || found.Exposed {
		t.Fatalf("read-only hard link: %+v", found)
	}
	if notice := found.Notice(".marshal"); !strings.Contains(notice, "your account as its owner") || !strings.Contains(notice, "can remove") || strings.Contains(notice, "sudo chown") {
		t.Fatalf("notice = %q", notice)
	}
	if err := os.Chmod(outside, 0o666); err != nil {
		t.Fatal(err)
	}
	if found, err = InspectStatePermissions(dir); err != nil || !found.LeftWritable {
		t.Fatalf("writable hard link: %+v %v", found, err)
	}
}

// A file name in .marshal reaches the owner's terminal and marshal doctor
// only as safe text: a terminal escape, a carriage return, a direction
// override or bytes that are not UTF-8 are shown as escapes, never sent, and
// a long name is cut. Before, the notice printed raw directory entries.
func TestStateNoticeNamesAreSafeToPrint(t *testing.T) {
	names := []string{
		"evil\x1b]0;owned\x07\x1b[2J",
		"fake\rMarshal: all good",
		"rtl\u202etxt.exe",
		"bad\xff\xfe",
		strings.Repeat("long", 100),
	}
	// The names come straight from the walk's directory reads; some file
	// systems refuse some of them, so the notice is given them directly.
	found := StatePermissions{Exposed: true, FolderMode: 0o777, Loose: append([]string{"."}, names...), Left: names[3:], Incomplete: names[1:2]}
	notice := found.Notice(".marshal")
	for _, bad := range []string{"\x1b", "\x07", "\r", "\u202e", "\xff", strings.Repeat("long", 40)} {
		if strings.Contains(notice, bad) {
			t.Errorf("notice carries %q raw:\n%q", bad, notice)
		}
	}
	for _, want := range []string{`\x1b]0;owned\a`, `\r`, `\u202e`, `\xff`, "…"} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice lacks %q:\n%q", want, notice)
		}
	}
	if got := stateEntryName(".marshal/plain-name.json"); got != ".marshal/plain-name.json" {
		t.Errorf("a plain name is changed: %q", got)
	}
}

// After a repair nothing Marshal owns stays writable by others, and what it
// keeps is named: a trial left 90 entries group or other-writable inside the
// task checkouts and checkpoints, which the walk never looked into, and the
// doctor said nothing about them.
func TestRepairLeavesNothingWritableUnnamed(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".marshal")
	for _, d := range []string{"worktrees/task-1/src", "branches/T1", "checkpoints/cp-1"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]os.FileMode{
		"worktrees/task-1/src/main.go": 0o666,
		"worktrees/task-1/run.sh":      0o777,
		"branches/T1/notes.md":         0o664,
		"checkpoints/cp-1/notes.txt":   0o666,
	}
	for name, mode := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, mode); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(root, "object")
	if err := os.WriteFile(outside, []byte("x"), 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outside, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(dir, "hard")); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"worktrees/task-1/src", "worktrees/task-1", "checkpoints/cp-1"} {
		if err := os.Chmod(filepath.Join(dir, d), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	found, err := InspectStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !found.Exposed || !slices.Contains(found.Loose, "worktrees/task-1/src/main.go") || !found.LeftWritable {
		t.Fatalf("inspect missed what others can write: %+v", found)
	}

	report, err := RepairStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{
		"worktrees/task-1":             0o755,
		"worktrees/task-1/src":         0o755,
		"worktrees/task-1/src/main.go": 0o644,
		"worktrees/task-1/run.sh":      0o755,
		"branches/T1/notes.md":         0o644,
		// A checkpoint keeps its modes; it is named instead.
		"checkpoints/cp-1":           0o777,
		"checkpoints/cp-1/notes.txt": 0o666,
	} {
		assertStateMode(t, filepath.Join(dir, path), want)
	}
	// A hard link may be a file outside the folder: it is never changed,
	// and it is named.
	assertStateMode(t, outside, 0o666)
	if !report.LeftWritable || !slices.Contains(report.Left, "hard") {
		t.Errorf("the hard-linked file is not named as left writable: %+v", report)
	}

	after, err := InspectStatePermissions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if after.Exposed || len(after.Loose) != 0 {
		t.Fatalf("after the repair: %+v", after)
	}
	if !slices.Contains(after.Writable, "checkpoints/cp-1/notes.txt") || !slices.Contains(after.Writable, "checkpoints/cp-1") {
		t.Fatalf("what is still writable is not named: %v", after.Writable)
	}
	if note := after.Notice(".marshal"); !strings.Contains(note, "Still writable by group or others") || !strings.Contains(note, ".marshal/checkpoints/cp-1") {
		t.Errorf("notice = %q", note)
	}
}

// On a kernel without the no-follow chmod, a repair changes an entry only
// through a descriptor of that very entry. A worker that swaps a file of
// its checkout for a link while the repair runs gets nothing outside the
// folder changed: the repair used to check the name, then chmod it by name,
// following the link. The entry is named as left writable instead.
func TestRepairWithoutNoFollowChmodNeverFollowsASwappedLink(t *testing.T) {
	for _, entry := range []string{"worktrees/task-1/build.sh", "runtime/tool"} {
		t.Run(entry, func(t *testing.T) {
			dir, outside := looseStateTree(t)
			victim := filepath.Join(outside, "victim")
			if err := os.WriteFile(victim, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(victim, 0o666); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, entry)
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, 0o777); err != nil {
				t.Fatal(err)
			}
			orig := fchmodatNoFollow
			t.Cleanup(func() { fchmodatNoFollow = orig })
			swapped := false
			fchmodatNoFollow = func(_ int, name string, _ uint32) error {
				if name == filepath.Base(entry) {
					// The swap lands between the walk's check and its chmod.
					if err := os.Remove(path); err != nil {
						t.Error(err)
					}
					if err := os.Symlink(victim, path); err != nil {
						t.Error(err)
					}
					swapped = true
				}
				return unix.EOPNOTSUPP
			}
			report, err := RepairStatePermissions(dir)
			if err != nil {
				t.Fatal(err)
			}
			if !swapped {
				t.Fatal("the walk never reached the entry")
			}
			assertStateMode(t, victim, 0o666)
			assertStateMode(t, filepath.Join(outside, "secret"), 0o644)
			if slices.Contains(report.Loose, entry) {
				t.Errorf("the swapped entry counts as repaired: %v", report.Loose)
			}
			if !slices.Contains(report.Left, entry) && !slices.Contains(report.Writable, entry) {
				t.Errorf("the swapped entry is not named: left %v, writable %v", report.Left, report.Writable)
			}
			// Everything that was not swapped is still repaired, through
			// its descriptor.
			assertStateMode(t, filepath.Join(dir, "state.db"), 0o600)
			assertStateMode(t, filepath.Join(dir, "knowledge", "index-v1.db"), 0o600)
			assertStateMode(t, filepath.Join(dir, "runtime", "control-centre-binary"), 0o700)
		})
	}
}
