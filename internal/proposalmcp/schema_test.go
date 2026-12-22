package proposalmcp

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// proposalExample returns a minimal well-shaped proposal for action, with
// every required key and no optional one.
func proposalExample(action string) map[string]any {
	values := map[string]any{
		"id": "task-1", "allow": true, "reason": "because", "language": "en",
		"question": "Which?", "choices": `["a","b"]`, "card": `[]`, "ids": `["task-1"]`,
		"key": "acceptance-mode", "value": "marshal", "path": "/abs/path", "provider": "codex",
		"task_id": "task-1", "target_worker": "claude", "fresh_session": true,
		"title": "Add mul", "instructions": "Add mul(a, b) to calc.py.", "acceptance": []string{"mul works"},
		"notice_id": "notice-1", "commands": []string{"python3 -m pytest -q"},
		"files": []string{"calc.py"}, "check": "python3 -m pytest -q", "stage": "architecture",
	}
	out := map[string]any{"action": action}
	required, _, _ := ProposalActionKeys(action)
	for _, k := range required {
		out[k] = values[k]
	}
	return out
}

func TestProposalSchemaMatchesLiveAcceptedActions(t *testing.T) {
	want := []string{"decide", "intake", "ask", "requirements", "hold", "release", "setting", "continue", "read", "memory", "accept", "return", "approve", "amend-approve", "amend-deny", "close", "resume", "deliver", "amend", "amend-checks", "architecture", "retry", "reassign", "harness-verify", "goal", "approve-task", "order", "stage"}
	if !slices.Equal(LiveProposalActions, want) {
		t.Fatalf("live actions = %v, want %v", LiveProposalActions, want)
	}
	if len(actionKeys) != len(want) {
		t.Fatalf("keys table has %d actions, want %d", len(actionKeys), len(want))
	}
	schema := ProposalSchema()
	var described []string
	for _, b := range schema["oneOf"].([]any) {
		branch := b.(map[string]any)
		described = append(described, branch["properties"].(map[string]any)["action"].(map[string]any)["const"].(string))
		for _, name := range branch["propertyNames"].(map[string]any)["enum"].([]string) {
			if schema["properties"].(map[string]any)[name] == nil {
				t.Errorf("key %q has no type", name)
			}
		}
	}
	slices.Sort(described)
	sorted := slices.Sorted(slices.Values(want))
	if !slices.Equal(described, sorted) {
		t.Fatalf("schema describes %v, want %v", described, sorted)
	}
	if _, err := json.Marshal(schema); err != nil {
		t.Fatal(err)
	}
	for _, action := range want {
		raw, _ := json.Marshal(proposalExample(action))
		if err := ValidateProposal(raw); err != nil {
			t.Errorf("%s example refused: %v", action, err)
		}
	}
	for raw, field := range map[string]string{
		`{"action":"continue","path":"/abs/path","provider":"agy"}`:                             "proposal.provider: must be one of claude, codex",
		`{"action":"retry","task_id":"t","fresh_session":"yes"}`:                                "proposal.fresh_session: must be true or false",
		`{"action":"retry","task_id":"t"}`:                                                      "proposal.fresh_session: required",
		`{"action":"intake","language":"en","lang":"en"}`:                                       "proposal.lang: unknown field",
		`{"action":"decide","id":"q","allow":true,"reason":"` + strings.Repeat("r", 501) + `"}`: "proposal.reason: is 501 bytes; the limit is 500",
		`{"action":"setting","key":"speed","value":"1"}`:                                        "proposal.key: must be one of",
		`{"action":"launch"}`:                 "proposal.action: unknown action",
		`{"action":"close","action":"close"}`: "duplicate",
		`[]`:                                  "proposal: must be a JSON object",
	} {
		err := ValidateProposal([]byte(raw))
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%s: error %v, want %q", raw, err, field)
		}
	}
}

func TestManualReturnStageSchema(t *testing.T) {
	raw := []byte(`{"action":"stage","stage":"return","task_id":"order-1","value":"Lowercase the rest"}`)
	if err := ValidateProposal(raw); err != nil {
		t.Fatal(err)
	}
}

// The chat's stage edit takes the task's new check, typed and bounded like an
// order's check.
func TestManualEditStageSchemaTakesCheck(t *testing.T) {
	raw := []byte(`{"action":"stage","stage":"edit","task_id":"order-1","check":"go build ./..."}`)
	if err := ValidateProposal(raw); err != nil {
		t.Fatal(err)
	}
	if _, optional, _ := ProposalActionKeys("stage"); !slices.Contains(optional, "check") {
		t.Fatalf("stage's optional keys = %v, want check among them", optional)
	}
	long := `{"action":"stage","stage":"edit","task_id":"order-1","check":"` + strings.Repeat("x", 1001) + `"}`
	if err := ValidateProposal([]byte(long)); err == nil || !strings.Contains(err.Error(), "proposal.check: is 1001 bytes; the limit is 1000") {
		t.Fatalf("over-long check = %v, want the limit named", err)
	}
	if err := ValidateProposal([]byte(`{"action":"stage","stage":"edit","task_id":"order-1","check":7}`)); err == nil || !strings.Contains(err.Error(), "proposal.check: must be a string") {
		t.Fatalf("a check that is not text = %v", err)
	}
}

