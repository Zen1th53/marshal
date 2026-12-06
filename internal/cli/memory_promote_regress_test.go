package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// Promote makes owner memory, so it makes the confirm checks: past the
// confirmed budget one plan carries a candidate is refused, and otherwise it
// is confirmed with the confirm result. Saved memory is not promoted.
func TestMemoryPromoteMakesTheConfirmChecks(t *testing.T) {
	ctx := context.Background()
	repo := cliRepo(t)
	if _, err := app.Bootstrap(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	rt, err := app.Open(ctx, repo.Path())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	write := func(id string, lifecycle model.MemoryLifecycle, authority model.MemoryAuthority) {
		t.Helper()
		rec := model.MemoryRecordV2{ID: id, ProjectID: rt.ProjectID(), Kind: model.MemoryKindSemantic, Lifecycle: lifecycle, Confidence: model.ConfidenceInferred, Authority: authority, Title: "Rule " + id, Body: "Rule " + id + ".", Scope: string(model.ScopeProject), ScopeID: rt.ProjectID(), ObservedAt: now, ValidFrom: now, CreatedAt: now, UpdatedAt: now, Source: model.MemorySource{Kind: "runtime_service", Reference: "marshal"}, ExtMeta: map[string]any{model.MemoryExtMetaCategory: "requirement"}}
		if err := rt.Store().WriteMemoryV2(ctx, rec); err != nil {
			t.Fatal(err)
		}
	}
	write("MEM-candidate-a", model.MemoryCandidate, model.AuthorityAgent)
	write("MEM-candidate-b", model.MemoryCandidate, model.AuthorityAgent)
	write("MEM-saved", model.MemoryDurable, model.AuthorityAgent)
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	asOwnerTerminal(t)
	promote := func(id string, args ...string) (string, string, int) {
		return runCLIOwner(t, repo.Path(), memoryConsentToken(id)+"\n", append(append([]string{}, args...), "memory", "promote", id)...)
	}
	if _, stderr, code := promote("MEM-saved"); code == 0 || !strings.Contains(stderr, "only candidate or verified") {
		t.Fatalf("promote of saved memory: code=%d stderr=%q", code, stderr)
	}
	stdout, stderr, code := promote("MEM-candidate-a", "--json")
	var res struct {
		Status        string `json:"status"`
		ContractStale *bool  `json:"contract_stale"`
	}
	if code != 0 || json.Unmarshal([]byte(stdout), &res) != nil || res.Status != "PROMOTED_OK" || res.ContractStale == nil {
		t.Fatalf("promote: code=%d out=%q stderr=%q", code, stdout, stderr)
	}
	// Fill the confirmed set to what one plan carries.
	if rt, err = app.Open(ctx, repo.Path()); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < projectcontext.MaximumRequiredMemoryRefs; i++ {
		write(fmt.Sprintf("MEM-full-%03d", i), model.MemoryDurable, model.AuthorityOperator)
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := promote("MEM-candidate-b"); code == 0 || !strings.Contains(stderr, "one plan carries at most") {
		t.Fatalf("promote past the budget: code=%d stderr=%q", code, stderr)
	}
}

// review-legacy --confirm says the contract is out of date only when a
// confirm made it so; with no accepted contract it never does.
func TestMemoryReviewLegacyContractNoticeOnlyWhenStale(t *testing.T) {
	repo := cliRepo(t)
	if _, err := app.Bootstrap(context.Background(), repo.Path()); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, stderr, code := runCLI(t, repo.Path(), "--json", "memory", "remember", fmt.Sprintf("Req %d", i), fmt.Sprintf("Requirement %d.", i), "--category=requirement"); code != 0 {
			t.Fatalf("remember: code=%d stderr=%q", code, stderr)
		}
	}
	asOwnerTerminal(t)
	out, stderr, code := runCLIOwner(t, repo.Path(), "confirm 2\n", "memory", "review-legacy", "--confirm")
	if code != 0 || !strings.Contains(out, "confirmed=2") {
		t.Fatalf("review-legacy: code=%d out=%q stderr=%q", code, out, stderr)
	}
	if strings.Contains(out, app.MemoryNoticeContractStale) {
		t.Fatalf("contract notice with no accepted contract:\n%s", out)
	}
}
