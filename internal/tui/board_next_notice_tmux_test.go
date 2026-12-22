//go:build linux

package tui

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A deliverer whose context ends while a message waits gives up ownership
// of the queue and says plainly that the message was not sent, so Activity
// never shows "sending" forever and the next message starts a new deliverer.
func TestDeliverSaidCancelledReleasesQueue(t *testing.T) {
	w := emptyBoardWorkspace(t)
	defer w.Close()
	withTmuxChat(w)
	now := time.Now()
	w.say.mu.Lock()
	w.say.next = 1
	w.say.pending = []sayItem{{id: 1, text: "hello", at: now}}
	w.say.running = true
	w.say.mu.Unlock()
	w.sayNote(sayEcho{id: 1, At: now, Text: "hello", State: saySending})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.deliverSaid(ctx)
	w.say.mu.Lock()
	running, pending := w.say.running, len(w.say.pending)
	w.say.mu.Unlock()
	if running {
		t.Fatal("a stopped deliverer still owns the queue")
	}
	if pending != 0 {
		t.Fatalf("%d messages left waiting with no deliverer", pending)
	}
	e := w.sayEchoList()[0]
	if e.State != sayFailed || e.Why == "" || strings.Contains(e.Why, "context") {
		t.Fatalf("echo %+v", e)
	}
}
