package app

import (
	"context"
	"fmt"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/archtree"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// What a structure-only draft says where a model would describe the
// project: nothing but what Marshal counted or enforces itself.
const (
	structureContractID = "architecture"
	structurePurpose    = archconform.NotDescribed + ": the structure of the project as Marshal read it from the code"
	structureInvariant  = "Every source file belongs to exactly one part"
)

// StructureDraft is an architecture Marshal drafted from the code alone:
// no model was asked. Its parts are directories, its dependencies are the
// uses the code has, and no part is described.
type StructureDraft struct {
	Contract projectcontext.Contract `json:"contract"`
	Digest   string                  `json:"digest"`
	Parts    int                     `json:"parts"`
	// Bytes is the compiled draft; NamingBytes the draft as a submission
	// that names its parts.
	Bytes       int `json:"bytes"`
	NamingBytes int `json:"naming_bytes"`
	// Opened are the directories split into their own parts.
	Opened   []string              `json:"opened,omitempty"`
	Status   archconform.Status    `json:"status"`
	Grouping *archconform.Grouping `json:"grouping,omitempty"`
	// Registered is set when the draft became the pending architecture.
	Registered bool `json:"registered"`
}

// structureDraftOf drafts the working tree of root into base.
func structureDraftOf(ctx context.Context, root, commit string, base projectcontext.Contract) (StructureDraft, archconform.StructureDraft, error) {
	readTree := archtree.WorkingTree
	if commit != "" {
		readTree = func(ctx context.Context, root string) (archconform.Tree, error) {
			return archtree.Commit(ctx, root, commit)
		}
	}
	tree, err := readTree(ctx, root)
	if err != nil {
		return StructureDraft{}, archconform.StructureDraft{}, fmt.Errorf("read project package layout: %w", err)
	}
	x, err := archconform.Extract(tree, archconform.ExtractOptions{Names: true})
	if err != nil {
		return StructureDraft{}, archconform.StructureDraft{}, fmt.Errorf("read the project's imports: %w", err)
	}
	draft, err := archconform.Skeleton(base, x, archconform.SkeletonOptions{})
	if err != nil {
		return StructureDraft{}, draft, fmt.Errorf("draft the architecture from the code: %w", err)
	}
	digest, err := draft.Contract.CanonicalDigest()
	if err != nil {
		return StructureDraft{}, draft, err
	}
	return StructureDraft{Contract: draft.Contract, Digest: digest, Parts: len(draft.Contract.Components), Bytes: draft.Bytes, NamingBytes: draft.NamingBytes,
		Opened: draft.Opened, Status: draft.Report.Status, Grouping: draft.Report.Grouping}, draft, nil
}

func structureBase(project projectcontext.ProjectBinding) projectcontext.Contract {
	return projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: project, ID: structureContractID, Revision: 1,
		Purpose: structurePurpose, Invariants: []string{structureInvariant}}
}
