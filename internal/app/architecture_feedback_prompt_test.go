package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
)

// largeAcceptedArchitecture is shaped like the accepted architecture of
// issue #559: a 274-file repository mapped into 30 parts with cited evidence,
// a few lifecycles and 240 extracted or stated connections.
func largeAcceptedArchitecture() map[string]any {
	components := []any{}
	file := 0
	for i := 0; i < 30; i++ {
		files, evidence := []any{}, []any{}
		for j := 0; j < 9 || i == 1 && j < 30 || i == 29 && file < 274; j++ {
			files = append(files, fmt.Sprintf("internal/part%02d/file%03d.go", i, file))
			file++
		}
		for j := 0; j < 6; j++ {
			evidence = append(evidence, fmt.Sprintf("internal/part%02d/file%03d.go:%d-%d observed exported entry point and its callers", i, i*9+j, 10+j, 40+j))
		}
		c := map[string]any{"id": fmt.Sprintf("part%02d", i), "name": fmt.Sprintf("Part %d adapter contract and package", i),
			"responsibility": strings.Repeat(fmt.Sprintf("Part %d owns the rule catalog revisions, validates authored YAML and serves it to the adapters. ", i), 6),
			"technology":     "Go packages and authored YAML", "files": files, "evidence": evidence}
		if i%10 == 0 {
			c["logic"] = []any{map[string]any{"id": fmt.Sprintf("life%02d", i), "component": c["id"], "source": fmt.Sprintf("internal/part%02d/file%03d.go#Run", i, i*9),
				"steps": []any{map[string]any{"id": "a", "label": "Load", "kind": "step", "lane": "main", "order": 0}, map[string]any{"id": "b", "label": "Serve", "kind": "step", "lane": "main", "order": 1}}}}
		}
		components = append(components, c)
	}
	connections := []any{}
	for i := 0; i < 240; i++ {
		source, target := i%30, (i*7+1)%30
		if source == target {
			target = (target + 1) % 30
		}
		connections = append(connections, map[string]any{"id": fmt.Sprintf("edge%03d", i), "source": fmt.Sprintf("part%02d", source), "target": fmt.Sprintf("part%02d", target),
			"label": fmt.Sprintf("rule catalog revision %d read through the adapter contract", i), "protocol": "Go call", "access": "R"})
	}
	return map[string]any{"title": "Rules service", "purpose": "Serve authored rule catalogs", "summary": "Accepted map of the repository",
		"components": components, "connections": connections, "constraints": []any{"Rules are authored in YAML"}, "assumptions": []any{}, "workers": []any{}}
}

func largeFeedbackEnvelope(t *testing.T, architecture map[string]any, requestType, text string) json.RawMessage {
	t.Helper()
	components := architecture["components"].([]any)
	connections := architecture["connections"].([]any)
	display := map[string]any{"language": "English", "components": map[string]any{}, "connections": map[string]any{}}
	for _, v := range components {
		c := v.(map[string]any)
		display["components"].(map[string]any)[c["id"].(string)] = map[string]any{"name": c["name"], "responsibility": c["responsibility"]}
	}
	for _, v := range connections {
		e := v.(map[string]any)
		display["connections"].(map[string]any)[e["id"].(string)] = map[string]any{"label": e["label"], "caption": "short"}
	}
	selection := map[string]any{
		"anchor":     map[string]any{"kind": "area", "component_ids": []any{"part01", "part02"}, "connection_ids": []any{"edge001", "edge002"}},
		"components": []any{components[1], components[2]}, "connections": []any{connections[1], connections[2]},
	}
	return architectureTestJSON(t, map[string]any{"protocol_version": 1, "request_id": "0123456789abcdef01234567", "revision": 1, "digest": "sha256:x",
		"architecture": architecture, "selection": selection, "request_type": requestType, "request": text, "language": "English", "display": display})
}

