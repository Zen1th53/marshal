//go:build !governed

package constitution

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMarshalProtocolKeepsOneProjectArchitecture(t *testing.T) {
	protocol, err := MarshalProtocol()
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"next revision of the one project contract", "removed:true", "whole project's top-level", "connection's carries", "Tie each confirmed requirement", "[Architecture of the project]", "supersedes_digest"} {
		if !strings.Contains(protocol, rule) {
			t.Errorf("protocol lacks %q", rule)
		}
	}
	for _, rule := range []string{"top-level areas or planes", "components[].parent", "carries, protocol and", "contract.logic", "owner's acceptance of that exact revision", "Function status comes from docs/features.yaml", "Pass next_cursor as cursor", "contract_json strings in order"} {
		if !strings.Contains(protocol, rule) {
			t.Errorf("protocol lacks compound drafting instruction %q", rule)
		}
	}
	_, example, ok := strings.Cut(protocol, "Example contract fragment:\n")
	example, _, _ = strings.Cut(example, "\nIf refused")
	if !ok || !json.Valid([]byte(example)) {
		t.Fatalf("invalid contract example: %s", example)
	}
}
