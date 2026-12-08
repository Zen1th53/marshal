package portable_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/memory/mutation"
	"github.com/Zen1th53/marshal/internal/memory/portable"
	"github.com/Zen1th53/marshal/internal/model"
)

func sealManifest(t *testing.T, pack portable.ExportManifest) portable.ExportManifest {
	t.Helper()
	raw, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	pack.IntegrityDigest = fmt.Sprintf("%x", sha256.Sum256(raw))
	return pack
}

func TestT157PortableMemoryImport(t *testing.T) {
	ctx := context.Background()
	mgr := portable.NewManager()
	now := time.Now().UTC()

	records := []model.MemoryRecordV2{
		{
			ID:         "MEM-EXPORT-01",
			Title:      "Canonical Architecture Fact",
			Body:       "Use SQLite WAL mode",
			Lifecycle:  model.MemoryDurable,
			Authority:  model.AuthorityOperator,
			ObservedAt: now,
		},
		{
			ID:         "MEM-TOMBSTONE-01",
			Title:      "Obsolete Config",
			Body:       "Deleted config item",
			Lifecycle:  model.MemoryTombstoned,
			ObservedAt: now,
		},
	}

	envelopes := []mutation.MutationEnvelope{
		{
			MutationPayload: mutation.MutationPayload{
				MemoryID:      "MEM-EXPORT-01",
				NewRevision:   1,
				ContentDigest: "digest-1",
			},
			Epoch: 1,
		},
	}

	manifest := sealManifest(t, portable.ExportManifest{
		Version: "1.0.0", CreatedAt: now, Records: records, MutationEnvelopes: envelopes,
	})

	importedRecords, err := mgr.Import(ctx, manifest, portable.ImportOptions{DryRun: false})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(importedRecords) != 2 {
		t.Fatalf("expected 2 imported records, got %d", len(importedRecords))
	}

	// Tombstone preservation
	if importedRecords[1].Lifecycle != model.MemoryTombstoned {
		t.Fatalf("expected tombstone lifecycle preserved, got: %s", importedRecords[1].Lifecycle)
	}

	// Unknown future version rejected
	badManifest := manifest
	badManifest.Version = "99.0.0"
	_, err = mgr.Import(ctx, badManifest, portable.ImportOptions{DryRun: false})
	if !errors.Is(err, portable.ErrUnsupportedSchemaVersion) {
		t.Fatalf("expected ErrUnsupportedSchemaVersion for future version 99.0.0, got: %v", err)
	}
}
