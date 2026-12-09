package execution

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A second checkpoint of a mostly unchanged project costs only the change:
// its unchanged files are the first checkpoint's files. Six full copies of
// a Django clone took 363 MB. Both checkpoints still verify and restore.
func TestCheckpointSharesUnchangedFilesWithThePreviousOne(t *testing.T) {
	root := t.TempDir()
	ce, err := NewCheckpointEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	big := strings.Repeat("unchanged library code\n", 4096)
	writeFile(t, filepath.Join(root, "lib", "big.py"), big)
	writeFile(t, filepath.Join(root, "edit.py"), "before")
	first, err := ce.CaptureCheckpoint(ctx, "run", "a", "first")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "edit.py"), "after")
	second, err := ce.CaptureCheckpoint(ctx, "run", "b", "second")
	if err != nil {
		t.Fatal(err)
	}
	stat := func(id, rel string) os.FileInfo {
		info, err := os.Stat(filepath.Join(ce.backupDir, id, rel))
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	if !os.SameFile(stat(first.CheckpointID, "lib/big.py"), stat(second.CheckpointID, "lib/big.py")) {
		t.Fatal("the unchanged file was copied again instead of shared")
	}
	if os.SameFile(stat(first.CheckpointID, "edit.py"), stat(second.CheckpointID, "edit.py")) {
		t.Fatal("a changed file was shared")
	}
	for _, cp := range []CheckpointRecord{first, second} {
		if check, err := ce.VerifySnapshot(cp.CheckpointID); err != nil || check.State != SnapshotIntact {
			t.Fatalf("%s: %+v %v", cp.CheckpointID, check, err)
		}
	}
	if _, err := ce.RestoreCheckpoint(ctx, first.CheckpointID); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "edit.py")); string(got) != "before" {
		t.Fatalf("restored edit.py = %q", got)
	}
	// Editing the restored project does not reach a checkpoint.
	writeFile(t, filepath.Join(root, "lib", "big.py"), "edited")
	if check, err := ce.VerifySnapshot(second.CheckpointID); err != nil || check.State != SnapshotIntact {
		t.Fatalf("after editing the project: %+v %v", check, err)
	}
}

// No writer goes through a shared snapshot file: restore reads the snapshot
// into memory and publishes each project file as a new file (staged, then
// renamed), so a project file never shares an inode with a snapshot, and an
// in-place edit after a restore reaches no checkpoint.
func TestRestoreNeverSharesAFileWithASnapshot(t *testing.T) {
	root := t.TempDir()
	ce, err := NewCheckpointEngine(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	writeFile(t, filepath.Join(root, "shared.py"), "v1")
	first, err := ce.CaptureCheckpoint(ctx, "run", "a", "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := ce.CaptureCheckpoint(ctx, "run", "b", "second")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "shared.py"), "changed")
	if _, err := ce.RestoreCheckpoint(ctx, second.CheckpointID); err != nil {
		t.Fatal(err)
	}
	live, err := os.Stat(filepath.Join(root, "shared.py"))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := os.Stat(filepath.Join(ce.backupDir, second.CheckpointID, "shared.py"))
	if err != nil || os.SameFile(live, snap) {
		t.Fatalf("the restored project file is a snapshot file: %v", err)
	}
	f, err := os.OpenFile(filepath.Join(root, "shared.py"), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("edited in place")
	_ = f.Close()
	for _, cp := range []CheckpointRecord{first, second} {
		if check, err := ce.VerifySnapshot(cp.CheckpointID); err != nil || check.State != SnapshotIntact {
			t.Fatalf("%s after an in-place edit: %+v %v", cp.CheckpointID, check, err)
		}
	}
}
