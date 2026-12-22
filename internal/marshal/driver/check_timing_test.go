package driver

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestCheckTiming(t *testing.T) {
	_, wt := newTask(t)
	head := run(t, wt, "git", "rev-parse", "HEAD")
	if probe := RunCheck(t.Context(), wt, head, "true", time.Minute); !marshal.ManualSafeguardsOptional && strings.Contains(probe.Output, "isolation cannot be enforced") {
		t.Skip("no sandbox here; TestGovernedCheckTiming covers this edition's runner")
	}
	var got []CheckTiming
	ctx := WithCheckTiming(t.Context(), func(c CheckTiming) { got = append(got, c) })
	for _, c := range []struct {
		name, command string
		timeout       time.Duration
		want          *CheckTiming // nil: not measured
		least         time.Duration
	}{
		{"exits zero", "sleep 0.3", time.Minute, &CheckTiming{ExitZero: true}, 300 * time.Millisecond},
		{"exits with a failure", "exit 4", time.Minute, &CheckTiming{}, 0},
		{"cut by its time limit", "sleep 30", 400 * time.Millisecond, &CheckTiming{Cut: marshal.CheckCutTimedOut}, 400 * time.Millisecond},
		{"not a program", "synthetic-program-that-is-missing", time.Minute, nil, 0},
		{"no permission", "exit 126", time.Minute, nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got = nil
			record := RunCheck(ctx, wt, head, c.command, c.timeout)
			if plain := RunCheck(t.Context(), wt, head, c.command, c.timeout); !reflect.DeepEqual(plain, record) {
				t.Fatalf("timing changed the result: %+v, want %+v", record, plain)
			}
			if c.want == nil {
				if len(got) != 0 {
					t.Fatalf("measured %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Command != c.command || got[0].ExitZero != c.want.ExitZero || got[0].Cut != c.want.Cut || got[0].Ran < c.least || got[0].Ran > 25*time.Second {
				t.Fatalf("timing %+v", got)
			}
		})
	}
}

func TestGovernedCheckTiming(t *testing.T) {
	_, wt := newTask(t)
	head := run(t, wt, "git", "rev-parse", "HEAD")
	var got []CheckTiming
	ctx := WithCheckTiming(t.Context(), func(c CheckTiming) { got = append(got, c) })
	timed := func(ctx context.Context, exit int, cut string) []CheckTiming {
		got = nil
		RunCheck(WithCheckRunner(ctx, func(context.Context, string, string) marshal.CommandRecord {
			time.Sleep(20 * time.Millisecond)
			return marshal.CommandRecord{ExitCode: exit, Cut: cut}
		}), wt, head, "check", time.Minute)
		return got
	}
	if g := timed(ctx, 0, ""); len(g) != 1 || g[0].Command != "check" || !g[0].ExitZero || g[0].Ran < 20*time.Millisecond {
		t.Fatalf("timing %+v", g)
	}
	if g := timed(ctx, -1, marshal.CheckCutTimedOut); len(g) != 1 || g[0].ExitZero || g[0].Cut != marshal.CheckCutTimedOut {
		t.Fatalf("timing %+v", g)
	}
	if g := timed(ctx, -1, ""); len(g) != 0 {
		t.Fatalf("a check that could not run was measured: %+v", g)
	}
	RunCheck(WithCheckRunner(ctx, nil), wt, head, "check", time.Minute)
	if len(got) != 0 {
		t.Fatalf("a check without a runner was measured: %+v", got)
	}
	stopped, cancel := context.WithCancel(ctx)
	RunCheck(WithCheckRunner(stopped, func(context.Context, string, string) marshal.CommandRecord {
		cancel()
		return marshal.CommandRecord{ExitCode: 1}
	}), wt, head, "check", time.Minute)
	if len(got) != 0 {
		t.Fatalf("a stopped check was measured: %+v", got)
	}
}
