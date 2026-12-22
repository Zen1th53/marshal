//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSafetyCommandsBypassBusyLane(t *testing.T) {
	for _, command := range []string{"/stop all", "/takeover", "/cancel", "/focus"} {
		t.Run(command, func(t *testing.T) {
			w := NewWorkspace(nil, "test", "test")
			w.workDir = t.TempDir()
			w.uiEvents = make(chan func(), 64)
			w.commandBusy.Store(true)
			w.runCommand(context.Background(), command)
			deadline := time.After(3 * time.Second)
			for {
				select {
				case fn := <-w.uiEvents:
					fn()
					if strings.Contains(w.GetUIState().LastOutput, "still running") {
						t.Fatal("safety action refused")
					}
					if !w.commandBusy.Load() {
						t.Fatal("safety action released background ownership")
					}
					w.commandWG.Wait()
					return
				case <-deadline:
					t.Fatalf("%s did not finish independently: %#v", command, w.GetUIState())
				}
			}
		})
	}
}

func TestStopAllBusyLaneStopsRealWorker(t *testing.T) {
	w := realTmuxWorkspace(t)
	ctx := context.Background()
	_, done := recordedWorker(t, w.providerRoot(), "T01")
	w.uiEvents = make(chan func(), 64)
	w.commandBusy.Store(true)
	w.runCommand(ctx, "/stop all")
	deadline := time.After(3 * time.Second)
	for {
		select {
		case fn := <-w.uiEvents:
			fn()
			if strings.Contains(w.GetUIState().LastOutput, stopWorkAnswer) {
				w.commandWG.Wait()
				if !w.commandBusy.Load() {
					t.Fatal("ordinary lane ownership lost")
				}
				if !workerGone(done, 5*time.Second) {
					t.Fatal("the worker still runs after Stop")
				}
				return
			}
		case <-deadline:
			t.Fatalf("stop-all did not bypass lane: %s", w.GetUIState().LastOutput)
		}
	}
}
