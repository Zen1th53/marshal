package work

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/temporary"
)

// putFiles is deliver.Put, with a list of files of its own.
func putFiles(ctx context.Context, top, tree string, files []deliver.Text) (string, error) {
	failed := errors.New("Git could not put the cards of the tree together.")
	folder, remove, err := temporary.Make()
	if err != nil {
		return "", failed
	}
	defer remove()
	own := git.With(filepath.Join(folder, "index"))
	if _, _, code := own(ctx, top, "read-tree", tree); code != 0 {
		return "", failed
	}
	for _, f := range files {
		object, _, code := git.Fed(f.Text)(ctx, top, "hash-object", "-w", "--stdin")
		if code != 0 {
			return "", failed
		}
		if _, _, code := own(ctx, top, "update-index", "--cacheinfo", f.Mode+","+strings.TrimSpace(object)+","+f.Path); code != 0 {
			return "", failed
		}
	}
	made, _, code := own(ctx, top, "write-tree")
	if code != 0 {
		return "", failed
	}
	return strings.TrimSpace(made), nil
}
