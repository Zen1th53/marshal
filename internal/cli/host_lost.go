package cli

import (
	"context"
	"errors"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/project"
)

// hostLostEvery is how often an open Board looks whether its host answers.
var hostLostEvery = 2 * time.Second

const (
	hostStoppedNote   = "The background Marshal of this project was stopped. What was saved is kept. Leave with q and run marshal here to start it again."
	hostCrashedNote   = "The background Marshal of this project ended unexpectedly. Starting it again."
	hostRestartedNote = "The background Marshal runs again. Look at Activity for what was interrupted."
	hostCrashAgain    = "The background Marshal ended unexpectedly again. It is not started a second time. Leave with q and run marshal report."
)

// watchHost starts the project's host again, once, when it crashed under an
// open Board. A host that ended in order was stopped on purpose, and one whose
// process still runs is busy or replaces its own program: both are left alone.
func watchHost(ctx context.Context, layout project.Layout, client *api.Client, note func(string)) {
	tick := time.NewTicker(hostLostEvery)
	defer tick.Stop()
	silent, told, restarted := 0, false, false
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		probe, cancel := context.WithTimeout(ctx, time.Second)
		_, err := client.OperatorVersion(probe)
		cancel()
		if !errors.Is(err, api.ErrRuntimeNotRunning) {
			silent, told = 0, false
			continue
		}
		if silent++; silent < 2 || told || ctx.Err() != nil {
			continue
		}
		// A host removes its number when it ends in order. One that loads other
		// provider folders does so too, and is back within seconds.
		pid := runningHostPID(layout)
		switch {
		case pid == 0 && silent < 5:
			continue
		case pid == 0:
			note(hostStoppedNote)
		case processAlive(pid):
			continue
		case restarted:
			note(hostCrashAgain)
		default:
			restarted = true
			note(hostCrashedNote)
			if _, err := connectHost(ctx, layout.Root, currentHostRequest()); err != nil {
				if ctx.Err() == nil {
					note("The background Marshal did not start again: " + err.Error())
				}
			} else {
				note(hostRestartedNote)
			}
		}
		told = true
	}
}
