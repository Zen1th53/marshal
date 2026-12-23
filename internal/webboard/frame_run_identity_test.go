package webboard

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

func TestReadOnlyFrameRunIdentity(t *testing.T) {
	b := fixtureRunning()
	b.Top.Run = "run 123456"
	b.EarlierRuns = []vm.RunTasks{{ID: "RUN-999"}}
	s := Server{ctx: t.Context(), source: func() vm.Board { return b }}
	var previous []byte
	for _, id := range []string{"RUN-1796971328144061000", "RUN-1796971328144062000", ""} {
		b.CurrentRunID = id
		body, key, _, err := s.encodeCurrentFrame(0)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(previous, key) {
			t.Fatal("run replacement or removal did not change the stream key")
		}
		previous = key
		var fields map[string]any
		if err := json.Unmarshal(body, &fields); err != nil {
			t.Fatal(err)
		}
		got, present := fields["currentRunId"]
		if present != (id != "") || present && got != id {
			t.Fatalf("currentRunId = %v, present %t, want %q", got, present, id)
		}
		if _, ok := fields["act"]; ok || bytes.Contains(body, []byte("RUN-999")) {
			t.Fatal("read-only frame exposed actions or a collapsed history ID")
		}
		var legacy struct {
			V      int    `json:"v"`
			Screen string `json:"screen"`
			Tasks  []Task `json:"tasks"`
		}
		if err := json.Unmarshal(body, &legacy); err != nil || legacy.V != 1 || legacy.Screen != "running" || len(legacy.Tasks) != len(b.Tasks) {
			t.Fatalf("legacy frame decode failed: %+v, %v", legacy, err)
		}
	}
}

func TestFrameRunIdentityPrivacy(t *testing.T) {
	for _, id := range []string{"session-private", "RUN-secret", "RUN-1?token=private", "/private/project",
		" RUN-1", "RUN-1\n", "run 123456", "RUN-", "RUN-12345678901234567890"} {
		body, err := encodeFrame(FromBoard(vm.Board{CurrentRunID: id}))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(body, []byte(`"currentRunId"`)) {
			t.Errorf("unexpected run identity for %q", id)
		}
	}
}