func TestContractSubmissionSchemaNamesFields(t *testing.T) {
	good := `{"action":"project-contract","expected_version":0,"contract":{"format_version":1,"id":"c","revision":1,"purpose":"p","components":[{"id":"a","responsibility":"r","paths":["a"]}],"invariants":["i"],"required":null,"reviewed_inventory_digest":"d"}}`
	if err := ValidateContractSubmission([]byte(good)); err != nil {
		t.Fatalf("well-shaped legacy contract refused: %v", err)
	}
	rich := `{"action":"project-contract","expected_version":0,"contract":{"format_version":1,"id":"c","revision":1,"purpose":"p","components":[{"id":"service","responsibility":"r","paths":["src"]},{"id":"api","parent":"service","responsibility":"r","paths":["src/api"],"dependencies":["store"]},{"id":"store","responsibility":"r","paths":["store"]}],"connections":[{"from":"api","to":"store","carries":"records","protocol":"in-process call","access":"RW"}],"logic":[{"id":"ingest","component":"api","source":"docs/flow.md","steps":[{"id":"ready","label":"Ready","kind":"state","lane":"API","order":0}],"transitions":[{"id":"wait","from":"ready","to":"ready"}]}],"invariants":["i"],"reviewed_inventory_digest":"d"}}`
	if err := ValidateContractSubmission([]byte(rich)); err != nil {
		t.Fatalf("compound contract with connection detail refused: %v", err)
	}
	for _, accessField := range []string{`,"access":""`, ""} {
		raw := strings.Replace(rich, `,"access":"RW"`, accessField, 1)
		if err := ValidateContractSubmission([]byte(raw)); err != nil {
			t.Errorf("optional access field %q refused: %v", accessField, err)
		}
	}
	for raw, field := range map[string]string{
		strings.Replace(good, `"paths":["a"]`, `"paths":"a"`, 1):                                       "proposal.contract.components[0].paths: must be an array",
		strings.Replace(good, `"responsibility":"r",`, ``, 1):                                          "proposal.contract.components[0].responsibility: required",
		strings.Replace(good, `"expected_version":0`, `"expected_version":"0"`, 1):                     "proposal.expected_version: must be an integer",
		strings.Replace(good, `"id":"c"`, `"id":"c","project":{"canonical_id":1,"storage_id":"s"}`, 1): "proposal.contract.project.canonical_id: must be a string",
		strings.Replace(good, `"purpose":"p"`, `"purpose":"p","summary":"s"`, 1):                       "proposal.contract.summary: unknown field",
		strings.Replace(good, `"format_version":1`, `"format_version":2`, 1):                           "proposal.contract.format_version: must be at most 1",
		strings.Replace(rich, `"protocol":"in-process call"`, `"protocol":1`, 1):                       "proposal.contract.connections[0].protocol: must be a string",
		strings.Replace(rich, `"access":"RW"`, `"access":"read/write"`, 1):                             "proposal.contract.connections[0].access: must be one of",
		strings.Replace(rich, `"kind":"state"`, `"kind":"action"`, 1):                                  "proposal.contract.logic[0].steps[0].kind: must be one of",
		strings.Replace(rich, `"order":0`, `"order":-1`, 1):                                            "proposal.contract.logic[0].steps[0].order: must be at least 0",
	} {
		err := ValidateContractSubmission([]byte(raw))
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("error %v, want %q", err, field)
		}
	}
	// Every described key exists in the shape that is checked.
	props := ContractSubmissionSchema()["properties"].(map[string]any)["contract"].(map[string]any)["properties"].(map[string]any)
	for _, k := range []string{"project", "revision", "components", "connections", "logic", "required", "source_anchors", "explicit_dependencies"} {
		if props[k] == nil {
			t.Errorf("contract schema lacks %q", k)
		}
	}
	connection := props["connections"].(map[string]any)["items"].(map[string]any)
	for _, k := range []string{"protocol", "access"} {
		if connection["properties"].(map[string]any)[k] == nil {
			t.Errorf("connection schema lacks %q", k)
		}
	}
	if got := connection["required"].([]string); !slices.Equal(got, []string{"from", "to", "carries"}) {
		t.Errorf("new connection fields are mandatory: %v", got)
	}
	access := connection["properties"].(map[string]any)["access"].(map[string]any)
	if got := access["enum"].([]string); !slices.Contains(got, "") {
		t.Errorf("advertised access values exclude the empty string: %v", got)
	}
}

