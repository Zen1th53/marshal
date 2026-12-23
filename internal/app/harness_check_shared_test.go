package app

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/Zen1th53/marshal/internal/model"
)

// Two starters check the same model at once: it is checked once and both get the
// answer, also a No of the owner. The next check asks again.
func TestSameHarnessCheckRunsOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var checks harnessChecks
		var runs atomic.Int32
		denied := &credentialUseError{provider: "claude", denied: true}
		answer := make(chan struct{})
		check := func(key string) error {
			_, err := checks.share(t.Context(), key, func(context.Context) (model.HarnessProfile, error) {
				runs.Add(1)
				<-answer
				return model.HarnessProfile{}, denied
			})
			return err
		}
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				if err := check("claude one"); !errors.Is(err, denied) {
					t.Errorf("the check says %v", err)
				}
			})
		}
		wg.Go(func() { _ = check("claude another") })
		synctest.Wait()
		if got := runs.Load(); got != 2 {
			t.Errorf("%d checks run, want one for each model", got)
		}
		close(answer)
		wg.Wait()
		_ = check("claude one")
		if got := runs.Load(); got != 3 {
			t.Errorf("a later check did not run: %d", got)
		}
	})
}

// A check whose starter went away says nothing: who waited for it runs its own.
// Who waits can go away too.
func TestCutHarnessCheckIsRunAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var checks harnessChecks
		first, leave := context.WithCancel(t.Context())
		wait := func(ctx context.Context) (model.HarnessProfile, error) {
			<-ctx.Done()
			return model.HarnessProfile{}, ctx.Err()
		}
		var wg sync.WaitGroup
		wg.Go(func() { _, _ = checks.share(first, "claude one", wait) })
		synctest.Wait()
		impatient, stop := context.WithCancel(t.Context())
		wg.Go(func() {
			if _, err := checks.share(impatient, "claude one", wait); !errors.Is(err, context.Canceled) {
				t.Errorf("who went away got %v", err)
			}
		})
		synctest.Wait()
		stop()
		synctest.Wait()
		wg.Go(func() {
			p, err := checks.share(t.Context(), "claude one", func(context.Context) (model.HarnessProfile, error) {
				return model.HarnessProfile{DefaultModel: "one"}, nil
			})
			if err != nil || p.DefaultModel != "one" {
				t.Errorf("who waited got %+v, %v", p, err)
			}
		})
		synctest.Wait()
		leave()
		wg.Wait()
	})
}
