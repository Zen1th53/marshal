package files

import (
	"context"
	"io/fs"
	"strings"
)

// Entry is one entry of a commit. Unlike File it is there for private files, links
// and other repositories too; ID changes with the content.
type Entry struct {
	Path, ID string
	Mode     fs.FileMode
}

// Entries lists everything that the folder has at a commit.
func Entries(ctx context.Context, folder, commit string) ([]Entry, error) {
	id, err := git(ctx, folder, "rev-parse", "--verify", "--quiet", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return nil, err
	}
	out, err := git(ctx, folder, "ls-tree", "-r", "-z", strings.TrimSpace(string(id)))
	if err != nil {
		return nil, err
	}
	var all []Entry
	for record := range strings.SplitSeq(string(out), "\x00") {
		about, p, ok := strings.Cut(record, "\t")
		f := strings.Fields(about) // mode, type, id
		if !ok || len(f) != 3 {
			continue
		}
		e := Entry{Path: p, ID: f[2]}
		switch f[0] {
		case "100755":
			e.Mode = 0o111
		case "120000":
			e.Mode = fs.ModeSymlink
		case "160000":
			e.Mode = fs.ModeIrregular
		}
		all = append(all, e)
	}
	return all, nil
}

// ReadEntries reads the content of these entries with one Git process.
func ReadEntries(ctx context.Context, folder string, list []Entry, visit func(path string, data []byte, problem string)) error {
	blobs := map[string]string{}
	paths := make([]string, len(list))
	for i, e := range list {
		blobs[e.Path], paths[i] = e.ID, e.Path
	}
	return readBlobs(ctx, folder, blobs, paths, visit)
}

// Beside lists what changed between two commits outside the folder, when the
// repository begins above it. The paths are those of the repository.
func Beside(ctx context.Context, folder, from, to string) ([]string, error) {
	prefix, err := git(ctx, folder, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, err
	}
	at := strings.TrimSuffix(string(prefix), "\n")
	if at == "" {
		return nil, nil
	}
	out, err := git(ctx, folder, "diff-tree", "-r", "-z", "--name-only", "--no-renames", "--no-relative", "--end-of-options", from+"^{commit}", to+"^{commit}")
	if err != nil {
		return nil, err
	}
	var beside []string
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" && !strings.HasPrefix(p, at) {
			beside = append(beside, p)
		}
	}
	return beside, nil
}

// Source reports whether a path is code by its ending.
func Source(p string) bool { return isSource(p) }