func TestArchitectureFeedbackOnLargeAcceptedArchitectureFits(t *testing.T) {
	architecture := largeAcceptedArchitecture()
	envelope := largeFeedbackEnvelope(t, architecture, "comment", "Why do the adapter contract and the rule catalog both read the YAML revisions?")
	before, err := marshalEnvelopeSize("codex", "Review this owner feedback. Feedback envelope: "+string(envelope), `{"architecture":`+marshalArchitectureSchema+`}`)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("issue #559 request before the fix: %d bytes (cap %d)", before, marshalModelEnvelopeBytes)
	if before <= marshalModelEnvelopeBytes {
		t.Fatalf("fixture does not reproduce the refusal: %d bytes", before)
	}
	prompt, schema, summarised, err := architectureFeedbackTurn(envelope, false, architectureFeedbackPromptBytes)
	if err != nil {
		t.Fatal(err)
	}
	minimal, _, shortened, err := architectureFeedbackTurn(envelope, false, architectureFeedbackMinimalBytes)
	if err != nil {
		t.Fatal(err)
	}
	least, _ := marshalEnvelopeSize("codex", minimal, schema)
	t.Logf("most summarised retry: %d bytes, lists shortened: %d", least, len(shortened))
	if !shortened["components\x00part01"] || !strings.Contains(minimal, "Why do the adapter contract") || !strings.Contains(minimal, `"edge002"`) {
		t.Fatal("the summarised retry lost the request or its selection")
	}
	after, _ := marshalEnvelopeSize("codex", prompt, schema)
	t.Logf("issue #559 request after the fix: %d bytes (cap %d), lists shortened: %d", after, marshalModelEnvelopeBytes, len(summarised))
	if after > architectureFeedbackPromptBytes+16<<10 || len(summarised) != 0 {
		t.Fatalf("request still %d bytes", after)
	}
	for _, want := range []string{"Why do the adapter contract", `"part01"`, `"edge002"`, "internal/part01/file009.go", "architecture_outline", `"part17"`} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q", want)
		}
	}
	var input struct{ Architecture, Selection json.RawMessage }
	_ = json.Unmarshal(envelope, &input)
	reply := architectureTestJSON(t, map[string]any{"status": "answered", "reply": "Both read the same revision through the adapter.", "questions": []any{}, "components": []any{}, "connections": []any{}})
	got, err := architectureFeedbackResult(input.Architecture, input.Selection, "comment", false, summarised, reply)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Status       string          `json:"status"`
		Architecture json.RawMessage `json:"architecture"`
	}
	if err := json.Unmarshal(got, &result); err != nil || result.Status != "answered" {
		t.Fatalf("result = %s, %v", got, err)
	}
	if !jsonEquivalent(result.Architecture, architectureTestJSON(t, architecture)) {
		t.Fatal("a comment changed the architecture")
	}
}

func TestArchitectureFeedbackChangeRequestMergesSelectedObjects(t *testing.T) {
	architecture := largeAcceptedArchitecture()
	envelope := largeFeedbackEnvelope(t, architecture, "change", "Rename part 1 to Rule catalog.")
	revised := map[string]any{}
	for k, v := range architecture["components"].([]any)[1].(map[string]any) {
		revised[k] = v
	}
	revised["name"] = "Rule catalog"
	var input struct{ Architecture, Selection json.RawMessage }
	_ = json.Unmarshal(envelope, &input)
	reply := architectureTestJSON(t, map[string]any{"status": "proposed_change", "reply": "Renamed.", "questions": []any{}, "components": []any{revised}, "connections": []any{}})
	got, err := architectureFeedbackResult(input.Architecture, input.Selection, "change", false, nil, reply)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Architecture map[string]any `json:"architecture"`
	}
	if err := json.Unmarshal(got, &result); err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	_ = json.Unmarshal(architectureTestJSON(t, architecture), &want)
	want["components"].([]any)[1].(map[string]any)["name"] = "Rule catalog"
	if !reflect.DeepEqual(result.Architecture, want) {
		t.Fatal("merged revision differs from the current one plus the selected change")
	}

	outside := map[string]any{}
	for k, v := range architecture["components"].([]any)[5].(map[string]any) {
		outside[k] = v
	}
	outside["name"] = "Unexpected"
	reply = architectureTestJSON(t, map[string]any{"status": "proposed_change", "reply": "Renamed.", "questions": []any{}, "components": []any{outside}, "connections": []any{}})
	if _, err := architectureFeedbackResult(input.Architecture, input.Selection, "change", false, nil, reply); !errors.Is(err, errFeedbackOutsideSelection) {
		t.Fatalf("change outside the selection = %v", err)
	}
}

func TestArchitectureFeedbackSummarisesSelectionInsteadOfRefusing(t *testing.T) {
	architecture := largeAcceptedArchitecture()
	envelope := largeFeedbackEnvelope(t, architecture, "comment", "Explain.")
	compact, summarised, err := architectureFeedbackPromptEnvelope(envelope, 2<<10)
	if err != nil {
		t.Fatal(err)
	}
	if !summarised["components\x00part01"] || !strings.Contains(string(compact), "connections_omitted") {
		t.Fatalf("summarised = %v", summarised)
	}
	limit := model.NewLimitError(projectcontext.ErrBudget, model.Limit{Kind: "provider_envelope", Subject: "Marshal model request", ActualBytes: 130 << 10, CapBytes: 112 << 10})
	text := architectureFeedbackError(limit).Error()
	for _, want := range []string{"130.0 KiB", "18.0 KiB over", "112.0 KiB limit", "Retry request"} {
		if !strings.Contains(text, want) {
			t.Fatalf("error %q lacks %q", text, want)
		}
	}
}
