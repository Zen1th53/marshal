package app

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// An answer that ends in the middle is the owner's doing only when the owner
// asked for it, whether the provider says so or its process just ends.
func TestAnswerCutInTheMiddleNamesTheOwnerOnlyAfterAStop(t *testing.T) {
	said := chattransport.Event{Kind: chattransport.EventResult, TurnID: "one", IsError: true, Text: "interrupted"}
	gone := chattransport.Event{Kind: chattransport.EventExit}
	for _, tc := range []struct {
		name            string
		event           chattransport.Event
		stopped, forget bool
		by              string
		kept            bool // the end is a line of its own, not a cut
	}{
		{"stopped, and the provider says so", said, true, false, stoppedByOwner, false},
		{"stopped, and its process ends", gone, true, false, stoppedByOwner, false},
		{"the stop was refused", said, true, true, "", false},
		{"nobody stopped it", said, false, false, "", false},
		{"its process ends by itself", gone, false, false, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hostTestHome(t)
			chat := startHostChat(t, serveTestHost(t, diffTestRepo(t)), "chat", allAbilities)
			chat.say("one")
			chat.received("one")
			if tc.stopped {
				if forget := chat.stopping("one"); tc.forget {
					forget()
				}
			}
			chat.see(chattransport.Observation{Generation: 1, Turn: "one", Event: &tc.event})
			var last SessionTranscriptRecord
			chat.until("the end of the answer is saved", func() bool {
				page, err := ReadSessionTranscript(t.Context(), chat.journal, hostlog.TranscriptCursor{Session: chat.ID()}, 100)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range page.Records {
					if r.State == TranscriptInterrupted || r.Event.Kind == chattransport.EventExit {
						last = r
						return true
					}
				}
				return false
			})
			if cut := last.State == TranscriptInterrupted; cut == tc.kept || last.CutBy != tc.by {
				t.Errorf("cut %v by %q, want %q", cut, last.CutBy, tc.by)
			}
		})
	}
}

// The saved pause of the owner's Stop is enough to tell it from a failure of the
// worker. Any other pause is not, and a Manual build has its own Continue.
func TestSavedStopIsTheOwnersOnlyInAnAutoRun(t *testing.T) {
	s := &MarshalService{}
	for _, tc := range []struct {
		name  string
		mode  marshal.WorkMode
		pause *marshal.Pause
		want  bool
	}{
		{"stop", marshal.WorkModeAuto, &marshal.Pause{Reason: "operator requested stop"}, true},
		{"stop with its place", marshal.WorkModeAuto, &marshal.Pause{Reason: "operator requested stop on the Web Board"}, true},
		{"not saved yet", marshal.WorkModeAuto, nil, false},
		{"another pause", marshal.WorkModeAuto, &marshal.Pause{Reason: "codex stopped answering"}, false},
		{"Manual", marshal.WorkModeManual, &marshal.Pause{Reason: "operator requested stop"}, false},
	} {
		run := marshal.Run{Settings: marshal.DefaultSettings(), Pause: tc.pause}
		run.Settings.WorkMode = tc.mode
		if got := s.ownerStopped(t.Context(), run, marshal.Task{PlanTaskID: "T01"}); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
