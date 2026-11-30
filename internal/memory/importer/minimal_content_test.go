package importer

import (
	"encoding/json"
	"testing"
)

func TestTrivialUserTurnsDoNotCreateCandidates(t *testing.T) {
	for _, text := range []string{"Hello.", "hu", "hi there!", "thank you", "ok", "do it"} {
		raw, _ := json.Marshal(SessionTranscript{SessionID: "session", Provider: "claude", Messages: []Message{{Role: "user", Content: text}}})
		result, err := NewSessionImporter(Config{}).ImportRawJSON(t.Context(), "project", raw, false)
		if err != nil || len(result.ImportedRecords) != 0 || result.SkippedCount != 1 {
			t.Fatalf("%q: %+v %v", text, result, err)
		}
	}
	for _, text := range []string{"Fix cursor placement", "port=8080", "The project uses SQLite", "first", "AKIAIOSFODNN7EXAMPLE"} {
		if !meaningfulUserContent(text) {
			t.Fatalf("lost project content: %s", text)
		}
	}
}
