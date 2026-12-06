//go:build !governed

package app

import (
	"context"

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
	return archtree.ReadBlobs(ctx, dir, commit, files, limit)
}

// readArchitectureBlobsWithin is readArchitectureBlobs holding at most
// budget bytes of text: the files that did not fit are returned in rest, to
// be read next.
func readArchitectureBlobsWithin(ctx context.Context, dir, commit string, files []string, limit, budget int64) (architectureBlobs, []string, error) {
	return archtree.ReadBlobsWithin(ctx, dir, commit, files, limit, budget)
}
