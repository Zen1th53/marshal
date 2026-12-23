package app

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/sessiontest"
)

// The background Marshal starts again after a No with words and before the next
// message. The agent still gets the words, once, with that message.
func TestWordsWithANoSurviveARestart(t *testing.T) {
	hostTestHome(t)
	root := diffTestRepo(t)
	caps := allAbilities
	caps.NoWithoutWords = true
	const words = "Use the test folder instead."
	h := serveTestHost(t, root)
	script := sessiontest.NewProvider(caps)
	chat, fake := openHosted(t, h, "chat", script, someOffers(), hostRules{})
	chat.say("one")
	chat.received("one")
	answer := fake.Ask("call")
	if err := chat.Decide(chat.host.owner, HostAnswer{ID: chat.ask().Decision.ID, Message: chattransport.DeniedInInbox + chattransport.DeniedReason + words}); err != nil {
		t.Fatal(err)
	}
	<-answer
	fake.Finish()
	chat.idle()
	h.end()

	h = serveTestHost(t, root)
	chat, fake = openHosted(t, h, "chat", script, someOffers(), hostRules{})
	chat.say("two")
	chat.received("two")
	sent := script.Received()
	if last := sent[len(sent)-1].Text; strings.Count(last, words) != 1 || !strings.HasSuffix(last, "text of two") {
		t.Errorf("the message after the restart is %q", last)
	}
	fake.Say("answer")
	fake.Finish()
	chat.idle()
	h.end()

	h = serveTestHost(t, root)
	chat, _ = openHosted(t, h, "chat", script, someOffers(), hostRules{})
	chat.say("three")
	chat.received("three")
	sent = script.Received()
	if strings.Contains(sent[len(sent)-1].Text, words) {
		t.Error("the refusal was repeated after another restart")
	}
}
