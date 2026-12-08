package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// GeneratedRevision is the next revision of the accepted architecture as
// Marshal wrote it from the code, with no model, and what it changes.
type GeneratedRevision struct {
	Contract projectcontext.Contract `json:"contract"`
	Digest   string                  `json:"digest"`
	// Changed is false when the accepted architecture already says what
	// the code does.
	Changed bool `json:"changed"`
	// Adopted is set when the accepted architecture was legacy and this
	// revision makes it compiled.
	Adopted bool               `json:"adopted,omitempty"`
	Dropped []archconform.Pair `json:"dropped,omitempty"`
	Built   []archconform.Pair `json:"built,omitempty"`
	// NewUses are uses the accepted architecture does not allow. They are
	// left out: the owner allows each one in this revision or returns the
	// change to the worker.
	NewUses      []archconform.PairSites    `json:"new_uses,omitempty"`
	Allowed      []archconform.Pair         `json:"allowed,omitempty"`
	Counts       []archconform.CountChange  `json:"counts,omitempty"`
	Removed      []string                   `json:"removed,omitempty"`
	DroppedPaths []string                   `json:"dropped_paths,omitempty"`
	Proposed     []archconform.ProposedPart `json:"proposed,omitempty"`
	NeedsReview  []string                   `json:"needs_review,omitempty"`
	// NewMemory counts inventory entries the accepted architecture did not
	// classify; the revision keeps each as context only.
	NewMemory int `json:"new_memory,omitempty"`
	// Problems are what submit refuses in the revision; Status and
	// Failures are its check against the same files.
	Problems []string              `json:"problems,omitempty"`
	Status   archconform.Status    `json:"status"`
	Failures int                   `json:"failures"`
	Unknown  []archconform.Finding `json:"unknown,omitempty"`
	// Registered is set when the revision became the pending architecture.
	Registered bool `json:"registered"`
}

// generatedRevisionOf reads the working tree or the integrated commit that
// the run is waiting to deliver.
func generatedRevisionOf(ctx context.Context, root, commit string, accepted projectcontext.Contract, allow []archconform.Pair) (GeneratedRevision, archconform.Sync, error) {
	var tree archconform.Tree
	var err error
	if commit == "" {
		tree, err = archtree.WorkingTree(ctx, root)
	} else {
		tree, err = archtree.Commit(ctx, root, commit)
	}
	if err != nil {
		return GeneratedRevision{}, archconform.Sync{}, fmt.Errorf("read project package layout: %w", err)
	}
	x, err := archconform.Extract(tree, archconform.ExtractOptions{Names: true})
	if err != nil {
		return GeneratedRevision{}, archconform.Sync{}, fmt.Errorf("read the project's imports: %w", err)
	}
	sync, err := archconform.SyncExtraction(accepted, x, archconform.SyncOptions{Allow: allow})
	if err != nil {
		return GeneratedRevision{}, sync, fmt.Errorf("write the next revision from the code: %w", err)
	}
	digest, err := sync.Contract.CanonicalDigest()
	if err != nil {
		return GeneratedRevision{}, sync, err
	}
	return GeneratedRevision{Contract: sync.Contract, Digest: digest, Changed: sync.Changed, Adopted: sync.Adopted, Dropped: sync.Dropped, Built: sync.Built, NewUses: sync.NewUses,
		Allowed: sync.Allowed, Counts: sync.Counts, Removed: sync.Removed, DroppedPaths: sync.DroppedPaths, Proposed: sync.Proposed, NeedsReview: sync.NeedsReview,
		Problems: sync.Admission.Problems(), Status: sync.Report.Status, Failures: len(sync.Report.Findings), Unknown: sync.Report.Unknown}, sync, nil
}
