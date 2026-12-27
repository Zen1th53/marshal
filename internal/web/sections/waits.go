package sections

import (
	"cmp"
	"slices"
	"time"

	"github.com/Zen1th53/marshal/internal/web/sections/memory"
)

// waits puts into the frame everything that waits for the user in another place:
// first what holds an engine up, then what only waits for a word. Every entry is
// opened with one press, and a memory and the question of a worker can be answered where
// they stand. The question of the open conversation has its own card.
func (p *Pages) waits(frame, console fields) {
	out := []any{}
	add := func(place, id, name, text string, blocks bool) {
		out = append(out, fields{"place": place, "id": id, "name": name, "text": text, "blocks": blocks})
	}
	for _, w := range p.chat.Elsewhere() {
		add("chat", w.Conversation, w.Title, w.Question, true)
	}
	for _, q := range p.work.Questions() {
		add("tasks", q.Run, q.Title, q.Text, true)
		one := out[len(out)-1].(fields)
		one["since"] = q.At
		if p.work.Answers() && len(q.Choices) > 0 {
			if q.Start {
				one["start"], one["change"], one["no"] = true, q.Change, q.No
			}
			one["job"], one["question"], one["choices"], one["plan"], one["reason"] = q.ID, q.Card, q.Choices, q.Plan, q.Reason
		}
	}
	question, asks := p.plan.Question()
	if asks {
		add("architecture", "", "The map", question, true)
	}
	blocking := len(out)
	// What the end of Marshal cut off comes first: nothing else tells of it.
	for _, r := range p.work.Cut() {
		add("tasks", r.Run, r.Title, "Marshal was closed before its worker was done. Choose how it goes on.", false)
	}
	if p.plan.Draft() {
		add("architecture", "", "The map", "A new map is drawn and waits for your Accept.", false)
	}
	p.memories(add, &out)
	for _, r := range p.work.Finished() {
		text := "It is built and waits for your word."
		if r.State == "failed" {
			text = "Choose how this work goes on."
		}
		add("tasks", r.Run, r.Title, text, false)
	}
	for _, r := range p.work.Held() {
		why := "Its worker met a limit."
		if r.AccountGone {
			why = "The chosen account is no longer available."
		}
		add("tasks", r.Run, r.Title, why+" Choose how this work goes on.", false)
	}
	frame["waits"] = out
	if attention, _ := console["attention"].(fields); attention != nil {
		attention["remaining"] = blocking
	}
}

// ended is what has come to an end by itself, the newest first.
func (p *Pages) ended() []any {
	type end struct {
		id, kind, name, state string
		at                    time.Time
	}
	var all []end
	for _, e := range p.chat.Ends() {
		all = append(all, end{e.ID, "reply", e.Title, e.State, e.At})
	}
	for _, e := range p.work.Ends() {
		all = append(all, end{e.ID, e.Kind, e.Title, e.State, e.At})
	}
	slices.SortFunc(all, func(a, b end) int { return b.at.Compare(a.at) })
	out := []any{}
	for _, e := range all[:min(len(all), 30)] {
		out = append(out, fields{"id": e.id, "kind": e.kind, "name": e.name, "state": e.state, "at": e.at.UTC().Format(time.RFC3339Nano)})
	}
	return out
}

// memories puts the proposed ones there, the newest first. Where they can be answered,
// what would be kept stands there too.
func (p *Pages) memories(add func(place, id, name, text string, blocks bool), out *[]any) {
	waiting := p.memory.Waiting()
	slices.SortStableFunc(waiting, func(a, b memory.Candidate) int { return b.Changed.Compare(a.Changed) })
	for _, m := range waiting {
		add("memory", m.ID, cmp.Or(m.Title, "A memory"), "It is remembered only after your word.", false)
		if p.memory.Answers() {
			one := (*out)[len(*out)-1].(fields)
			one["body"], one["choices"], one["seen"] = m.Body, m.Choices, m.Changed
			if m.Replaces != nil {
				one["target"], one["targetSeen"] = m.Replaces.ID, m.Replaces.Changed
				one["replaces"] = cmp.Or(m.Replaces.Title, "a memory")
				one["previous"] = m.Replaces.Body
			}
		}
	}
}
