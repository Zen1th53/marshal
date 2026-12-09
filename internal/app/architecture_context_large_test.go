package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/architecturereview"
)

// largeArchitectureFixture is the shape of an architecture drafted from a
// real codebase: tens of parts and hundreds of links read from the imports.
func largeArchitectureFixture(parts, links int) json.RawMessage {
	components := make([]any, parts)
	for i := range components {
		components[i] = map[string]any{"id": fmt.Sprintf("part-%03d", i), "name": fmt.Sprintf("part %d", i),
			"responsibility": strings.Repeat("Owns one area of the code and its helpers. ", 6), "technology": "Go",
			"files": []any{fmt.Sprintf("pkg/part%03d/*", i)}, "evidence": []any{}}
	}
	connections := make([]any, links)
	for i := range connections {
		source, target := i%parts, (i*7+1)%parts
		if source == target {
			target = (target + 1) % parts
		}
		connections[i] = map[string]any{"id": fmt.Sprintf("link-%04d", i), "source": fmt.Sprintf("part-%03d", source), "target": fmt.Sprintf("part-%03d", target),
			"label": "imports helpers", "protocol": "import", "origin": "extracted", "imports": "helpers, types, errors", "change": "new"}
	}
	raw, _ := json.Marshal(map[string]any{"title": "Large", "purpose": "A large real project", "components": components, "connections": connections, "constraints": []any{}, "assumptions": []any{}, "workers": []any{}})
	return raw
}

// An accepted architecture over 128 KiB was saved by the review but refused
// as "policy denied" by every runtime reader, which blocked planning, the
// architecture command and every later revision until the state was removed.
func TestBrowserArchitectureContextReadsLargeAcceptedArchitecture(t *testing.T) {
	runtime := browserContextRuntime(t)
	proposal := largeArchitectureFixture(40, 400)
	view, err := architecturereview.GenericLayouts(proposal)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(runtime.layout.RuntimeDir, "architecture", "review")
	review, err := architecturereview.New(architecturereview.Config{Context: t.Context(), Project: runtime.ProjectIdentity(), ArchitectureID: "large", StateDir: directory, Proposal: proposal, Layouts: view})
	if err != nil {
		t.Fatal(err)
	}
	state, err := review.State()
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(state, &value); err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(map[string]any{"protocol_version": architecturereview.Version, "action": "approve", "revision": value["revision"], "digest": value["digest"], "ui_digest": value["ui_digest"], "language": value["language"], "builders_digest": value["builders_digest"]})
	if _, err := review.Apply(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(directory, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() <= 128<<10 {
		t.Fatalf("fixture state is %d bytes; it must exceed the old 128 KiB reader limit", info.Size())
	}
	raw, err := runtime.acceptedArchitectureContext(t.Context(), runtime.layout.Root)
	if err != nil {
		t.Fatalf("large accepted architecture refused: %v", err)
	}
	if err := runtime.RequireArchitectureAcceptance(t.Context()); err != nil {
		t.Fatalf("large accepted architecture not accepted: %v", err)
	}
	compact := compactBrowserArchitecture(raw)
	if len(compact) >= len(raw)/2 || len(compact) > 64<<10 {
		t.Fatalf("compacted architecture %d bytes from %d", len(compact), len(raw))
	}
	var packet map[string]any
	if err := json.Unmarshal(compact, &packet); err != nil {
		t.Fatal(err)
	}
	if packet["status"] != "accepted" || packet["digest"] != value["digest"] || len(packet["architecture"].(map[string]any)["connections"].([]any)) != 400 {
		t.Fatalf("compaction lost the binding or links: %v %v", packet["status"], packet["digest"])
	}
}
