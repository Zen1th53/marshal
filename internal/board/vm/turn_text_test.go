package vm

import (
	"testing"
	"time"
)

func TestTurnTextLengths(t *testing.T) {
	started := time.Date(2026, 3, 2, 13, 0, 0, 0, time.UTC)
	words := 1250 * time.Millisecond
	for _, c := range []struct {
		took time.Duration
		want string
	}{
		{0, "0s"},
		{59 * time.Second, "59s"},
		{time.Minute, "1m 00s"},
		{time.Hour, "1h 00m 00s"},
		{time.Hour + 2*time.Minute + 5*time.Second, "1h 02m 05s"},
	} {
		at := started.Add(c.took)
		for state, turn := range map[string]TurnTime{
			"running": {StartedAt: started},
			"ended":   {StartedAt: started, EndedAt: at},
		} {
			now := at
			if state == "ended" {
				now = at.Add(time.Hour) // the figure stands still
			}
			if full, short := TurnText(turn, now); full != c.want || short != c.want {
				t.Errorf("%s after %v: %q, %q, want %q", state, c.took, full, short, c.want)
			}
			turn.FirstWords = &words
			if full, short := TurnText(turn, now); full != c.want+" · first words 1.2s" || short != c.want {
				t.Errorf("%s after %v with first words: %q, %q", state, c.took, full, short)
			}
		}
	}
	// A clock that was set back gives no negative time.
	if full, _ := TurnText(TurnTime{StartedAt: started}, started.Add(-time.Minute)); full != "0s" {
		t.Errorf("a clock set back: %q", full)
	}
}

func TestFirstWordsTextLengths(t *testing.T) {
	for took, want := range map[time.Duration]string{
		-time.Second:                          "",
		0:                                     "first words 0.0s",
		99 * time.Millisecond:                 "first words 0.0s",
		100 * time.Millisecond:                "first words 0.1s",
		time.Minute - time.Millisecond:        "first words 59.9s",
		time.Minute:                           "first words 1m 00s",
		time.Hour + time.Minute + time.Second: "first words 1h 01m 01s",
	} {
		if got := FirstWordsText(&took); got != want {
			t.Errorf("%v: %q, want %q", took, got, want)
		}
	}
	if got := FirstWordsText(nil); got != "" {
		t.Errorf("not measured: %q", got)
	}
}
