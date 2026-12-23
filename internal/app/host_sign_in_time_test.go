package app

import (
	"errors"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/model"
)

// A terminal that was closed during a sign-in never says that it is done. It
// keeps the others out for a quarter of an hour and no longer.
func TestSignInKeepsOthersOutForAQuarterOfAnHour(t *testing.T) {
	begin := time.Now()
	for _, tc := range []struct {
		name     string
		client   control.Ref
		provider string
		after    time.Duration
		refused  bool
	}{
		{"another terminal at once", "two", "codex", 0, true},
		{"another terminal just before", "two", "codex", 15*time.Minute - time.Second, true},
		{"another terminal after it", "two", "codex", 15 * time.Minute, false},
		{"the same terminal at once", "one", "codex", 0, false},
		{"another provider at once", "two", "claude", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &signInHandovers{open: map[string]signInHandover{}}
			if err := s.begin("codex", "one", "first", begin); err != nil {
				t.Fatal(err)
			}
			err := s.begin(tc.provider, tc.client, "second", begin.Add(tc.after))
			if tc.refused != errors.Is(err, model.ErrConflict) || !tc.refused && err != nil {
				t.Fatalf("got %v, refused should be %v", err, tc.refused)
			}
			// A terminal that lost its place cannot end the sign-in of the next one.
			_, ended := s.end("one", "first")
			if still := tc.refused || tc.provider != "codex"; ended != still {
				t.Fatalf("the first sign-in was still open: %v, want %v", ended, still)
			}
			if _, ok := s.end(tc.client, "second"); ok == tc.refused {
				t.Fatalf("the second sign-in was open: %v", ok)
			}
		})
	}
}
