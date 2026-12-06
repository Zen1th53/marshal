//go:build !governed

package app

import (
	"context"
	"fmt"
	"sort"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
)

// architectureSnapshot indexes one commit for the exact rules a compiled
// architecture is held to: every file with its mode, the scope the tree's
// own files prove, and the manifests that decide how imports resolve. It
// reads Git objects only.
func architectureSnapshot(ctx context.Context, dir, commit string) (*archconform.Snapshot, error) {
	tree, err := archtree.Commit(ctx, dir, commit)
	if err != nil {
		return nil, fmt.Errorf("architecture: %w", err)
	}
	snap, err := archconform.NewSnapshot(tree)
	if err != nil {
		return nil, fmt.Errorf("architecture: cannot read %s: %w", commit, err)
	}
	return snap, nil
}

// architectureExactIntroduced are the undeclared uses in files at the
// candidate that the same files did not have at the base, and what could not
// be decided at the candidate. Each side is read and resolved in its own
// snapshot.
func architectureExactIntroduced(m *archconform.Map, before, after *archconform.Snapshot, files []string) (introduced, unknowns []archconform.Finding, err error) {
	key := func(f archconform.Finding) string { return f.File + "\x00" + f.Part + "\x00" + f.Uses }
	old := map[string]bool{}
	if before != nil {
		findings, _, err := archconform.CheckChanged(m, before, files, nil)
		if err != nil {
			return nil, nil, err
		}
		for _, f := range findings {
			if f.Kind == archconform.KindUndeclaredDependency {
				old[key(f)] = true
			}
		}
	}
	findings, unknowns, err := archconform.CheckChanged(m, after, files, nil)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, f := range findings {
		if f.Kind == archconform.KindUndeclaredDependency && !old[key(f)] && !seen[key(f)] {
			seen[key(f)] = true
			introduced = append(introduced, f)
		}
	}
	return introduced, unknowns, nil
}

// architectureExactEmptied are the active parts that owned a deleted file
// (directly or through a part inside them) and own no file in the snapshot.
func architectureExactEmptied(m *archconform.Map, snap *archconform.Snapshot, deleted []string) []string {
	suspects := map[string]bool{}
	for _, f := range deleted {
		if owner := m.Owner(f); owner != "" {
			for _, x := range m.Ancestors(owner) {
				suspects[x] = true
			}
		}
	}
	if len(suspects) == 0 {
		return nil
	}
	parts := make([]string, 0, len(suspects))
	for part := range suspects {
		parts = append(parts, part)
	}
	left := m.OwnedFiles(snap, parts)
	var emptied []string
	for _, part := range parts {
		if !left[part] {
			emptied = append(emptied, part)
		}
	}
	sort.Strings(emptied)
	return emptied
}

// architectureAllSources are the changed files and every source file of
// the snapshots held to the rules, each once.
func architectureAllSources(changed []string, snaps ...*archconform.Snapshot) []string {
	seen := map[string]bool{}
	var out []string
	add := func(files []string) {
		for _, f := range files {
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		}
	}
	add(changed)
	for _, s := range snaps {
		add(s.Sources())
	}
	return out
}
