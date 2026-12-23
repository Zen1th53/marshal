package app

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	ct "github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/store"
)

func TestMemoryListNamesTheProvider(t *testing.T) {
	r, ctx := memoryOperatorRuntime(t)
	ownerTestMemory(t, r, "MEM-synthetic-known", nil)
	ownerTestMemory(t, r, "MEM-synthetic-unknown", func(rec *model.MemoryRecordV2) { rec.ExtMeta = nil })
	page, err := r.OwnerMemoryList(ctx, MemoryOwnerQuery{View: MemoryOwnerViewAwaiting})
	if err != nil || len(page.Entries) != 2 {
		t.Fatalf("list %+v %v", page, err)
	}
	for _, e := range page.Entries {
		want := map[string]string{"MEM-synthetic-known": "codex"}[e.ID]
		if e.Provider != want {
			t.Errorf("%s names %q, want %q", e.ID, e.Provider, want)
		}
	}
	rec, err := r.OwnerMemoryRecord(ctx, "MEM-synthetic-known")
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if raw, err := json.Marshal(rec); err != nil || json.Unmarshal(raw, &wire) != nil || wire["provider"] != "codex" {
		t.Fatalf("the single record lost its provider: %v %v", wire["provider"], err)
	}
}

func TestFailedAnswerKeepsWhy(t *testing.T) {
	const secret = "synthetic-private-value"
	s := newTranscriptTest(t, secret)
	end := func(id, text string, failed bool) string {
		t.Helper()
		transcriptTurnState(t, s, 1, id, TranscriptQueued)
		transcriptTurnState(t, s, 1, id, TranscriptRunning)
		records := transcriptObserve(t, s, 1, ct.Event{Kind: ct.EventResult, TurnID: id, Text: text, IsError: failed})
		last := records[len(records)-1]
		if last.Event.IsError != failed || last.Event.Text != "" {
			t.Fatalf("%s ended as %+v", id, last.Event)
		}
		return string(last.JournalNote.Detail)
	}
	if got := end("a", "The model is overloaded.\nTry "+secret+" later", true); !strings.HasPrefix(got, "The model is overloaded.") || strings.Contains(got, secret) || strings.Contains(got, "\n") {
		t.Errorf("the reason is %q", got)
	}
	if got := end("b", strings.Repeat("long words ", 200), true); len(got) == 0 || len(got) > transcriptNoteBytes {
		t.Errorf("a long reason has %d bytes", len(got))
	}
	// An interruption is not a reason, and a good answer has none.
	for id, text := range map[string]string{"c": "interrupted", "d": ""} {
		if got := end(id, text, true); got != "" {
			t.Errorf("%q is given as the reason %q", text, got)
		}
	}
	if got := end("e", "all done", false); got != "" {
		t.Errorf("a complete answer has the reason %q", got)
	}
}

func TestSettingsSayWhatIsEmpty(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	st, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := st.InitProject(t.Context(), model.Project{ID: "empty", Repository: "/empty", DefaultBranch: "main", PackVersion: "6.0.0"}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := readControlSettings(t.Context(), st, "empty", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	empty := 0
	for _, row := range snapshot.Rows {
		if row.Empty != (row.Value == "" && row.Effective == "") {
			t.Errorf("%s with %q, %q says empty %t", row.Key, row.Value, row.Effective, row.Empty)
		}
		if row.Empty {
			empty++
		}
	}
	if empty == 0 {
		t.Error("no setting of a new project is empty")
	}
}
