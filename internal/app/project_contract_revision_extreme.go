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
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// ExplicitDependencyDraft marks a new contract draft's dependency lists as
// complete allow-lists and the draft as compiled, so it is held to the exact
// rules: no path named by two parts, and an import charged to the owner of a
// file that exists. A retry of the already accepted contract is left as it
// was accepted, so it stays idempotent and an architecture accepted under
// the earlier rules keeps them.
func (r *Runtime) ExplicitDependencyDraft(ctx context.Context, proposed projectcontext.Contract) projectcontext.Contract {
	if accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding()); err == nil {
		if digest, err := proposed.CanonicalDigest(); err == nil && digest == accepted.Digest {
			return proposed
		}
	}
	proposed.ExplicitDependencies = true
	proposed.Compiled = &projectcontext.Compiled{Engine: archconform.EngineVersion}
	return proposed
}

// ValidateProjectContractSubmission checks the living project before journaling
// a draft. A receipt retry of the already accepted draft remains idempotent.
// Every revision, not only the first, must cover the source already here
// and name only source anchors that exist.
func (r *Runtime) ValidateProjectContractSubmission(ctx context.Context, proposed projectcontext.Contract) error {
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err == nil {
		if digest, err := proposed.CanonicalDigest(); err == nil && digest == accepted.Digest {
			return nil
		}
		if err := projectcontext.ValidateContractRevision(accepted.Contract, proposed); err != nil {
			return err
		}
		return validateProjectCoverage(ctx, r.ProjectRoot(), proposed, "every architecture revision must cover the whole project")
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

// validateProjectCoverage refuses a contract that leaves source in the
// working tree without an owning active part, or names a source anchor whose
// file or lines do not exist there. A compiled contract is held to the exact
// rules; any other to the rules it was accepted under.
func validateProjectCoverage(ctx context.Context, root string, proposed projectcontext.Contract, rule string) error {
	if proposed.Compiled != nil {
		if err := validateExactCoverage(ctx, root, proposed, rule); err != nil {
			return err
		}
	} else if err := validateLegacyCoverage(ctx, root, proposed, rule); err != nil {
		return err
	}
	missingAnchors, _ := archconform.CheckAnchors(proposed.SourceAnchors, func(rel string) (string, bool) {
		file := filepath.Join(root, filepath.FromSlash(rel))
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() || info.Size() > conformanceByteLimit {
			return "", false
		}
		data, err := os.ReadFile(file)
		return string(data), err == nil
	})
	if len(missingAnchors) > 0 {
		var names []string
		for _, f := range missingAnchors {
			names = append(names, f.String())
		}
		return fmt.Errorf("%w: %s", projectcontext.ErrInvalid, strings.Join(names, "; "))
	}
	return nil
}

// validateExactCoverage holds a compiled contract to the exact ownership
// rules over the working tree: a path is named by one active part only, and
// every source file in scope has an owner. Scope is decided by the tree's
// own files (archconform.Scope), the same function the check uses.
func validateExactCoverage(ctx context.Context, root string, proposed projectcontext.Contract, rule string) error {
	tree, err := archtree.WorkingTree(ctx, root)
	if err != nil {
		return fmt.Errorf("read project package layout: %w", err)
	}
	snapshot, err := archconform.NewSnapshot(tree)
	if err != nil {
		return fmt.Errorf("read project package layout: %w", err)
	}
	if problems := archconform.Admit(proposed, snapshot).Problems(); len(problems) > 0 {
		return fmt.Errorf("%w: %s: %s", projectcontext.ErrInvalid, rule, strings.Join(problems, "; "))
	}
	return nil
}

// validateLegacyCoverage is the coverage rule of a contract without the
// compiled mark: the first part to name a path owns it, and the legacy scope
// leaves out the directories it always left out.
func validateLegacyCoverage(ctx context.Context, root string, proposed projectcontext.Contract, rule string) error {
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

// projectBaselineFiles visits the working tree's source files the legacy
// scope holds: tracked and untracked files Git's standard ignores do not
// hide. The scope itself names the directories the listing may leave out.
func projectBaselineFiles(ctx context.Context, root string, visit func(string)) error {
	scope := archconform.LegacyScope()
	cmd, err := hostgit.ListFilesCommand(ctx, root, scope.ListingExcludes()...)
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
			return walkProjectBaselineFiles(ctx, root, scope, visit)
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
		if !scope.InScope(rel) {
			continue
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

func walkProjectBaselineFiles(ctx context.Context, root string, scope archconform.Scope, visit func(string)) error {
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
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if file != root && scope.SkipsDir(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && scope.InScope(rel) {
			visit(rel)
		}
		return nil
	})
}
