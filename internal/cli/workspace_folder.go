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
	workspaceNoticeArg    = "--marshal-internal-new-git-project"
	nonGitWorkspaceNote   = "This folder was not a Git project. Marshal uses Git to track project work."
	projectFolderHint     = "Open Marshal in your project folder."
)

// checkWorkspaceFolder runs before setup can turn an ordinary folder into a
// repository or stage its contents. The size check uses file metadata only.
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
	if git && statepath.ValidateRoot(repository) == nil {
		root = repository
	} else {
		git = false
	}
	if folder == "" {
		folder = personalWorkspaceFolder(root)
	}
	checked, err := tui.CheckWorkspaceLaunch(ctx, c.stdin, c.stdout, func(ctx context.Context) error {
		return execution.CheckWorkspaceSize(ctx, root, git)
	})
	if !checked {
		return false, false, err
	}
	if err != nil {
		var limit *execution.WorkspaceScanLimit
		if !errors.As(err, &limit) {
			return false, false, err
		}
		warning := limit.Error()
		if !git {
			warning += " This folder is not a Git project."
		}
		if folder != "" {
			warning += " This is your " + folder + " folder."
		}
		warning += " " + projectFolderHint
		fmt.Fprintln(c.stderr, warning)
		_, err := tui.ShowWorkspaceLaunchWarning(ctx, c.stdin, c.stdout, warning, false)
		return false, false, err
	}

	if folder != "" && !confirmed {
		warning := "This is your " + folder + " folder."
		if !git {
			warning += " This folder is not a Git project."
		}
		warning += " " + projectFolderHint
		fmt.Fprintln(c.stderr, warning)
		confirmed, err = tui.ShowWorkspaceLaunchWarning(ctx, c.stdin, c.stdout, warning, true)
		if err != nil || !confirmed {
			return false, false, err
		}
	}
	if !git && c.workspaceNotice == "" {
		c.workspaceNotice = nonGitWorkspaceNote
		fmt.Fprintln(c.stderr, c.workspaceNotice)
	}
	return true, confirmed, nil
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
