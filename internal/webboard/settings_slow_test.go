package webboard

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// On a busy disk the settings take longer to read than a frame waits for them.
// That is no change of the settings, so the owner's change is taken, and when
// even the longer wait is too short the answer says what happened.
func TestASlowSettingsReadIsNoConflict(t *testing.T) {
	h := newSettingsHarness(t)
	var slow atomic.Int64
	config := *h.s.settings.Load()
	source := config.Source
	config.Source, config.SourceContext = nil, func(ctx context.Context) SettingsState {
		state := source()
		if time.Duration(slow.Load()) > SettingsReadWait(ctx) {
			state.Capabilities = nil // as the Board does for a read that was cut off
		}
		return state
	}
	if err := h.s.ConfigureSettings(config); err != nil {
		t.Fatal(err)
	}

	req := h.command("00112233445566778899aabbccddeeff")
	slow.Store(int64(time.Second)) // the page still holds a good frame
	req.Preview = true
	if w := h.send(req, "http://"+h.s.addr); w.Code != http.StatusOK {
		t.Fatalf("a read of one second: %d %s", w.Code, w.Body)
	}
	slow.Store(int64(time.Minute))
	req.RequestID = "10112233445566778899aabbccddeeff"
	w := h.send(req, "http://"+h.s.addr)
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "Nothing was changed; try again.") {
		t.Fatalf("a read that never ends: %d %s", w.Code, w.Body)
	}
}
