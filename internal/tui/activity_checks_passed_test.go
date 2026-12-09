//go:build linux

package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// Activity says "checks passed" on an acceptance only when the record proves
// it. A check that exited non-zero or did not run is named as such, and an
// owner's acceptance that says nothing about checks claims nothing.
func TestActivityAcceptedSaysChecksPassedOnlyWhenTheyDid(t *testing.T) {
	run := flowRun(marshal.Reviewing, 5, 0, 0)
	accepted := func(n int, data map[string]any) events.Event {
		return events.Event{Sequence: events.Sequence(n), RunID: "R-1", TaskID: taskID(n), Type: events.EventTypeMarshalTaskAccepted, At: flowNow.Add(time.Duration(n-10) * time.Minute), Data: data}
	}
	evs := []events.Event{
		accepted(1, map[string]any{app.AcceptedChecksKey: app.AcceptedChecksPassed}),
		accepted(2, map[string]any{"review_omitted": true, app.AcceptedChecksKey: app.AcceptedChecksFailed}),
		accepted(3, map[string]any{"review_omitted": true, app.AcceptedChecksKey: app.AcceptedChecksNotRun}),
		// Saved by a build that did not record how the checks ended.
		accepted(4, map[string]any{"review_omitted": true}),
		accepted(5, map[string]any{"cross_review_policy": "required"}),
	}
	want := map[string]string{
		"T01": "T01 accepted · checks passed",
		"T02": "T02 accepted · its check failed",
		"T03": "T03 accepted · its check did not run",
		"T04": "T04 accepted",
		"T05": "T05 accepted",
	}
	got := map[string]string{}
	for _, e := range flowActivity(flowWith(run, evs, nil)) {
		task, _, _ := strings.Cut(e.Text, " ")
		got[task] = e.Text
	}
	for task, text := range want {
		if got[task] != text {
			t.Errorf("Activity line of %s = %q, want %q", task, got[task], text)
		}
	}
	for task, text := range got {
		if strings.Contains(text, "checks passed") && task != "T01" {
			t.Errorf("Activity says checks passed for %s, whose check did not pass: %q", task, text)
		}
	}
}

// The line's wording comes from the acceptance record alone.
func TestAcceptedChecksDetail(t *testing.T) {
	for _, tc := range []struct {
		data map[string]any
		want string
	}{
		{map[string]any{app.AcceptedChecksKey: app.AcceptedChecksPassed, "review_omitted": true}, "checks passed"},
		{map[string]any{app.AcceptedChecksKey: app.AcceptedChecksFailed}, "its check failed"},
		{map[string]any{app.AcceptedChecksKey: app.AcceptedChecksNotRun}, "its check did not run"},
		{map[string]any{"review_omitted": false, "review_advised": true}, ""},
		{map[string]any{"cross_review_policy": "required"}, ""},
		{nil, ""},
	} {
		if got := acceptedChecksDetail(events.Event{Type: events.EventTypeMarshalTaskAccepted, Data: tc.data}); got != tc.want {
			t.Errorf("detail for %v = %q, want %q", tc.data, got, tc.want)
		}
	}
}
