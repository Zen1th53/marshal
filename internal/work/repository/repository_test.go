package repository

import "testing"

func TestOpen(t *testing.T) {
	for answer, want := range map[string]int{
		`{"number":12,"state":"OPEN"}`:   12,
		`{"number":12,"state":"MERGED"}`: 0,
		`no pull requests found`:         0,
	} {
		if got := open([]byte(answer)); got != want {
			t.Errorf("%s: %d", answer, got)
		}
	}
}
