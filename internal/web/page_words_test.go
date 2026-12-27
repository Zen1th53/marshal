package web_test

import "testing"

// TestWaitingOnThePage writes while a reply runs, on the whole page.
func TestWaitingOnThePage(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	now := make(chan string, 1)
	needs.Conversation.Queue.SendNow = func(_, id string) error { now <- id; return nil }
	_, p := openWith(t, needs)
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
	b.says(`document.querySelector(".console-delivery").textContent`, "1 message waits until this reply ends", "and then this", "Send now", "Edit", "Remove")
	b.run(`press(document.querySelector(".console-delivery"), "Send now: and then this")`)
	if id := <-now; id != "m1" {
		t.Errorf("%q goes out", id)
	}
	o.stopped <- ""
	b.calm()
}
