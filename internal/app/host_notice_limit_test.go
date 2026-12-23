package app

import (
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

// The provider reaches its limit in the answer to a notice of Marshal. What the
// owner wrote and the next notice wait for the reset, and each goes out once.
func TestLimitInTheAnswerToANotice(t *testing.T) {
	hostTestHome(t)
	h := serveTestHost(t, diffTestRepo(t))
	clock := newLimitTime(h)
	chat := openLimitChatAs(t, h, "chat", sessiontest.NewProvider(chattransport.Capabilities{Resume: true}))
	notice := func(id string) {
		t.Helper()
		if _, err := chat.Send(t.Context(), HostMessage{ID: id, Text: "text of " + id, Notice: true}); err != nil {
			t.Fatal(err)
		}
	}
	notice("built")
	chat.received("built")
	chat.say("two")
	notice("reviewed")
	reset := clock.now.Add(3 * time.Hour)
	chat.refuse("built", "You've hit your usage limit. Resets in 3h")
	chat.waitsUntil(reset)
	chat.idle()
	time.Sleep(50 * time.Millisecond)
	chat.receivedAre("built")

	clock.set(reset.Add(time.Minute))
	chat.received("two")
	chat.driver.Finish()
	chat.received("reviewed")
	chat.driver.Finish()
	chat.idle()
	chat.receivedAre("built", "two", "reviewed")
	if limit := chat.shownLimit(); limit != nil {
		t.Errorf("still shown: %+v", limit)
	}
}
