package quiet

import (
	"errors"
	"testing"
	"time"
)

func TestAnswerIsGoodForAWhile(t *testing.T) {
	t.Setenv(switchName, "0")
	var l Looker
	asked := 0
	ask := func() (Release, error) {
		asked++
		if asked == 1 {
			return Release{}, errors.New("no answer")
		}
		return Release{Version: "v1.0.0"}, nil
	}
	start := time.Unix(1000, 0)
	for i, step := range []struct {
		after time.Duration
		ok    bool
		asked int
	}{{0, false, 1}, {0, true, 2}, {time.Hour, true, 2}, {24 * time.Hour, true, 3}} {
		if _, ok := l.Look(start.Add(step.after), func() bool { return true }, ask); ok != step.ok || asked != step.asked {
			t.Errorf("step %d: %v, asked %d times", i, ok, asked)
		}
	}
}
