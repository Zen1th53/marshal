package limits

import (
	"encoding/json"
	"testing"
)

// The windows of the plan keep their names; those of a model and of extra usage say
// whose they are.
func TestRead(t *testing.T) {
	if span("P9223372036854775807W") != 0 {
		t.Error("overflowing window")
	}
	all := Read(json.RawMessage(`{"pools":[
		{"poolId":"plan","label":"Plan usage","meters":[{"label":"5-hour limit","usedPercent":10,"window":"PT5H","resetsAt":"2026-10-06T18:00:00Z"},{"label":"Weekly limit","usedPercent":20,"window":"P7D","resetsAt":"soon"}]},
		{"poolId":"seven_day_opus","label":"Opus weekly","meters":[{"label":"Weekly limit","usedPercent":30,"window":"P7D"}]},
		{"poolId":"extra_usage","label":"Extra usage","meters":[{"label":"Monthly spend limit","usedPercent":40},{"label":"No figure"}]}]}`))
	names := ""
	for _, l := range all {
		names += l.Name + "(" + l.Pool + ") "
	}
	if names != "5-hour limit() Weekly limit() Opus weekly(Opus) Extra usage: Monthly spend limit(Extra usage) " || all[0].Resets.IsZero() || !all[1].Resets.IsZero() {
		t.Errorf("%q", names)
	}
	all = Read(json.RawMessage(`{"pools":[{"poolId":"a_model","meters":[{"label":"5h limit","usedPercent":100}]},{"poolId":"codex","meters":[{"label":"5h limit","usedPercent":10}]}]}`))
	if len(all) != 2 || all[0].Pool == "" || all[0].Name != "Another limit: 5h limit" || all[1].Pool != "" || all[1].Name != "5h limit" {
		t.Errorf("the plan was not found by its name: %+v", all)
	}
	all = Read(json.RawMessage(`{"pools":[{"poolId":"spark","label":"Spark","meters":[{"usedPercent":100},{"usedPercent":-1}]}]}`))
	if len(all) != 1 || all[0].Pool != "Spark" {
		t.Fatalf("model counted as plan: %+v", all)
	}
	if all = Read(json.RawMessage(`{}`)); len(all) != 0 {
		t.Error("an answer without pools was read")
	}
}
