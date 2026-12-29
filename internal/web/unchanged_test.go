package web_test

import (
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

const consoleLead = `document.querySelector("#console-lead").textContent`

// When the two discussed a message and nothing was changed, the heading does not say that
// nothing waits: an order can still be open.
func TestTheHeadingAfterADiscussionThatChangedNothing(t *testing.T) {
	t.Parallel()
	for name, one := range map[string]struct {
		unchanged bool
		says      string
	}{
		"nothing changed":   {true, "Nothing was changed in the folder."},
		"something changed": {false, "Nothing waits on you."},
	} {
		t.Run(name+", live", func(t *testing.T) {
			t.Parallel()
			o, p := discussing(t)
			o.say(words("I hold.", false))
			o.say(web.Event{Kind: web.Finished, Unchanged: one.unchanged}, finished(true))
			o.end()
			p.shows("console.run", "ready")
			b, _ := drawn(t, p)
			b.says(consoleLead, one.says)
		})
		t.Run(name+", kept", func(t *testing.T) {
			t.Parallel()
			turn := keptOf([]web.Event{words("I hold.", false)})
			turn.Unchanged = one.unchanged
			_, p := restarted(t, turn)
			b, _ := drawn(t, p)
			b.says(consoleLead, one.says)
		})
	}
}
