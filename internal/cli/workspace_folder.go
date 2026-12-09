package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Zen1th53/marshal/internal/execution"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tui"
)

const (
	workspaceConfirmedArg = "--marshal-internal-workspace-confirmed"
	// workspaceNoticeArg carries the launcher's notice (after "=") to the
	// in-tmux control centre, which shows it on the Board.
	workspaceNoticeArg = "--marshal-internal-workspace-notice"
	projectFolderHint  = "Open Marshal in your project folder."
	// sizeCheckNotice opens the notice of a launch whose size check did not
	// finish; the limit's own sentence follows.
	sizeCheckNotice = "The size check of this project did not finish at launch, so Marshal opened without it and checks again when it needs the project files."
)

// checkWorkspaceSize is the launch's size check, replaced in tests.
var checkWorkspaceSize = execution.CheckWorkspaceSize

// checkWorkspaceFolder decides how a launch goes on. A folder that is not a
// Git project gets the folder Board: nothing in it is read, created or
// committed (only a Git project's tracked files are ever checked). In a Git
// project a size check that reaches a limit is a notice, never a refusal.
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
	// The in-tmux control centre's launcher has already checked.
	checked, err := true, error(nil)
	if !c.tuiChild {
		checked, err = tui.CheckWorkspaceLaunch(ctx, c.stdin, c.stdout, func(ctx context.Context) error {
			return checkWorkspaceSize(ctx, root, true)
		})
	}
	if !checked {
		return false, false, err
	}
	if err != nil {
		var limit *execution.WorkspaceScanLimit
		if !errors.As(err, &limit) {
			return false, false, err
		}
		if c.workspaceNotice == "" {
			c.workspaceNotice = sizeCheckNotice + " (" + limit.Error() + ")"
			fmt.Fprintln(c.stderr, c.workspaceNotice)
		}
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
