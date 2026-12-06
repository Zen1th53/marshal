//go:build !governed && unix

package proposalmcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/archconform"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// A structure-only draft is kept small enough to come back named in one
// frame. The draft is measured without the frame's envelope, so the
// allowance left for the envelope must cover the real one.
func TestStructureDraftNamingAllowanceCoversTheFrameEnvelope(t *testing.T) {
	c := projectcontext.Contract{FormatVersion: projectcontext.FormatVersion, Project: projectcontext.ProjectBinding{CanonicalID: "shop", StorageID: "shop"},
		ID: "architecture", Revision: 1, Purpose: "Not described", Invariants: []string{"Every source file belongs to exactly one part"}, ReviewedInventoryDigest: strings.Repeat("0", 64)}
	for i := 0; i < archconform.SkeletonParts; i++ {
		c.Components = append(c.Components, projectcontext.Component{ID: fmt.Sprintf("internal-part-%02d", i), Responsibility: fmt.Sprintf("Not described: %d Go files in internal/part/%02d <&>", i+1, i), Paths: []string{fmt.Sprintf("internal/part/%02d", i)}})
	}
	naming, err := archconform.NamingBytes(c)
	if err != nil {
		t.Fatal(err)
	}
	const envelopeReserve = 1 << 10
	if allowance := MaxFrameBytes - archconform.SkeletonNamingBytes; allowance < envelopeReserve {
		t.Fatalf("the naming budget leaves %d bytes for the envelope, need at least %d", allowance, envelopeReserve)
	}
	type proposal struct {
		Action          string                  `json:"action"`
		ExpectedVersion int64                   `json:"expected_version"`
		Contract        projectcontext.Contract `json:"contract"`
	}
	args, err := json.Marshal(struct {
		SubmissionID string   `json:"submission_id"`
		Proposal     proposal `json:"proposal"`
	}{strings.Repeat("0", 32), proposal{"project-contract", 0, c}})
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeRequest(Config{Namespace: statepath.DirName, Endpoint: "/tmp/x/broker.sock", Capability: strings.Repeat("a", 64)}, "project_contract_submit", args)
	if err != nil {
		t.Fatal(err)
	}
	if envelope := len(frame) - naming; envelope < 0 || envelope > envelopeReserve {
		t.Fatalf("the frame is %d bytes for a naming submission measured at %d: the envelope takes %d, the reserve is %d", len(frame), naming, envelope, envelopeReserve)
	}
}
