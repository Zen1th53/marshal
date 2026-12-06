//go:build !governed

package app

import (
	"context"
	"fmt"
	"maps"
	"strings"

	"github.com/Zen1th53/marshal/internal/archtree"
)

// architectureBlobs is what one read of files at a commit found: the files
// read whole, and the files that exist there but were not read, with the
// reason. A file absent at the commit is in neither map.
type architectureBlobs = archtree.Blobs

// readArchitectureBlobs reads files at commit with one git cat-file process,
// streaming its output: a blob over limit is skipped as it arrives and never
// held in memory. Anything else that fails is an error, never a file read
// as empty.
func readArchitectureBlobs(ctx context.Context, dir, commit string, files []string, limit int64) (architectureBlobs, error) {
	out := architectureBlobs{Texts: map[string]string{}, Unread: map[string]string{}}
	named := make([]string, 0, len(files))
	for _, f := range files {
		if strings.ContainsAny(f, "\r\n") {
			out.Unread[f] = "its name has a line break"
			continue
		}
		named = append(named, f)
	}
	// Legacy readers treat a link or submodule as unread. The exact
	// snapshot uses the shared blob reader directly with its own modes.
	modes, err := architectureEntryModes(ctx, dir, commit, named)
	if err != nil {
		return out, err
	}
	asked := make([]string, 0, len(named))
	for _, f := range named {
		if mode := modes[f]; mode == "120000" || mode == "160000" {
			out.Unread[f] = "not a regular file"
			continue
		}
		asked = append(asked, f)
	}
	blobs, err := archtree.ReadBlobs(ctx, dir, commit, asked, limit)
	maps.Copy(blobs.Unread, out.Unread)
	return blobs, err
}

// architectureEntryModesBatch bounds how many paths one ls-tree is given.
const architectureEntryModesBatch = 256

// architectureEntryModes maps each of files that exists at commit to its
// tree mode ("100644", "120000" for a link, "160000" for a submodule). The
// paths are literal: a name with "*" or ":" matches only itself.
func architectureEntryModes(ctx context.Context, dir, commit string, files []string) (map[string]string, error) {
	modes := map[string]string{}
	for start := 0; start < len(files); start += architectureEntryModesBatch {
		args := append([]string{"--literal-pathspecs", "ls-tree", "-z", "--full-tree", commit, "--"}, files[start:min(start+architectureEntryModesBatch, len(files))]...)
		listing, err := gitMarshalStdout(ctx, dir, args...)
		if err != nil {
			return nil, fmt.Errorf("architecture: cannot list file modes at %s: %w", commit, err)
		}
		for _, entry := range strings.Split(listing, "\x00") {
			meta, name, ok := strings.Cut(entry, "\t")
			if fields := strings.Fields(meta); ok && len(fields) == 3 {
				modes[name] = fields[0]
			}
		}
	}
	return modes, nil
}
