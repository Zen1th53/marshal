package limits

import (
	"encoding/json"
	"testing"
)

// The windows of the plan keep their names; those of a model and of extra usage say
// whose they are.
func TestRead(t *testing.T) {
	all, ok := Read(json.RawMessage(`{"pools":[
		{"poolId":"plan","label":"Plan usage","meters":[{"label":"5-hour limit","usedPercent":10,"window":"PT5H","resetsAt":"2026-10-06T18:00:00Z"},{"label":"Weekly limit","usedPercent":20,"window":"P7D","resetsAt":"soon"}]},
		{"poolId":"seven_day_opus","label":"Opus weekly","meters":[{"label":"Weekly limit","usedPercent":30,"window":"P7D"}]},
		{"poolId":"extra_usage","label":"Extra usage","meters":[{"label":"Monthly spend limit","usedPercent":40},{"label":"No figure"}]}]}`))
	names := ""
	for _, l := range all {
		names += l.Name + "(" + l.Pool + ") "
	}
	if !ok || names != "5-hour limit() Weekly limit() Opus weekly(Opus weekly) Extra usage: Monthly spend limit(Extra usage) " || all[0].Resets.IsZero() || !all[1].Resets.IsZero() {
		t.Errorf("%q", names)
	}
	if _, ok := Read(json.RawMessage(`{}`)); ok {
		t.Error("an answer without pools was read")
	}
}
