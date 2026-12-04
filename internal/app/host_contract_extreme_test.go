//go:build !governed

package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/authz"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestProjectContractReadPagesRichArchitecture(t *testing.T) {
	lifecycle := projectcontext.Lifecycle{ID: "request", Component: "api", Source: "docs/flow.md"}
	for i := range 20 {
		id := fmt.Sprintf("step-%02d", i)
		lifecycle.Steps = append(lifecycle.Steps, projectcontext.LifecycleStep{
			ID: id, Label: strings.Repeat(`Handle "注文" & validate \ input `, 4), Lane: "API", Kind: "step", Order: i,
		})
		if i > 0 {
			lifecycle.Transitions = append(lifecycle.Transitions, projectcontext.LifecycleEdge{
				ID: fmt.Sprintf("next-%02d", i), From: fmt.Sprintf("step-%02d", i-1), To: id,
			})
		}
	}
	c := projectcontext.Contract{
		FormatVersion: 1, Project: projectcontext.ProjectBinding{CanonicalID: "project", StorageID: "project"},
		ID: "project", Revision: 1, Purpose: "Handle requests",
		Components: []projectcontext.Component{{ID: "api", Responsibility: "Receive and validate requests", Paths: []string{"api"}}},
		Invariants: []string{"Preserve validated records"}, ReviewedInventoryDigest: "sha256:" + strings.Repeat("a", 64),
		Required: []projectcontext.MemoryRef{}, Logic: []projectcontext.Lifecycle{lifecycle},
	}
	digest, err := c.CanonicalDigest()
	if err != nil {
		t.Fatal(err)
	}
	accepted := store.AcceptedProjectContract{Contract: c, Version: c.Revision, Digest: digest}
	service, owner := &MCPService{}, authz.Principal{}
	raw, err := service.ProjectContractReadPage(t.Context(), owner, accepted, "", 1)
	var joined strings.Builder
	for i := 0; ; i++ {
		if err != nil {
			t.Fatal(err)
		}
		var page struct {
			ContractJSON string `json:"contract_json"`
			Version      int64  `json:"version"`
			Digest       string `json:"digest"`
			Next         string `json:"next_cursor"`
			Qualified    bool   `json:"qualified"`
		}
		if err := json.Unmarshal(raw, &page); err != nil || !contractReadPageFits(raw) ||
			page.ContractJSON == "" || page.Version != accepted.Version || page.Digest != digest || page.Qualified {
			t.Fatalf("invalid inspection page %d (%d bytes): %+v, %v", i, len(raw), page, err)
		}
		joined.WriteString(page.ContractJSON)
		if page.Next == "" {
			if i == 0 {
				t.Fatal("oversized contract fit in one page")
			}
			break
		}
		if i == 0 {
			newer := accepted
			newer.Contract.Revision++
			if _, err := service.projectContractFragment(t.Context(), owner, newer, page.Next); !errors.Is(err, projectcontext.ErrChanged) {
				t.Fatalf("cursor accepted after revision changed: %v", err)
			}
		}
		if i > 20 {
			t.Fatal("inspection pagination did not finish")
		}
		raw, err = service.projectContractFragment(t.Context(), owner, accepted, page.Next)
	}
	want, err := json.Marshal(c)
	if err != nil || joined.String() != string(want) {
		t.Fatalf("paged inspection lost or changed contract bytes: %v", err)
	}
}
