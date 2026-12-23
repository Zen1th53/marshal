//go:build linux

package tui

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
)

func TestJournalSpeedLeavesOutWhatWasNotMeasured(t *testing.T) {
	reply := func(generation uint64, tokens int64, took time.Duration) control.JournalRecord {
		return control.JournalRecord{Generation: generation, Turn: "m1", Kind: "result", Usage: usedBy(tokens, took)}
	}
	named := func(other bool) control.JournalRecord {
		return control.JournalRecord{Generation: 2, Kind: "session", OtherModel: other}
	}
	failed := reply(2, 9000, time.Second)
	failed.Failed = true
	for _, test := range []struct {
		name    string
		records []control.JournalRecord
		rate    float64 // 0 is unknown
		replies int
	}{
		{"late output of an earlier process", []control.JournalRecord{reply(2, 400, 10*time.Second), reply(1, 9000, time.Second)}, 40, 1},
		{"a late change of model of an earlier process", []control.JournalRecord{reply(2, 400, 10*time.Second), {Generation: 1, Kind: "session", OtherModel: true}}, 40, 1},
		{"a reply that took next to no time", []control.JournalRecord{reply(2, 400, time.Microsecond)}, 0, 0},
		{"a normal reply after an absurd one", []control.JournalRecord{reply(2, 400, time.Microsecond), reply(2, 400, 10*time.Second)}, 40, 1},
		{"a reply that took no time", []control.JournalRecord{reply(2, 400, 0)}, 0, 0},
		{"a reply with a time below zero", []control.JournalRecord{reply(2, 400, 10*time.Second), reply(2, 400, -time.Second)}, 40, 1},
		{"a reply without tokens", []control.JournalRecord{reply(2, 400, 10*time.Second), reply(2, 0, time.Second)}, 40, 1},
		{"the same model named again", []control.JournalRecord{reply(2, 400, 10*time.Second), named(false), reply(2, 200, 10*time.Second)}, 30, 2},
		{"another model named", []control.JournalRecord{reply(2, 400, 10*time.Second), named(true), reply(2, 200, 10*time.Second)}, 20, 1},
		{"a failed reply", []control.JournalRecord{reply(2, 400, 10*time.Second), failed}, 40, 1},
		{"only a failed reply", []control.JournalRecord{failed}, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var s journalSpeed
			for _, r := range test.records {
				s.follow(r)
			}
			rate, ok := s.rate()
			if !ok {
				rate = 0
			}
			if rate != test.rate || ok != (test.rate != 0) || len(s.replies) != test.replies {
				t.Errorf("%v (known: %t) over %d replies, want %v over %d", rate, ok, len(s.replies), test.rate, test.replies)
			}
		})
	}
}
