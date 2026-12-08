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
	"sort"
	"strings"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// ExplicitDependencyDraft marks a new contract draft's dependency lists as
// complete allow-lists and the draft as compiled, so it is held to the exact
// rules: no path named by two parts, an import charged to the owner of a
// file that exists, and a dependency that allows exactly the pair it names.
// A retry of the already accepted contract is left as it was accepted, so it
// stays idempotent, and an architecture accepted under the earlier rules
// keeps them: its draft, typed again, is the accepted contract once its
// allow-lists are marked explicit.
func (r *Runtime) ExplicitDependencyDraft(ctx context.Context, proposed projectcontext.Contract) projectcontext.Contract {
	if accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding()); err == nil {
		if digest, err := proposed.CanonicalDigest(); err == nil && digest == accepted.Digest {
			return proposed
		}
		if accepted.Contract.Compiled == nil {
			legacy := proposed
			legacy.ExplicitDependencies = true
			if digest, err := legacy.CanonicalDigest(); err == nil && digest == accepted.Digest {
				return legacy
			}
		}
	}
	proposed.ExplicitDependencies = true
	proposed.Compiled = &projectcontext.Compiled{Engine: archconform.EngineVersion}
	return proposed
}

// CompileProjectContractDraft writes a new draft's structural facts from the
// project as it is on disk: every part's dependencies, one import connection
// per dependency, the source-file counts and the snapshot digest. What the
// draft typed for them is replaced, and the compilation says what changed.
// It reads files only; it runs no model and no project code. A contract
// without the compiled mark (a retry of an architecture accepted under the
// earlier rules) and a retry of the accepted contract are returned as they
// are, with no compilation.
func (r *Runtime) CompileProjectContractDraft(ctx context.Context, proposed projectcontext.Contract) (projectcontext.Contract, *archconform.Compilation, error) {
	if proposed.Compiled == nil {
		return proposed, nil, nil
	}
	if accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding()); err == nil {
		if digest, err := proposed.CanonicalDigest(); err == nil && digest == accepted.Digest {
			return proposed, nil, nil
		}
	}
	tree, err := archtree.WorkingTree(ctx, r.ProjectRoot())
	if err != nil {
		return proposed, nil, fmt.Errorf("read project package layout: %w", err)
	}
	compilation, err := archconform.Compile(proposed, tree)
	if err != nil {
		return proposed, nil, fmt.Errorf("compile the architecture from the code: %w", err)
	}
	return compilation.Contract, &compilation, nil
}

// ValidateProjectContractSubmission checks the living project before journaling
// a draft. A receipt retry of the already accepted draft remains idempotent.
// Every revision, not only the first, must cover the source already here
// and name only source anchors that exist.
func (r *Runtime) ValidateProjectContractSubmission(ctx context.Context, proposed projectcontext.Contract) error {
	return r.validateProjectContract(ctx, proposed, nil)
}

// ValidateCompiledProjectContract is ValidateProjectContractSubmission for a
// draft Marshal has just compiled: the compilation already read the project,
// so it is not read again.
func (r *Runtime) ValidateCompiledProjectContract(ctx context.Context, proposed projectcontext.Contract, compilation *archconform.Compilation) error {
	return r.validateProjectContract(ctx, proposed, compilation)
}

func (r *Runtime) validateProjectContract(ctx context.Context, proposed projectcontext.Contract, compilation *archconform.Compilation) error {
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if err == nil {
		if digest, err := proposed.CanonicalDigest(); err == nil && digest == accepted.Digest {
			return nil
		}
		if err := projectcontext.ValidateContractRevision(accepted.Contract, proposed); err != nil {
			return err
		}
		return validateProjectCoverage(ctx, r.ProjectRoot(), proposed, compilation, "every architecture revision must cover the whole project")
	}
	if !errors.Is(err, projectcontext.ErrReviewPending) {
		return err
	}
	return validateProjectBaseline(ctx, r.ProjectRoot(), proposed, compilation)
}

// validateContractSubmissionAtActivation ties a generated Auto revision to
// the same integrated commit it described during the owner's review.
func (r *Runtime) validateContractSubmissionAtActivation(ctx context.Context, sub store.ProjectContractSubmission) error {
	if sub.IntegrationCommit == "" {
		return r.validateContractAtActivation(ctx, sub.Contract)
	}
	if r.ArchitectureRevisionCommit(ctx) != sub.IntegrationCommit || sub.Contract.Compiled == nil {
		return projectcontext.Changed("integrated architecture revision source")
	}
	tree, err := archtree.Commit(ctx, r.ProjectRoot(), sub.IntegrationCommit)
	if err != nil {
		return err
	}
	compilation, err := archconform.Compile(sub.Contract, tree)
	if err != nil {
		return err
	}
	if same, _ := archconform.SameFacts(sub.Contract, compilation.Contract); !same {
		return projectcontext.Changed("integrated architecture revision facts")
	}
	return r.ValidateCompiledProjectContract(ctx, sub.Contract, &compilation)
}

