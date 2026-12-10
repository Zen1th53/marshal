package proposalmcp

import (
	"slices"
	"testing"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
)

// The reassign proposal may name the worker's model and effort next to the
// provider; a field it does not have is still refused.
func TestReassignProposalTakesModelAndEffort(t *testing.T) {
	for _, valid := range []string{
		`{"action":"reassign","task_id":"T1","target_worker":"agy","model":"gemini-4-neon","effort":"high"}`,
		`{"action":"reassign","task_id":"T1","target_worker":"codex"}`,
		`{"action":"reassign","task_id":"T1","target_worker":"codex","model":"gpt-6.2-sol"}`,
		`{"action":"reassign","task_id":"T1","target_worker":"codex","model":"gpt-6.2-sol","effort":"high"}`,
	} {
		if err := ValidateProposal([]byte(valid)); err != nil {
			t.Errorf("%s refused: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		`{"action":"reassign","task_id":"T1","target_worker":"gemini"}`,
		`{"action":"reassign","task_id":"T1","target_worker":"codex","model":7}`,
		`{"action":"reassign","task_id":"T1","target_worker":"codex","effort":["high"]}`,
		`{"action":"reassign","task_id":"T1","target_worker":"codex","speed":"fast"}`,
		`{"action":"reassign","task_id":"T1","model":"gpt-6.2-sol","effort":"high"}`,
	} {
		if err := ValidateProposal([]byte(invalid)); err == nil {
			t.Errorf("%s accepted", invalid)
		}
	}
}

func TestOrderProviderSchemaUsesWorkerProviders(t *testing.T) {
	var providers []string
	for _, branch := range ProposalSchema()["oneOf"].([]any) {
		fields := branch.(map[string]any)["properties"].(map[string]any)
		if slices.Contains(fields["action"].(map[string]any)["enum"].([]string), "order") {
			providers, _ = fields["provider"].(map[string]any)["enum"].([]string)
			break
		}
	}
	if !slices.Equal(providers, providerspec.WorkerIDs()) {
		t.Fatalf("order provider enum = %v", providers)
	}
	const order = `{"action":"order","title":"Add an example","instructions":"Add an example to README.md","acceptance":["One example"],"files":["README.md"],"check":"test -s README.md","provider":"agy","model":"gemini-4-neon","effort":"high"}`
	if err := ValidateProposal([]byte(order)); err != nil {
		t.Fatal(err)
	}
}
