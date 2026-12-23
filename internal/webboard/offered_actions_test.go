package webboard

import "testing"

// The page's newer actions carry only what their capability named.
func TestNewActionsTakeNothingElse(t *testing.T) {
	deny := Command{Op: "task/deny-task", Target: Target{Kind: "task", ID: "T1"}, RunID: "run", AttemptID: "attempt", Payload: SettingPayload{ApprovalID: "approval"}}
	if !validCommandTarget(deny) || !validWorkPayload(deny) {
		t.Fatal("a refusal of a task's request is not taken")
	}
	deny.Payload.ApprovalID = ""
	if validWorkPayload(deny) {
		t.Fatal("a refusal that names no request is taken")
	}
	for _, op := range []string{"team/tools.reconnect", "team/update.install"} {
		c := Command{Op: op, Target: Target{Kind: "team", ID: "marshal"}, AttemptID: "binding"}
		if !IsTeamOp(op) || !validCommandTarget(c) || !validTeamPayload(c) {
			t.Fatalf("%s is not taken", op)
		}
		for name, p := range map[string]SettingPayload{"value": {Value: "v9.9.9"}, "provider": {Provider: "codex"}, "key": {Key: "x"}} {
			if c.Payload = p; validTeamPayload(c) {
				t.Errorf("%s takes a %s from the page", op, name)
			}
		}
	}
}
