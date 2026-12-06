//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

// architectureNotesRef carries the same bindings inside the repository, so a
// clone elsewhere still knows which architecture each commit was made under.
const architectureNotesRef = "marshal-architecture"

func (r *Runtime) recordArchitectureCommitEdition(ctx context.Context, dir, commit, event, task string) error {
	accepted, err := r.store.ReadAcceptedProjectContract(ctx, r.ProjectContractBinding())
	if errors.Is(err, projectcontext.ErrReviewPending) {
		// No accepted architecture yet: there is nothing to bind to.
		return nil
	}
	if err != nil {
		return err
	}
	if commit == "" {
		if commit, err = gitMarshal(ctx, dir, "rev-parse", "HEAD"); err != nil {
			return err
		}
	}
	tree, err := gitMarshal(ctx, dir, "rev-parse", commit+"^{tree}")
	if err != nil {
		return err
	}
	ref := projectcontext.ContractRef{ID: accepted.Contract.ID, Revision: accepted.Contract.Revision, Digest: accepted.Digest}
	if err = r.store.RecordArchitectureCommit(ctx, r.ProjectContractBinding(), store.ArchitectureCommit{Commit: commit, Tree: tree, Contract: ref, Event: event, Task: task}); err != nil {
		return err
	}
	bindings, err := r.store.ArchitectureCommitsFor(ctx, r.ProjectContractBinding(), []string{commit})
	if err != nil {
		return err
	}
	note, err := json.Marshal(map[string]any{"marshal_architecture": bindings[commit]})
	if err != nil {
		return err
	}
	if _, err = gitMarshal(ctx, dir, "notes", "--ref="+architectureNotesRef, "add", "-f", "-m", string(note), commit); err != nil {
		return fmt.Errorf("the binding is stored but its git note was not written: %w", err)
	}
	return nil
}

// ArchitectureAt is the architecture that applied at a commit: the binding
// of the commit itself, or of its nearest first-parent ancestor that has one.
type ArchitectureAt struct {
	Requested   string                     `json:"requested"`
	Commit      string                     `json:"commit"`
	Bound       bool                       `json:"bound"`
	Exact       bool                       `json:"exact"`
	BoundCommit string                     `json:"bound_commit,omitempty"`
	Distance    int                        `json:"commits_since_binding"`
	Bindings    []store.ArchitectureCommit `json:"bindings,omitempty"`
	Contract    *projectcontext.Contract   `json:"contract,omitempty"`
	Reason      string                     `json:"reason,omitempty"`
}

var commitArgument = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._/~^@{}-]{0,199}$`)

// architectureSearchDepth bounds the first-parent walk.
const architectureSearchDepth = 5000

// ArchitectureAtCommit answers "which architecture applied at this commit"
// from recorded bindings only; it never infers one. component, when set,
// keeps only that part and the parts inside it.
func (r *Runtime) ArchitectureAtCommit(ctx context.Context, commit, component string) (ArchitectureAt, error) {
	out := ArchitectureAt{Requested: commit}
	if r == nil || r.store == nil {
		return out, errors.New("no project runtime")
	}
	if commit == "" {
		commit = "HEAD"
	}
	if !commitArgument.MatchString(commit) || strings.Contains(commit, "..") {
		return out, errors.New("commit must be a commit id, branch, tag or HEAD expression")
	}
	root := r.ProjectRoot()
	sha, err := gitMarshal(ctx, root, "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return out, errors.New("no such commit in this repository")
	}
	out.Commit = sha
	list, err := gitMarshal(ctx, root, "rev-list", "--first-parent", "--max-count=5000", sha)
	if err != nil {
		return out, err
	}
	ancestors := strings.Fields(list)
	found, err := r.store.ArchitectureCommitsFor(ctx, r.ProjectContractBinding(), ancestors)
	if err != nil {
		return out, err
	}
	for i, c := range ancestors {
		bindings := found[c]
		if len(bindings) == 0 {
			continue
		}
		newest := bindings[len(bindings)-1]
		contract, err := r.store.ReadProjectContractRevision(ctx, r.ProjectContractBinding(), newest.Contract)
		if err != nil {
			return out, err
		}
		if component != "" {
			if contract, err = componentSubtree(contract, component); err != nil {
				return out, err
			}
		}
		out.Bound, out.Exact, out.BoundCommit, out.Distance, out.Bindings, out.Contract = true, i == 0, c, i, bindings, &contract
		return out, nil
	}
	out.Reason = "No accepted architecture is recorded at or before this commit: it was made before Marshal kept the record, or outside a Marshal run."
	if len(ancestors) == architectureSearchDepth {
		out.Reason = "No accepted architecture is recorded in the last 5000 first-parent commits before this one."
	}
	return out, nil
}

// componentSubtree keeps one component and every part inside it.
func componentSubtree(c projectcontext.Contract, id string) (projectcontext.Contract, error) {
	inside := map[string]bool{id: true}
	for changed := true; changed; {
		changed = false
		for _, v := range c.Components {
			if !inside[v.ID] && inside[v.Parent] {
				inside[v.ID], changed = true, true
			}
		}
	}
	kept := []projectcontext.Component{}
	for _, v := range c.Components {
		if inside[v.ID] {
			kept = append(kept, v)
		}
	}
	if len(kept) == 0 {
		return c, errors.New("this architecture revision has no component " + id)
	}
	c.Components = kept
	var logic []projectcontext.Lifecycle
	for _, lifecycle := range c.Logic {
		if inside[lifecycle.Component] {
			logic = append(logic, lifecycle)
		}
	}
	c.Logic = logic
	return c, nil
}

// ArchitectureHistoryEntry is one recorded binding; for a component, its
// entry in that revision and whether it or its lifecycles changed.
type ArchitectureHistoryEntry struct {
	store.ArchitectureCommit
	Component *projectcontext.Component `json:"component,omitempty"`
	Changed   bool                      `json:"component_changed,omitempty"`
}

// ArchitectureHistory lists recorded bindings, newest first.
func (r *Runtime) ArchitectureHistory(ctx context.Context, component string, limit int) ([]ArchitectureHistoryEntry, error) {
	if r == nil || r.store == nil {
		return nil, errors.New("no project runtime")
	}
	list, err := r.store.ArchitectureCommitHistory(ctx, r.ProjectContractBinding(), limit)
	if err != nil {
		return nil, err
	}
	entries := make([]ArchitectureHistoryEntry, len(list))
	type componentRevision struct {
		Component *projectcontext.Component
		Logic     []projectcontext.Lifecycle
	}
	revisions := map[projectcontext.ContractRef]componentRevision{}
	for i, b := range list {
		entries[i].ArchitectureCommit = b
		if component == "" {
			continue
		}
		revision, ok := revisions[b.Contract]
		if !ok {
			c, err := r.store.ReadProjectContractRevision(ctx, r.ProjectContractBinding(), b.Contract)
			if err != nil {
				return nil, err
			}
			for _, v := range c.Components {
				if v.ID == component {
					revision.Component = &v
					break
				}
			}
			revision.Logic = c.LifecyclesByComponent()[component]
			revisions[b.Contract] = revision
		}
		entries[i].Component = revision.Component
	}
	// Oldest to newest, mark where the component's entry changed.
	for i := len(entries) - 2; i >= 0 && component != ""; i-- {
		before, after := revisions[entries[i+1].Contract], revisions[entries[i].Contract]
		b, _ := json.Marshal(before)
		a, _ := json.Marshal(after)
		entries[i].Changed = string(a) != string(b)
	}
	return entries, nil
}
