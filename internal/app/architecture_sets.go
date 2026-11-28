package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	aw "github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/hostgit"
)

func architectureBaseline(root string) aw.Baseline {
	read := func(args ...string) []byte {
		cmd, err := hostgit.Command(context.Background(), root, args...)
		if err != nil {
			return nil
		}
		raw, _ := cmd.Output()
		return raw
	}
	head := read("rev-parse", "HEAD")
	// Includes tracked changes and untracked content, without storing private bytes.
	diff := read("diff", "--binary", "HEAD", "--", ".", ":(exclude).marshal")
	files := read("ls-files", "--others", "--exclude-standard", "-z", "--", ".", ":(exclude).marshal")
	h := sha256.New()
	h.Write(diff)
	h.Write(files)
	for _, name := range bytesSplitPaths(files) {
		content, err := os.ReadFile(filepath.Join(root, name))
		if err == nil {
			sum := sha256.Sum256(content)
			h.Write(sum[:])
		}
	}
	return aw.Baseline{Commit: strings.TrimSpace(string(head)), DirtyDigest: hex.EncodeToString(h.Sum(nil)), BuildTags: architectureBuildTags()}
}
func bytesSplitPaths(raw []byte) []string {
	return strings.FieldsFunc(string(raw), func(r rune) bool { return r == 0 })
}

// ArchitectureSetHistory reads frozen local revisions without running producers.
func (r *Runtime) ArchitectureSetHistory(ctx context.Context, kind string, revision int64) (aw.Snapshot, error) {
	if r == nil || r.store == nil {
		return aw.Snapshot{}, fmt.Errorf("no runtime")
	}
	set, err := r.store.ReadArchitectureSet(ctx, r.ProjectID(), kind, revision)
	if err != nil {
		return aw.Snapshot{}, err
	}
	v := set.Snapshot()
	v.History, err = r.store.ArchitectureSetHistory(ctx, r.ProjectID())
	current := architectureBaseline(r.ProjectRoot())
	v.StaleBaseline = current.Commit != set.Baseline.Commit
	v.Notice = kind + " rev " + strconv.FormatInt(revision, 10) + " · Read-only historical revision. Evidence is private/local."
	if v.StaleBaseline {
		v.Notice += " Stale baseline: HEAD moved since this revision."
	}
	return v, err
}
