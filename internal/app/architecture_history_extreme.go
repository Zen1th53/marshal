//go:build !governed

package app

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

func (r *Runtime) previousProjectContract(ctx context.Context, c projectcontext.Contract) (projectcontext.Contract, error) {
	if c.Revision == 1 {
		return projectcontext.Contract{}, nil
	}
	return r.store.ReadProjectContractRevision(ctx, r.ProjectContractBinding(), projectcontext.ContractRef{ID: c.ID, Revision: c.Revision - 1, Digest: c.SupersedesDigest})
}

func (r *Runtime) configureArchitectureHistory(config *architecturereview.Config) {
	config.Conformance = r.architectureProgress
	config.History = func(ctx context.Context, revision int64) (json.RawMessage, error) {
		list, err := r.store.ProjectContractRevisions(ctx, r.ProjectContractBinding())
		if err != nil {
			return nil, err
		}
		if revision == 0 {
			return json.Marshal(map[string]any{"revisions": list})
		}
		for _, entry := range list {
			if entry.Revision != revision {
				continue
			}
			base, err := r.previousProjectContract(ctx, entry.Contract)
			if err != nil {
				return nil, err
			}
			language, err := r.ApprovedMarshalLanguage()
			if err != nil {
				return nil, err
			}
			seed, err := contractReviewSeedFor(entry.Contract, entry.Digest, language, base)
			if err != nil {
				return nil, err
			}
			layouts, err := architecturereview.GenericLayouts(seed.Architecture)
			if err != nil {
				return nil, err
			}
			return json.Marshal(map[string]any{"revision": entry.Revision, "base_revision": base.Revision, "date": entry.Date, "goal": entry.Goal, "run": entry.Run, "accepted_by": entry.AcceptedBy, "architecture": seed.Architecture, "ui": seed.UI, "layouts": layouts, "read_only": true})
		}
		return nil, fmt.Errorf("no accepted architecture revision %d in the available history", revision)
	}
}

// namePartChanges tells for each part which accepted revision changed it last
// and for which goal. A part it cannot tell this of stays without it.
func (r *Runtime) namePartChanges(ctx context.Context, snapshot *architectureworkspace.Snapshot) {
	list, err := r.store.ProjectContractRevisions(ctx, r.ProjectContractBinding())
	if err != nil {
		return
	}
	goals := map[string]string{}
	goal := func(id string) string {
		if text, known := goals[id]; known || id == "" {
			return text
		}
		if revisions, err := r.store.ListGoalRevisions(ctx, id); err == nil && len(revisions) > 0 {
			goals[id] = chattransport.OneLine(revisions[len(revisions)-1].DesiredOutcome, 200)
		}
		return goals[id]
	}
	left := map[string]bool{}
	for id := range snapshot.Parts {
		left[id] = true
	}
	// The list is newest first.
	for i, entry := range list {
		var base projectcontext.Contract
		if i+1 < len(list) && list[i+1].Revision == entry.Revision-1 {
			base = list[i+1].Contract
		} else if entry.Revision > 1 {
			return
		}
		changes := projectcontext.ContractChanges(base, entry.Contract)
		changed := map[string]bool{}
		for _, c := range changes.Components {
			if c.Change != projectcontext.ChangeExisting {
				changed[c.ID] = true
			}
		}
		for _, c := range changes.Connections {
			if c.Change != projectcontext.ChangeExisting {
				changed[c.From] = true
			}
		}
		for id := range changed {
			if !left[id] {
				continue
			}
			delete(left, id)
			part := snapshot.Parts[id]
			part.Change = &architectureworkspace.PartChange{Revision: entry.Revision, Goal: goal(entry.Goal)}
			snapshot.Parts[id] = part
		}
		if len(left) == 0 {
			return
		}
	}
}
