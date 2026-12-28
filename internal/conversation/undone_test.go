package conversation

import (
	"testing"
)

// runs lets the lead run a command and say something then. The engine does not tell what a command
// changes.
func (p *scene) runs(command, text string) (told string) {
	p.Helper()
	told, s := p.next("a")
	s.says <- Event{Kind: ActivityStep, Activity: Activity{ID: command, Title: "Run " + command, State: ActivityStarted}}
	s.says <- Event{Kind: ActivityStep, Activity: Activity{ID: command, State: ActivityDone}}
	s.reply(text)
	return told
}

// Two real repairs that were made with a command, and one in which nothing changed. The second
// look is told what the folder says, as the first one is.
func TestTheSecondLookKnowsWhatACommandChanged(t *testing.T) {
	for name, c := range map[string]struct {
		before, after string // what changed in the folder since the message, at each look
		command, says string // the repair
		told          string
	}{
		"a date added by a command": {"black.txt: added, +1 -0\n\nblack.txt\n+ Black tea is fully oxidized.", "black.txt: added, +1 -0\n\nblack.txt\n+ 2026-12-28 Black tea is fully oxidized.",
			"sed -i '1s/^/2026-12-28 /' black.txt", "The adviser's objection is right: the line had no date. I added `2026-12-28` to the start of that same line.",
			"What changed in the folder since the user's message, all of it, which is not the same as at your first look: \nblack.txt: added, +1 -0\n\nblack.txt\n+ 2026-12-28 Black tea is fully oxidized.\nLook once more"},
		"another file by a command": {"price/price.go: changed, +4 -0", "docs/opening.md: changed, +1 -0\nprice/price.go: changed, +4 -0",
			"sed -i '5a Five or more vouchers get 10 percent off each.' docs/opening.md", "Added the voucher discount rule to `docs/opening.md`. No other files changed.",
			"at your first look: \ndocs/opening.md: changed, +1 -0"},
		"really nothing": {"price/price.go: changed, +4 -0", "price/price.go: changed, +4 -0",
			"cat price/price.go", "I think it is right, so I changed nothing.",
			"What changed since your first look: nothing\nLook once more"},
		"all of it taken back": {"price/price.go: changed, +4 -0", "",
			"git checkout price/price.go", "I took it back.",
			"What changed in the folder since the user's message, all of it, which is not the same as at your first look: nothing that Marshal can see\nLook once more"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDuo()
			folder := c.before
			d.Outcome = func(string, string) Outcome { return Outcome{Look: folder != "", Changes: folder} }
			h := quick(d.Needs)
			defer h.Close()
			p := d.plays(t, h, "Write one line about tea")
			p.says("b: " + useCents)
			p.runs("cat > file", "It is there.")
			contains(t, p.says("b: Something is missing.\nVERDICT: OBJECT"), c.before)
			folder = c.after
			p.runs(c.command, c.says)
			contains(t, p.says(agrees), "answers your objection", c.told)
			rest(t, p.events)
		})
	}
}
