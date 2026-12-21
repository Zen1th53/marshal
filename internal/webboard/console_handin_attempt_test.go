package webboard

import (
	"context"
	"net/http"
	"testing"
)

func TestConsoleHandInAttemptWire(t *testing.T) {
	e := &evidence{run: "R"}
	s := newEvidence(t, false, e)
	src := e.source()
	src.Details = func(context.Context) RunDetails {
		return RunDetails{Run: "R", Scope: "R", Tasks: []TaskEvidence{
			{Task: "old/T1", HandInAttempt: 7, Result: "latest", DiffSubject: "old/T1@latest"},
			{Task: "T1", Result: "legacy"},
			{Task: "T2", HandInAttempt: -1},
		}}
	}
	s.ConfigureDetails(src)
	var reply struct {
		Tasks []map[string]any `json:"tasks"`
	}
	if code := read(t, s, "/api/details?run=R", &reply); code != http.StatusOK || len(reply.Tasks) != 3 {
		t.Fatalf("details %d %+v", code, reply)
	}
	first := reply.Tasks[0]
	if first["handInAttempt"] != float64(7) || first["task"] != "old/T1" || first["result"] != "latest" {
		t.Fatalf("retained hand-in = %+v", first)
	}
	for i, task := range reply.Tasks {
		if _, ok := task["handInAttempt"]; i != 0 && ok {
			t.Errorf("unexpected hand-in number in %+v", task)
		}
		if _, ok := task["manualAttemptId"]; ok {
			t.Errorf("unexpected manual identity in %+v", task)
		}
	}
}