// The contract shape uses the JSON names of the project contract types, so a
// renamed or added field there cannot leave the description behind.
func TestContractSubmissionSchemaPinsDomainNames(t *testing.T) {
	props := func(n *node) []string {
		var out []string
		for k := range n.props {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	contract := contractSubmission.props["contract"]
	logic := contract.props["logic"].items
	for _, tc := range []struct {
		name string
		v    any
		n    *node
	}{
		{"contract", projectcontext.Contract{}, contract},
		{"project", projectcontext.ProjectBinding{}, contract.props["project"]},
		{"component", projectcontext.Component{}, contract.props["components"].items},
		{"connection", projectcontext.Connection{}, contract.props["connections"].items},
		{"lifecycle", projectcontext.Lifecycle{}, logic},
		{"lifecycle step", projectcontext.LifecycleStep{}, logic.props["steps"].items},
		{"lifecycle transition", projectcontext.LifecycleEdge{}, logic.props["transitions"].items},
		{"memory ref", projectcontext.MemoryRef{}, contract.props["required"].items},
		{"applies", projectcontext.Applicability{}, contract.props["required"].items.props["applies"]},
	} {
		var names []string
		typ := reflect.TypeOf(tc.v)
		for i := range typ.NumField() {
			name, _, _ := strings.Cut(typ.Field(i).Tag.Get("json"), ",")
			if name != "" && name != "-" {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		if got := props(tc.n); !slices.Equal(got, names) {
			t.Errorf("%s: schema keys %v, domain JSON names %v", tc.name, got, names)
		}
	}
}

func TestManualReviewStageProvider(t *testing.T) {
	raw := `{"action":"stage","stage":"review","task_id":"order-1","provider":"codex"}`
	if err := ValidateProposal([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{strings.Replace(raw, "codex", "unknown", 1), strings.Replace(raw, "review", "merge", 1)} {
		if ValidateProposal([]byte(invalid)) == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

// schemaAccepts evaluates the published proposal schema the way a client
// does for the keywords ProposalSchema emits: exactly one oneOf branch, its
// property names, required keys, enums and dependent schemas.
func schemaAccepts(t *testing.T, schema map[string]any, m map[string]any) bool {
	t.Helper()
	raw, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	inEnum := func(prop any, v any) bool {
		p, _ := prop.(map[string]any)
		if c, ok := p["const"]; ok {
			return c == v
		}
		enum, ok := p["enum"].([]any)
		return !ok || slices.Contains(enum, v)
	}
	props := s["properties"].(map[string]any)
	for k, v := range m {
		if p, ok := props[k]; ok && !inEnum(p, v) {
			return false
		}
	}
	matched := 0
	for _, b := range s["oneOf"].([]any) {
		branch := b.(map[string]any)
		ok := true
		bp := branch["properties"].(map[string]any)
		names := branch["propertyNames"].(map[string]any)["enum"].([]any)
		for k, v := range m {
			if !slices.Contains(names, any(k)) {
				ok = false
			}
			if p, has := bp[k]; has && !inEnum(p, v) {
				ok = false
			}
		}
		if req, has := branch["required"].([]any); has {
			for _, k := range req {
				if _, present := m[k.(string)]; !present {
					ok = false
				}
			}
		}
		if deps, has := branch["dependentSchemas"].(map[string]any); has {
			for key, dep := range deps {
				if _, present := m[key]; !present {
					continue
				}
				for k, p := range dep.(map[string]any)["properties"].(map[string]any) {
					if v, present := m[k]; present && !inEnum(p, v) {
						ok = false
					}
				}
			}
		}
		if ok {
			matched++
		}
	}
	return matched == 1
}

// The published schema accepts exactly the proposals ValidateProposal
// accepts, with and without a provider, for every action and every stage.
func TestProposalSchemaMatchesValidatorOnProvider(t *testing.T) {
	schema := ProposalSchema()
	var cases []map[string]any
	for _, action := range LiveProposalActions {
		cases = append(cases, proposalExample(action))
	}
	for _, stage := range ManualChatStages {
		cases = append(cases, map[string]any{"action": "stage", "stage": stage, "task_id": "order-1"})
	}
	for _, base := range cases {
		for _, provider := range []any{nil, "codex", "unknown"} {
			m := map[string]any{}
			for k, v := range base {
				m[k] = v
			}
			if provider != nil {
				m["provider"] = provider
			}
			raw, _ := json.Marshal(m)
			valid := ValidateProposal(raw) == nil
			if got := schemaAccepts(t, schema, m); got != valid {
				t.Errorf("%s: schema accepts %v, ValidateProposal accepts %v", raw, got, valid)
			}
		}
	}
	merge := map[string]any{"action": "stage", "stage": "merge", "task_id": "order-1", "provider": "codex"}
	if schemaAccepts(t, schema, merge) {
		t.Fatal("the published schema accepts a reviewer on a merge stage")
	}
}
