package projectcontext

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

func scopedContract() []Component {
	return []Component{
		{ID: "web", Responsibility: "Pages", Paths: []string{"web"}, Dependencies: []string{"api"}},
		{ID: "login", Responsibility: "Sign in", Paths: []string{"web/login"}, Parent: "web"},
		{ID: "api", Responsibility: "HTTP", Paths: []string{"internal/api"}, Dependencies: []string{"store"}},
		{ID: "store", Responsibility: "Data", Paths: []string{"internal/store"}},
		{ID: "billing", Responsibility: "Invoices", Paths: []string{"billing"}, Dependencies: []string{"api"}},
		{ID: "reports", Responsibility: "Reports", Paths: []string{"reports"}},
	}
}

func TestScopeOf(t *testing.T) {
	s := ScopeOf(Contract{Components: scopedContract()}, []string{"login"})
	got := strings.Join([]string{strings.Join(s.Own, ","), strings.Join(s.Containers, ","), strings.Join(s.Dependencies, ","), strings.Join(s.Consumers, ","), strings.Join(s.Others, ",")}, " | ")
	if got != "login | web | api |  | billing,reports,store" {
		t.Fatalf("scope = %s", got)
	}
	s = ScopeOf(Contract{Components: scopedContract()}, []string{"api"})
	if strings.Join(s.Consumers, ",") != "billing,web" || strings.Join(s.Dependencies, ",") != "store" {
		t.Fatalf("scope = %+v", s)
	}
}

// A task selection receives its own parts, the parts containing them and the
// parts they may use in full, and only the names of every other part. A
// planning selection, or one naming no known part, keeps the whole contract.
func TestPacketHonoursTheTaskSelection(t *testing.T) {
	m := canonicalGoalDeliveryManifest(t, model.GoalContract{ID: "GOAL-current", Revision: 1, DesiredOutcome: "bounded"})
	m.Contract.Components = scopedContract()
	m.Contract.Connections = []Connection{{From: "api", To: "store", Carries: "orders"}, {From: "billing", To: "api", Carries: "invoices"}}
	digest, err := m.Contract.CanonicalDigest()
	if err != nil {
		t.Fatal(err)
	}
	m.Binding.Contract.Digest = digest
	render := func(sel Selection) (ids []string, others []string, carries []string, scope []string) {
		t.Helper()
		m.Selection = sel
		p, err := Render(m, 32<<10)
		if err != nil {
			t.Fatal(err)
		}
		var envelope struct {
			Components      []Component    `json:"components"`
			OtherComponents []ComponentRef `json:"other_components"`
			Connections     []Connection   `json:"connections"`
			Scope           []string       `json:"scope"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(p.Text, packetHeader)), &envelope); err != nil {
			t.Fatal(err)
		}
		for _, v := range envelope.Components {
			ids = append(ids, v.ID)
		}
		for _, v := range envelope.OtherComponents {
			others = append(others, v.ID)
		}
		for _, c := range envelope.Connections {
			carries = append(carries, c.Carries)
		}
		return ids, others, carries, envelope.Scope
	}
	ids, others, carries, scope := render(Selection{TaskID: "T1", Components: []string{"login"}, Paths: []string{"web/login"}})
	if strings.Join(ids, ",") != "api,login,web" || strings.Join(others, ",") != "billing,reports,store" || strings.Join(carries, ",") != "orders,invoices" || strings.Join(scope, ",") != "login" {
		t.Fatalf("scoped packet: parts %v, others %v, connections %v, scope %v", ids, others, carries, scope)
	}
	for _, sel := range []Selection{{Mode: SelectionPlanning}, {TaskID: "T1"}, {TaskID: "T1", Components: []string{"unknown"}}, {TaskID: "T1", Components: []string{"web", "api", "billing", "reports"}}} {
		if ids, others, _, scope = render(sel); len(ids) != 6 || others != nil || scope != nil {
			t.Fatalf("selection %+v narrowed the whole contract: %v %v", sel, ids, others)
		}
	}
}
