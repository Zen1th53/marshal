package netpolicy

import "testing"

func FuzzRuleValidationNeverPanics(f *testing.F) {
	f.Add("rule-github", "github.com", string(ProtocolTCP), 443, string(ActionAllow))
	f.Add("", "", "smtp", 0, "unknown")

	f.Fuzz(func(t *testing.T, id, host, protocol string, port int, action string) {
		rule := Rule{ID: RuleID(id), HostPattern: host, Protocol: Protocol(protocol), Ports: []int{port}, Action: Action(action)}
		_ = rule.Validate()
	})
}
