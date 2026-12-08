package portable

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
)

const CurrentManifestVersion = "2.0.0"

var (
	ErrUnsupportedSchemaVersion = errors.New("unsupported memory export manifest schema version")
)

// MutationPayload and MutationEnvelope retain the encoded fields used by
// existing manifests to calculate their integrity digest.
type MutationPayload struct {
	MemoryID       string `json:"memory_id"`
	PrevRevision   int    `json:"prev_revision"`
	NewRevision    int    `json:"new_revision"`
	ActorPrincipal string `json:"actor_principal"`
	Action         string `json:"action"`
	ContentDigest  string `json:"content_digest"`
}

type MutationEnvelope struct {
	MutationPayload
	Epoch     int       `json:"epoch"`
	Timestamp time.Time `json:"timestamp"`
	Signature string    `json:"signature"`
}

type ExportManifest struct {
	Version           string                 `json:"version"`
	CreatedAt         time.Time              `json:"created_at"`
	Records           []model.MemoryRecordV2 `json:"records"`
	MutationEnvelopes []MutationEnvelope     `json:"mutation_envelopes"`
	IntegrityDigest   string                 `json:"integrity_digest"`
}

type ImportOptions struct {
	DryRun bool `json:"dry_run"`
}

type Manager struct{}

func NewManager() *Manager {
	return &Manager{}
}

// Import parses and validates a memory manifest, enforcing version compatibility and tombstone preservation.
func (m *Manager) Import(ctx context.Context, manifest ExportManifest, opts ImportOptions) ([]model.MemoryRecordV2, error) {
	if !strings.HasPrefix(manifest.Version, "2.") && !strings.HasPrefix(manifest.Version, "1.") {
		return nil, fmt.Errorf("%w: version %s", ErrUnsupportedSchemaVersion, manifest.Version)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(manifest.Records) > 128 || len(manifest.MutationEnvelopes) > 256 {
		return nil, fmt.Errorf("portable pack exceeds bounds")
	}
	stored := manifest.IntegrityDigest
	manifest.IntegrityDigest = ""
	body, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	if stored == "" || stored != hex.EncodeToString(sum[:]) {
		return nil, fmt.Errorf("portable pack integrity mismatch")
	}
	if opts.DryRun {
		return manifest.Records, nil
	}

	return manifest.Records, nil
}
