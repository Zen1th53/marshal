package execution

import (
	"bytes"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// shareWithPrevious makes a new snapshot cost only what changed since the
// newest earlier one: every file whose path, mode and bytes are the same
// as there becomes a hard link to that file. A snapshot is a full copy of
// the project (60 MB for a Django clone), taken before every task, so six
// tasks left 363 MB of identical copies. Snapshot files are written once,
// at capture, and only read after (restore, verify, diff), so a shared file
// never changes under another checkpoint; deleting one checkpoint removes
// only its links. A file that cannot be compared or linked keeps its copy.
func (ce *CheckpointEngine) shareWithPrevious(cpID string) {
	prev := ce.newestSnapshot(cpID)
	if prev == "" {
		return
	}
	cpDir := filepath.Join(ce.backupDir, cpID)
	_ = filepath.WalkDir(cpDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(cpDir, path)
		if err != nil {
			return nil
		}
		old := filepath.Join(prev, rel)
		if !sameSnapshotFile(path, old) {
			return nil
		}
		tmp := path + ".marshal-share"
		_ = os.Remove(tmp)
		if os.Link(old, tmp) != nil {
			return nil
		}
		if os.Rename(tmp, path) != nil {
			_ = os.Remove(tmp)
		}
		return nil
	})
}

// newestSnapshot is the directory of the newest checkpoint other than
// cpID whose record and snapshot exist, "" when there is none. It is read
// from the records on disk, so a restarted Marshal shares with the
// checkpoints of earlier sessions too.
func (ce *CheckpointEngine) newestSnapshot(cpID string) string {
	entries, err := os.ReadDir(ce.backupDir)
	if err != nil {
		return ""
	}
	var best CheckpointRecord
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || id == cpID || validCheckpointID(id) != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join(ce.backupDir, entry.Name()))
		if err != nil {
			continue
		}
		var rec CheckpointRecord
		if json.Unmarshal(data, &rec) != nil || rec.CheckpointID != id {
			continue
		}
		if info, err := os.Lstat(filepath.Join(ce.backupDir, id)); err != nil || !info.IsDir() {
			continue
		}
		if best.CheckpointID == "" || rec.CreatedAt.After(best.CreatedAt) {
			best = rec
		}
	}
	if best.CheckpointID == "" {
		return ""
	}
	// The record's own path is not trusted: a copied project's records
	// name the old place. The snapshot lives under this engine's folder.
	return filepath.Join(ce.backupDir, best.CheckpointID)
}

// sameSnapshotFile reports whether a and b are regular files (not links)
// with the same mode, size and bytes.
func sameSnapshotFile(a, b string) bool {
	ai, err := os.Lstat(a)
	if err != nil || !ai.Mode().IsRegular() {
		return false
	}
	bi, err := os.Lstat(b)
	if err != nil || !bi.Mode().IsRegular() || ai.Mode() != bi.Mode() || ai.Size() != bi.Size() {
		return false
	}
	if os.SameFile(ai, bi) {
		return true
	}
	fa, err := os.Open(a)
	if err != nil {
		return false
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false
	}
	defer fb.Close()
	bufA, bufB := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		na, errA := io.ReadFull(fa, bufA)
		nb, errB := io.ReadFull(fb, bufB)
		if na != nb || !bytes.Equal(bufA[:na], bufB[:nb]) {
			return false
		}
		if errA == io.EOF || errA == io.ErrUnexpectedEOF {
			return errB == errA
		}
		if errA != nil || errB != nil {
			return false
		}
	}
}
