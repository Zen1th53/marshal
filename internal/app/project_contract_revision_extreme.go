//go:build !governed

package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// ValidateProjectContractSubmission checks the living project before journaling
// a draft. A receipt retry of the already accepted draft remains idempotent.
func (r *Runtime) ValidateProjectContractSubmission(ctx context.Context, proposed projectcontext.Contract) error {
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err == nil {
		if digest, err := proposed.CanonicalDigest(); err == nil && digest == accepted.Digest {
			return nil
		}
		if err := projectcontext.ValidateContractRevision(accepted.Contract, proposed); err != nil {
			return err
		}
		// Every revision, not only the first, must still cover the code
		// that is here: a revision cannot drop files out of the architecture.
		return validateProjectCoverage(ctx, r.ProjectRoot(), proposed, "a revised architecture must still cover the whole project")
	}
	if !errors.Is(err, projectcontext.ErrReviewPending) {
		return err
	}
	return validateProjectBaseline(ctx, r.ProjectRoot(), proposed)
}

// A baseline must cover the code already here, including uncommitted source.
// Read the package layout directly so a missing or stale knowledge cache cannot
// turn the first goal's fragment into the accepted architecture of the project.
func validateProjectBaseline(ctx context.Context, root string, proposed projectcontext.Contract) error {
	for _, part := range proposed.Components {
		if part.Removed {
			return fmt.Errorf("%w: a baseline describes the current project; component %s cannot already be removed", projectcontext.ErrInvalid, part.ID)
		}
	}
	return validateProjectCoverage(ctx, root, proposed, "the first architecture must cover the whole project")
}

// validateProjectCoverage requires every source file of the project to lie
// inside a path of an active component.
func validateProjectCoverage(ctx context.Context, root string, proposed projectcontext.Contract, rule string) error {
	missing := map[string]bool{}
	err := projectBaselineFiles(ctx, root, func(rel string) {
		for _, part := range proposed.Components {
			if part.Removed {
				continue
			}
			for _, path := range part.Paths {
				if rel == path || strings.HasPrefix(rel, path+"/") {
					return
				}
			}
		}
		pieces := strings.Split(rel, "/")
		part := pieces[0]
		if len(pieces) > 2 && (part == "internal" || part == "cmd" || part == "pkg" || part == "src") {
			part += "/" + pieces[1]
		}
		missing[part] = true
	})
	if err != nil {
		return fmt.Errorf("read project package layout: %w", err)
	}
	if len(missing) > 0 {
		parts := make([]string, 0, len(missing))
		for part := range missing {
			parts = append(parts, part)
		}
		sort.Strings(parts)
		return fmt.Errorf("%w: %s; add component paths covering %s", projectcontext.ErrInvalid, rule, strings.Join(parts, ", "))
	}
	return nil
}

var projectBaselineDirSkips = []string{statepath.DirName, "vendor", "node_modules", "third_party", "dist", "build", "testdata", "__pycache__"}

func skipProjectBaselineDir(name string) bool {
	return strings.HasPrefix(name, ".") || slices.Contains(projectBaselineDirSkips, name)
}

func projectBaselineFiles(ctx context.Context, root string, visit func(string)) error {
	excludes := []string{".*/"}
	for _, dir := range projectBaselineDirSkips {
		excludes = append(excludes, dir+"/")
	}
	cmd, err := hostgit.ListFilesCommand(ctx, root, excludes...)
	var output []byte
	var stderr bytes.Buffer
	if err == nil {
		cmd.Stderr = &stderr
		output, err = cmd.Output()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, exec.ErrNotFound) || strings.Contains(stderr.String(), "not a git repository") {
			return walkProjectBaselineFiles(ctx, root, visit)
		}
		if detail := strings.TrimSpace(stderr.String()); detail != "" {
			return errors.New(detail)
		}
		return err
	}
	// Git exits successfully even when an unreadable directory makes its
	// untracked-file list incomplete. Keep its diagnostic, including the path.
	if detail := strings.TrimSpace(stderr.String()); detail != "" {
		return errors.New(detail)
	}
	for rel := range strings.SplitSeq(string(output), "\x00") {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !conformanceCode[filepath.Ext(rel)] {
			continue
		}
		if i := strings.LastIndexByte(rel, '/'); i >= 0 {
			dirs := rel[:i]
			if slices.ContainsFunc(strings.Split(dirs, "/"), skipProjectBaselineDir) {
				continue
			}
		}
		// The index can still list deleted files or paths replaced by symlinks.
		file := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			visit(rel)
		}
	}
	return nil
}

func walkProjectBaselineFiles(ctx context.Context, root string, visit func(string)) error {
	return filepath.WalkDir(root, func(file string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if errors.Is(walkErr, fs.ErrPermission) {
			return filepath.SkipDir
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if file != root && skipProjectBaselineDir(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && conformanceCode[filepath.Ext(file)] {
			rel, err := filepath.Rel(root, file)
			if err != nil {
				return err
			}
			visit(filepath.ToSlash(rel))
		}
		return nil
	})
}