// A baseline must cover the code already here, including uncommitted source.
// Read the package layout directly so a missing or stale knowledge cache cannot
// turn the first goal's fragment into the accepted architecture of the project.
func validateProjectBaseline(ctx context.Context, root string, proposed projectcontext.Contract, compilation *archconform.Compilation) error {
	for _, part := range proposed.Components {
		if part.Removed {
			return fmt.Errorf("%w: a baseline describes the current project; component %s cannot already be removed", projectcontext.ErrInvalid, part.ID)
		}
	}
	return validateProjectCoverage(ctx, root, proposed, compilation, "the first architecture must cover the whole project")
}

// validateProjectCoverage refuses a contract that leaves source in the
// working tree without an owning active part, or names a source anchor whose
// file or lines do not exist there. A compiled contract is held to the exact
// rules; any other to the rules it was accepted under.
func validateProjectCoverage(ctx context.Context, root string, proposed projectcontext.Contract, compilation *archconform.Compilation, rule string) error {
	if proposed.Compiled != nil {
		return validateExactCoverage(ctx, root, proposed, compilation, rule)
	}
	if err := validateLegacyCoverage(ctx, root, proposed, rule); err != nil {
		return err
	}
	anchorProblems, _ := archconform.CheckAnchors(proposed.SourceAnchors, func(rel string) (string, error) {
		return archtree.ReadWorkingBlob(ctx, root, rel)
	})
	if len(anchorProblems) > 0 {
		var names []string
		for _, f := range anchorProblems {
			names = append(names, f.String())
		}
		return fmt.Errorf("%w: %s", projectcontext.ErrInvalid, strings.Join(names, "; "))
	}
	return nil
}

// architectureFactsLimit bounds the differences one refusal lists.
const architectureFactsLimit = 12

// validateExactCoverage holds a compiled contract to the exact rules over
// the working tree: a path is named by one active part only, every source
// file in scope has an owner, and the facts Marshal wrote into it are still
// the facts of the code. Scope is decided by the tree's own files
// (archconform.Scope), the same function the check uses.
//
// With a compilation in hand (the draft was compiled a moment ago) nothing
// is read again. Without one, the tree is listed: while its digest is the
// one the contract was compiled from, nothing can have changed; otherwise
// the contract is compiled again and compared.
func validateExactCoverage(ctx context.Context, root string, proposed projectcontext.Contract, compilation *archconform.Compilation, rule string) error {
	if compilation == nil {
		tree, err := archtree.WorkingTree(ctx, root)
		if err != nil {
			return fmt.Errorf("read project package layout: %w", err)
		}
		snapshot, err := archconform.NewSnapshot(tree)
		if err != nil {
			return fmt.Errorf("read project package layout: %w", err)
		}
		switch {
		case proposed.Compiled.Snapshot == "":
			// Marked compiled before Marshal wrote the facts: only the
			// ownership rules can be held.
			if problems := archconform.Admit(proposed, snapshot).Problems(); len(problems) > 0 {
				return fmt.Errorf("%w: %s: %s", projectcontext.ErrInvalid, rule, strings.Join(problems, "; "))
			}
			return nil
		case snapshot.Digest() == proposed.Compiled.Snapshot:
			if problem := snapshot.HierarchyProblem(proposed.Components); problem != "" {
				return fmt.Errorf("%w: %s: %s", projectcontext.ErrInvalid, rule, problem)
			}
			return nil
		}
		again, err := archconform.Compile(proposed, tree)
		if err != nil {
			return fmt.Errorf("compile the architecture from the code: %w", err)
		}
		compilation = &again
		if same, differences := archconform.SameFacts(proposed, again.Contract); !same {
			if len(differences) > architectureFactsLimit {
				differences = append(differences[:architectureFactsLimit:architectureFactsLimit], fmt.Sprintf("and %d more", len(differences)-architectureFactsLimit))
			}
			return fmt.Errorf("%w: the code no longer matches the facts Marshal wrote into this architecture: %s", projectcontext.ErrInvalid, strings.Join(differences, "; "))
		}
	}
	if problems := compilation.Admission.Problems(); len(problems) > 0 {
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
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	for rel := range strings.SplitSeq(string(output), "\x00") {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !scope.InScope(rel) {
			continue
		}
		// The index can still list deleted files or paths replaced by symlinks.
		info, err := archtree.LstatWorkingPath(dir, rel)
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
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	return fs.WalkDir(dir.FS(), ".", func(rel string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if rel != "." && scope.SkipsDir(rel) {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && scope.InScope(rel) {
			visit(rel)
		}
		return nil
	})
}
