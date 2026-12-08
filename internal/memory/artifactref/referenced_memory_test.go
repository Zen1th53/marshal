package artifactref_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Zen1th53/marshal/internal/memory/artifactref"
	"github.com/Zen1th53/marshal/internal/model"
)

func TestT156MultimodalArtifactReferencedMemory(t *testing.T) {
	ctx := context.Background()
	mgr := artifactref.NewManager()

	// 1. Register artifact (Screenshot of UI layout failure)
	art := artifactref.ArtifactRef{
		Digest:           "sha256:d8a94b54e7d9834190c1f21132a0d924",
		Path:             "artifacts/ui_error_screenshot.png",
		Kind:             artifactref.ArtifactImageScreenshot,
		ScopeID:          "tenant-alpha",
		ExtractorVersion: "ocr-v1.2",
	}
	mgr.RegisterArtifact(art)

	// 2. Create memory observation bound to artifact
	rec := model.MemoryRecordV2{
		ID:        "MEM-UI-OBS-01",
		ScopeID:   "tenant-alpha",
		Title:     "UI Alignment Bug",
		Body:      "Button overflows container on 1080p resolution",
		Lifecycle: model.MemoryDurable,
	}

	boundRec, err := mgr.BindMemoryToArtifact(ctx, rec, art.Digest)
	if err != nil {
		t.Fatalf("BindMemoryToArtifact: %v", err)
	}
	if boundRec.ArtifactDigest != art.Digest {
		t.Fatalf("expected artifact digest bound to memory record, got: %s", boundRec.ArtifactDigest)
	}

	foreign := rec
	foreign.ScopeID = "tenant-unauthorized-beta"
	_, err = mgr.BindMemoryToArtifact(ctx, foreign, art.Digest)
	if !errors.Is(err, artifactref.ErrUnauthorizedArtifactAccess) {
		t.Fatalf("cross-tenant artifact binding error = %v, want permission denial", err)
	}
}
