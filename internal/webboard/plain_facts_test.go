package webboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	ct "github.com/Zen1th53/marshal/internal/chattransport"
)

func TestFrameCarriesEarlierGauges(t *testing.T) {
	plain := fixtureRunning()
	b := fixtureRunning()
	b.System.History = []vm.Gauge{{At: time.Date(2026, 11, 2, 14, 0, 0, 0, time.UTC), CPUPct: 12, MemPct: 34, TempC: -1}}
	raw, err := json.Marshal(FromBoard(b).System)
	if err != nil || !strings.Contains(string(raw), `"history":[{"at":"2026-11-02T14:00:00Z","cpuPct":12,"memPct":34,"tempC":-1}]`) {
		t.Fatalf("%s %v", raw, err)
	}
	if !bytes.Equal(frameKey(t, plain), frameKey(t, b)) {
		t.Fatal("a new gauge reading makes a new frame")
	}
}

func TestProjectNoticeUntilThePageConfirms(t *testing.T) {
	waiting := vm.Notice{ID: "auto-locked-1", Text: "This project is now in Manual."}
	s := startTest(t, func() vm.Board {
		b := fixtureRunning()
		b.ProjectNotice = waiting
		return b
	})
	notice := func() *Notice {
		t.Helper()
		var f Frame
		if err := json.Unmarshal([]byte(readBody(t, get(t, s, http.MethodGet, "/api/board", "", s.token))), &f); err != nil {
			t.Fatal(err)
		}
		return f.ProjectNotice
	}
	ack := []byte(`{"action":"ack-project-notice","value":"auto-locked-1"}`)
	if r, _ := post(t, s, ack, nil); r.StatusCode != http.StatusNotFound {
		t.Fatal(r.Status)
	}
	fail := true
	s.ConfigureProjectNotice(func(_ context.Context, id string) error {
		if fail || id != waiting.ID {
			return errors.New("not saved")
		}
		waiting = vm.Notice{}
		return nil
	})
	if r, _ := post(t, s, ack, func(h http.Header) { h.Del("Origin") }); r.StatusCode != http.StatusForbidden {
		t.Fatal(r.Status)
	}
	if r, _ := post(t, s, ack, nil); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatal(r.Status)
	}
	if n := notice(); n == nil || n.ID != "auto-locked-1" || n.Text != "This project is now in Manual." {
		t.Fatalf("the notice is %+v", n)
	}
	fail = false
	if r, got := post(t, s, ack, nil); r.StatusCode != http.StatusOK || got.Status != "done" {
		t.Fatal(r.Status, got)
	}
	if n := notice(); n != nil {
		t.Fatalf("a confirmed notice came again: %+v", n)
	}
}

func TestFailedTurnSaysWhy(t *testing.T) {
	s := Server{actKey: []byte("synthetic")}
	turn := func(end vm.ThreadRecord) ThreadTurn {
		t.Helper()
		end.SessionID, end.Seq = "synthetic-session", 2
		end.Event.TurnID, end.Event.Kind = "synthetic-turn", ct.EventResult
		thread := s.threadForFrame("synthetic-session", []vm.ThreadRecord{
			{SessionID: "synthetic-session", Seq: 1, Turn: ct.Turn{Owner: true, ID: "synthetic-turn", Text: "go on"}, State: vm.ThreadRunning}, end}, []string{"hidden-value"})
		if thread == nil || len(thread.Turns) != 1 {
			t.Fatalf("thread %+v", thread)
		}
		return thread.Turns[0]
	}
	why := vm.RecordDetail{Detail: "The model is overloaded near hidden-value."}
	got := turn(vm.ThreadRecord{Event: ct.Event{IsError: true}, RecordDetail: why})
	if got.State != "failed" || !strings.HasPrefix(got.Advice, "The model is overloaded near ") || strings.Contains(got.Advice, "hidden-value") || got.Cut != "" {
		t.Fatalf("a failed turn: %+v", got)
	}
	if got := turn(vm.ThreadRecord{Event: ct.Event{IsError: true}}); got.State != "failed" || got.Advice != "" {
		t.Fatalf("a failed turn without a reason: %+v", got)
	}
	if got := turn(vm.ThreadRecord{RecordDetail: why}); got.State != "complete" || got.Advice != "" {
		t.Fatalf("a complete turn: %+v", got)
	}
}

func TestDetailsNameTheReviewersModel(t *testing.T) {
	s := startTest(t, nil)
	src := (&evidence{run: "R", commit: "c1"}).source()
	src.Details = func(context.Context) RunDetails {
		return RunDetails{Run: "R", Scope: "R", Tasks: []TaskEvidence{{Task: "T1", Reviewer: "marshal:codex", ReviewerModel: "synthetic-model",
			Earlier: []EarlierReview{{Attempt: 1, Verdict: "return", Reviewer: "marshal:claude", ReviewerModel: "synthetic-older"}}}, {Task: "T2", Reviewer: "marshal:agy"}}}
	}
	s.ConfigureDetails(src)
	var reply struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if code := read(t, s, "/api/details?run=R", &reply); code != http.StatusOK || len(reply.Tasks) != 2 {
		t.Fatalf("details %d %+v", code, reply)
	}
	first := reply.Tasks[0]
	if first["reviewer"] != "marshal:codex" || first["reviewerModel"] != "synthetic-model" || first["earlier"].([]any)[0].(map[string]any)["reviewerModel"] != "synthetic-older" {
		t.Fatalf("first task %+v", first)
	}
	if model, ok := reply.Tasks[1]["reviewerModel"]; ok {
		t.Fatalf("an unknown model is sent as %q", model)
	}
}

func TestMemoryCardsNameTheProvider(t *testing.T) {
	s := startTest(t, nil)
	s.ConfigureMemory(MemorySource{
		List: func(context.Context, MemoryQuery) (MemoryList, error) {
			return MemoryList{Entries: []MemoryEntry{{ID: "MEM-0a1b", Provider: "claude"}, {ID: "MEM-0a1c"}}}, nil
		},
		Record: func(context.Context, string) (MemoryRecord, error) { return MemoryRecord{}, errors.New("not asked") },
	})
	var list struct {
		Entries []map[string]any `json:"entries"`
	}
	if code := read(t, s, "/api/memory", &list); code != http.StatusOK || len(list.Entries) != 2 {
		t.Fatalf("memory %d %+v", code, list)
	}
	if _, known := list.Entries[1]["provider"]; list.Entries[0]["provider"] != "claude" || known {
		t.Fatalf("entries %+v", list.Entries)
	}
}
