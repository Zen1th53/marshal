package web_test

import (
	"context"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// The window closes while another window tells that a sign-in or a setting changed: a
// section that asks others to look again ends before they are waited for. Only the race
// detector sees when this breaks.
func TestClosingWhileAnotherWindowTells(t *testing.T) {
	t.Parallel()
	// A reading that ends a little after the window does.
	slow := func(ctx context.Context) {
		select {
		case <-ctx.Done():
			time.Sleep(5 * time.Millisecond)
		case <-time.After(time.Millisecond):
		}
	}
	for name, tells := range map[string]func(*web.Needs, chan struct{}){
		"sign-in": func(needs *web.Needs, told chan struct{}) {
			needs.Team.Changed = func(context.Context) <-chan struct{} { return told }
		},
		"setting": func(needs *web.Needs, told chan struct{}) {
			needs.Settings.Look = func(ctx context.Context) <-chan web.Look {
				looks := make(chan web.Look)
				go func() {
					for range told {
						select {
						case looks <- web.Look{}:
						case <-ctx.Done():
						}
					}
				}()
				return looks
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for i := range 30 {
				needs := newOutside().needs()
				needs.Team.Engines = func(ctx context.Context) ([]web.TeamEngine, error) { slow(ctx); return nil, nil }
				needs.Limits.Limits = func(ctx context.Context) ([]web.Account, error) { slow(ctx); return nil, nil }
				told := make(chan struct{})
				tells(&needs, told)
				w, err := web.New().Serve(0, needs)
				if err != nil {
					t.Fatal(err)
				}
				end, ended := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(ended)
					defer close(told)
					for {
						select {
						case told <- struct{}{}:
							time.Sleep(time.Duration(i%5) * 300 * time.Microsecond)
						case <-end:
							return
						}
					}
				}()
				time.Sleep(time.Duration(5+i%7) * time.Millisecond)
				w.Close()
				close(end)
				<-ended
			}
		})
	}
}
