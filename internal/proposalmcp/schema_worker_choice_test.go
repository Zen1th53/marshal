package proposalmcp

import "testing"

// The reassign proposal may name the worker's model and effort next to the
// provider; a field it does not have is still refused.
func TestReassignProposalTakesModelAndEffort(t *testing.T) {
	for _, valid := range []string{
		`{"action":"reassign","task_id":"T1","target_worker":"codex"}`,
		`{"action":"reassign","task_id":"T1","target_worker":"codex","model":"gpt-6.2-sol"}`,
		`{"action":"reassign","task_id":"T1","target_worker":"codex","model":"gpt-6.2-sol","effort":"high"}`,
	} {
		if err := ValidateProposal([]byte(valid)); err != nil {
			t.Errorf("%s refused: %v", valid, err)
		}
	}
	for _, invalid := range []string{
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
