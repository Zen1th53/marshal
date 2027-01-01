package npm

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestLargeProgram(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := func(ctx context.Context, _ string, _ []string, _ string, _ []string, _ func(string)) error {
			select {
			case <-time.After(26 * time.Minute):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if err := Install(t.Context(), run, Order{Program: true}); err != nil {
			t.Fatal(err)
		}
	})
}
