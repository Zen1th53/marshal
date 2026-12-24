package web_test

import (
	"testing"
	"time"
)

// TestWaitingOnThePage writes while a reply runs, on the whole page.
func TestWaitingOnThePage(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	needs.Conversation.AnswerWith = func(_, _, choice, words string) error { o.answered <- choice + ", " + words; return nil }
	_, p := openWith(t, needs)
	t.Cleanup(func() {
		select {
		case o.answered <- "y":
		case <-time.After(time.Second):
		}
	})
	b := newBrowser(t)
	feed := b.whole(p)
	write := `globalThis.write2 = text => { const box = document.querySelector(".cc-input"); box.value = text; box.dispatchEvent(new Event("input", {bubbles: true})); }`
	b.run(write)
	feed()
	p.tell(map[string]any{"action": "send", "text": "wait"})
	feed()
	b.run(`write2("and then this")`)
	feed()
	b.run(`press(document.getElementById("console-composer"), "Send after this reply")`)
	p.waitFor("a waiting message", func() bool { return p.waits() == "and then this" })
	feed()
	b.says(`document.querySelector(".console-delivery").textContent`, "1 message waits", "and then this", "Stop the reply and send", "Edit", "Remove")
	b.run(`press(document.querySelector(".console-delivery"), "Stop the reply and send: and then this")`)
	p.until("the question of the second reply", func(f frame) bool { return f.Decision != nil })
	feed()
	b.says(`document.getElementById("console-attention").textContent`, "Change it?")
	b.calm()
}
