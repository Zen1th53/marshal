package architecture

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/architecture/files"
	"github.com/Zen1th53/marshal/internal/architecture/paths"
	"github.com/Zen1th53/marshal/internal/architecture/title"
)

// mostFiles is how many paths Files gives at once.
const mostFiles = 50

// filesPatience bounds the look through a folder without Git, which may be a whole
// disk.
const filesPatience = 10 * time.Second

// Files finds files of the project by a piece of their path, the best ones first and
// at most 50; an empty text gives any. more says that there are others. It needs no
// index and builds none. Files that are private or that Git ignores are not found.
func (p *Project) Files(ctx context.Context, text string) (found []string, more bool, err error) {
	short, cancel := context.WithTimeout(ctx, filesPatience)
	defer cancel()
	all, err := files.Names(short, p.folder)
	if err != nil {
		if ctx.Err() == nil && short.Err() != nil {
			err = errors.New("This folder has too many files to look through them all.")
		}
		return nil, false, err
	}
	for _, x := range paths.Fitting(all, text) {
		if !files.IsFile(p.folder, x) {
			continue
		}
		if len(found) == mostFiles {
			return found, true, nil
		}
		found = append(found, x)
	}
	return found, false, nil
}

// ToolTitle is what a user reads for a call of one of the lookup tools, for example
// "Find in the code: Total"; "" for another tool. tool is the name without that of
// the server. The arguments, as JSON, may be missing.
func ToolTitle(tool string, arguments []byte) string { return title.Of(tool, arguments) }
