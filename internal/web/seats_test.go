package web_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// The two of a discussion speak in turn. Each column has the time and the pace of its own
// model, and never those of the whole message; a time that nobody told is not made up.
func TestEachColumnHasItsOwnFigures(t *testing.T) {
	t.Parallel()
	sent := time.Now().Add(-time.Minute)
	events := wholeDiscussion()
	for name, c := range map[string]struct {
		lead, second       web.Facts
		inLead, inSecond   []string
		notLead, notSecond string
	}{
		"each has its own": {
			web.Facts{Sent: sent, Duration: 26 * time.Second, Worked: 13 * time.Second, TokensOut: 520},
			web.Facts{Sent: sent, Duration: 26 * time.Second, Worked: 4 * time.Second, TokensOut: 160},
			[]string{"Took 13 s", "40 tokens/s", "finished "}, []string{"Took 4 s", "40 tokens/s", "finished "}, "26 s", "26 s"},
		"nobody told them": {
			web.Facts{Sent: sent, Duration: 26 * time.Second, TokensOut: 520},
			web.Facts{Sent: sent, Duration: 26 * time.Second, TokensOut: 160},
			[]string{"520 out", "finished "}, []string{"160 out", "finished "}, "Took", "Took"},
	} {
		check := func(p *page) {
			t.Helper()
			b, _ := drawn(t, p)
			lead := b.says(`document.querySelector(".ct-lead-column").textContent`, c.inLead...)
			second := b.says(`document.querySelector(".ct-second-column").textContent`, c.inSecond...)
			if strings.Contains(lead, c.notLead) || strings.Contains(second, c.notSecond) {
				t.Errorf("%s: the whole time stands in a column:\n%s\n%s", name, lead, second)
			}
		}
		o, p := discussing(t)
		o.say(events...)
		o.say(web.Event{Kind: web.Finished, Facts: c.lead}, web.Event{Kind: web.Finished, Second: true, Facts: c.second})
		o.end()
		p.shows("console.run", "ready")
		check(p)
		kept := keptOf(events)
		kept.Facts, kept.Second.Facts = c.lead, c.second
		_, p = restarted(t, kept)
		check(p)
	}
	// Two that answer at the same time, and one alone, need no second figure.
	o, p := discussing(t)
	o.say(web.Event{Kind: web.Finished, Facts: web.Facts{Sent: sent, Duration: 26 * time.Second, TokensOut: 520}}, web.Event{Kind: web.Finished, Second: true, Facts: web.Facts{Sent: sent, Duration: 13 * time.Second, TokensOut: 520}})
	o.end()
	p.shows("console.run", "ready")
	b, _ := drawn(t, p)
	b.says(`document.querySelector(".ct-lead-column").textContent`, "Took 26 s", "20 tokens/s")
	b.says(`document.querySelector(".ct-second-column").textContent`, "Took 13 s", "40 tokens/s")
}

// Claude Code can answer with another model than the one that was chosen. The column names
// the one that speaks as soon as that is known, not only when all is over.
func TestTheAdviserIsNamedAsItIs(t *testing.T) {
	t.Parallel()
	o, p := discussing(t)
	p.shows("thread.turns.0.second.model", "gpt")
	ended := exchanged(1, web.ExchangeGuidance, web.ResultGiven)
	ended.Facts.Model = "Real Name"
	o.say(exchanged(1, web.ExchangeGuidance, ""), words("Round once.", true), ended)
	p.shows("thread.turns.0.second.model", "Real Name")
	if lead := at(p.json("GET", "/api/board", nil), "thread.turns.0.model"); lead == "Real Name" {
		t.Error("the lead is named so too")
	}
	b, _ := drawn(t, p)
	b.says(`document.querySelector(".ct-second-column .ct-voice-name").textContent`, "Real Name")
	o.say(finished(false), web.Event{Kind: web.Finished, Second: true, Facts: web.Facts{Model: "Real Name"}})
	o.end()
	p.shows("console.run", "ready")
	p.shows("thread.turns.0.second.model", "Real Name")
}
