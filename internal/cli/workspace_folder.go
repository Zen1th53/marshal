package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tui"
)

const (
	workspaceConfirmedArg = "--marshal-internal-workspace-confirmed"
	// workspaceNoticeArg carries the launcher's notice (after "=") to the
	// in-tmux control centre, which shows it on the Board.
	workspaceNoticeArg = "--marshal-internal-workspace-notice"
	projectFolderHint  = "Open Marshal in your project folder."
)

// checkWorkspaceFolder decides how a launch goes on. A folder that is not a
// Git project gets the folder Board: nothing in it is read, created or
// committed. A Git project is never walked at launch: only the path, its
// enclosing repository and the personal-folder check are read. The project is
// sized and hashed when a function needs it, and the tree digest enforces the
// size limits at that moment.
func (c *command) checkWorkspaceFolder(ctx context.Context, confirmed bool) (proceed, ownerConfirmed bool, err error) {
	root, err := filepath.Abs(c.root)
	if err != nil {
		return false, false, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return false, false, err
	}
	folder := personalWorkspaceFolder(root)
	repository, git := enclosingRepository(root)
	if !git || statepath.ValidateRoot(repository) != nil {
		return false, false, c.showFolderBoard(ctx, tui.NonGitFolderNotice)
	}
	root = repository
	if folder == "" {
		folder = personalWorkspaceFolder(root)
	}
	if folder != "" && !confirmed {
		warning := "This is your " + folder + " folder. " + projectFolderHint
		fmt.Fprintln(c.stderr, warning)
		confirmed, err = tui.ShowWorkspaceLaunchWarning(ctx, c.stdin, c.stdout, warning, true)
		if err != nil || !confirmed {
			return false, false, err
		}
	}
	return true, confirmed, nil
}

// showFolderBoard prints the notice and opens the folder Board on a
// terminal: Marshal always opens, even where it cannot work yet.
func (c *command) showFolderBoard(ctx context.Context, notice string) error {
	fmt.Fprintln(c.stderr, notice)
	return tui.ShowFolderBoard(ctx, c.stdin, c.stdout, notice)
}

func personalWorkspaceFolder(root string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	for _, name := range []string{"Desktop", "Documents", "Downloads"} {
		path, err := filepath.EvalSymlinks(filepath.Join(home, name))
		if err == nil && root == path {
			return name
		}
	}
	return ""
}
