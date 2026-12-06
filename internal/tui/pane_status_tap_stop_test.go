package tui

import (
	"context"
	"testing"
	"time"
)

// Stopping a tap whose pane said nothing ends its reader. On macOS a FIFO
// read cannot be interrupted by closing it, so stop waited for ever; the
// monitor that stops the tap then held the workspace's Close, and quit's
// "stop everything" left the Marshal, its chat and every native pane running.
func TestPaneTapStopEndsAQuietReader(t *testing.T) {
	oldPipe, oldStop := tapPipe, tapStop
	tapPipe = func(context.Context, string, string) error { return nil }
	tapStop = func(context.Context, string) error { return nil }
	t.Cleanup(func() { tapPipe, tapStop = oldPipe, oldStop })

	for name, stop := range map[string]func(*paneTap){"stop": (*paneTap).stop, "stopQuiet": (*paneTap).stopQuiet} {
		t.Run(name, func(t *testing.T) {
			tap, err := startPaneTap(t.Context(), "%1", nil)
			if err != nil {
				t.Fatal(err)
			}
			time.Sleep(50 * time.Millisecond) // the reader is in its read
			stopped := make(chan struct{})
			go func() { stop(tap); close(stopped) }()
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("stopping a quiet tap did not return")
			}
			if _, seen := tap.Status(); seen {
				t.Fatal("the wake-up was read as a status")
			}
		})
	}
}
