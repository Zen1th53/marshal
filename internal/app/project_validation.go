package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/setuphint"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

// ValidateProject inspects an existing initialization without bootstrapping it.
func ValidateProject(ctx context.Context, root string) (project.Layout, error) {
	return validateProject(ctx, root, nil)
}

func validateProject(ctx context.Context, root string, statePermissionNotice io.Writer) (project.Layout, error) {
	layout, err := project.DiscoverContext(ctx, root)
	if err != nil {
		if ctx.Err() != nil {
			return project.Layout{}, ctx.Err()
		}
		// A folder whose repository is the home folder or / is told why in
		// plain words; the refused root itself gets the refusal.
		var refused *statepath.RefusedRootError
		if errors.As(err, &refused) {
			if statepath.ValidateRoot(root) != nil {
				return project.Layout{}, refused
			}
			return project.Layout{}, errors.New(refused.InsideReason())
		}
		if errors.Is(err, project.ErrStatePreparation) {
			return project.Layout{}, fmt.Errorf("cannot open Marshal project in %q: %w. Run marshal doctor in a terminal to see why", root, err)
		}
		if _, missing := exec.LookPath("git"); missing != nil {
			// Without Git nothing is known about the folder.
			return project.Layout{}, errors.New("Git is missing on this machine, and Marshal works in Git projects. Install it with `" + setuphint.InstallCommandFor("git") + "`, then open Marshal again.")
		}
		return project.Layout{}, errors.New("This folder isn't a Git project with a first commit yet. Run `git init`, make a first commit, then run `marshal init`. Or cd into your project.")
	}
	if statePermissionNotice != nil {
		if err := restoreStatePermissions(layout.RuntimeDir, statePermissionNotice); err != nil && !errors.Is(err, os.ErrNotExist) {
			return project.Layout{}, err
		}
	}
	var problems []string
	for _, name := range append(append([]string{}, defaultProjectFiles...), filepath.Join(filepath.Base(layout.RuntimeDir), "state.db")) {
		info, err := os.Stat(filepath.Join(layout.Root, name))
		if os.IsNotExist(err) {
			problems = append(problems, "missing "+name)
		} else if err != nil || !info.Mode().IsRegular() {
			problems = append(problems, "unreadable or invalid "+name)
		}
	}
	// Report all absent files together, without even opening SQLite.
	if len(problems) == 0 {
		// What a project copy says does not matter: Marshal works with its own
		// and names a changed one when it opens. Only a copy that cannot be
		// read, and so cannot be compared, is a problem.
		for _, name := range defaultProjectFiles {
			if _, err := os.ReadFile(filepath.Join(layout.Root, name)); err != nil {
				problems = append(problems, "unreadable or invalid "+name)
			}
		}
	}
	if len(problems) == 0 {
		if err := store.ValidateInitialized(ctx, layout.Database); err != nil {
			problems = append(problems, "invalid "+filepath.Join(filepath.Base(layout.RuntimeDir), "state.db")+": "+err.Error())
		}
	}
	if len(problems) != 0 {
		msg := "Cannot open this project: " + strings.Join(problems, "; ") + ". Run `marshal doctor` for details."
		allMissing := true
		for _, p := range problems {
			if !strings.HasPrefix(p, "missing ") {
				allMissing = false
				break
			}
		}
		// Without canonical state the project was never set up in this
		// clone: opening Marshal sets it up, as `marshal init` would. A
		// project that has its state but lost a file is set up again only
		// on request, since init would replace the lost file with a default.
		_, stateErr := os.Stat(layout.Database)
		notSetUp := allMissing && os.IsNotExist(stateErr)
		switch {
		case notSetUp:
			msg = "Marshal isn't set up in this project yet. Run `marshal` here and it sets the project up."
		case allMissing:
			msg = "Marshal isn't set up in this project yet. Run `marshal init` here."
		}
		return project.Layout{}, projectNotReadyError{msg: msg, detail: strings.Join(problems, "; "), notSetUp: notSetUp}
	}
	return layout, nil
}

// restoreStatePermissions makes the whole state folder owner-only again
// (auth.RepairStatePermissions) and writes one plain line to notice naming
// what it restored and what it had to leave.
func restoreStatePermissions(stateDir string, notice io.Writer) error {
	report, err := auth.RepairStatePermissions(stateDir)
	if line := report.Notice(statepath.DirName); line != "" {
		fmt.Fprintln(notice, line)
	}
	return err
}

// projectNotReadyError keeps the operator-facing message plain while remaining
// an invalid-input error for callers that match model.ErrInvalid. detail keeps
// the technical problem list for diagnostics.
type projectNotReadyError struct {
	msg    string
	detail string
	// notSetUp: nothing is damaged and the project has no canonical state:
	// Marshal was never set up in this clone.
	notSetUp bool
}

// ProjectNotSetUp reports whether err is ValidateProject finding a Git
// project Marshal was never set up in: nothing is damaged and there is no
// state database. Setting such a project up only adds what is missing, so
// opening Marshal offers to do it (see the CLI's consentToSetup).
func ProjectNotSetUp(err error) bool {
	var notReady projectNotReadyError
	return errors.As(err, &notReady) && notReady.notSetUp
}

func (e projectNotReadyError) Error() string { return e.msg }
func (e projectNotReadyError) Unwrap() error { return model.ErrInvalid }
