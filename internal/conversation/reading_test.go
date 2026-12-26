package conversation

import (
	"context"
	"testing"
)

// In a mode in which the engine only reads, a change that it refused by itself did not fail.
// One that the user allowed and that then failed did, and so did any change in another mode.
func TestAChangeThatTheChosenModeRefusedIsDeclined(t *testing.T) {
	d := newDuo()
	h := connected(d.Needs)
	id, n := "", 0
	for mode, want := range map[string]string{"plan": "1", "ask": ""} {
		events := h.Take(context.Background(), Message{Conversation: id, Text: "Edit", Engine: "a", PermissionMode: mode})
		n++
		_, lead := d.got(t, "lead a", n)
		step := func(id string, s ActivityState, why string) {
			lead.says <- Event{Kind: ActivityStep, Activity: Activity{ID: id, Title: "Change a.md", State: s, Output: why}}
		}
		step("1", ActivityStarted, "")
		step("1", ActivityFailed, "It only reads.")
		step("2", ActivityStarted, "")
		lead.says <- Event{Kind: Asked, Question: Question{ID: "q", Text: "May I?", Choices: []Choice{{ID: "y"}, {ID: "n", No: true}}}}
		step("2", ActivityFailed, "The disk is full.")
		lead.reply("ok")
		told := ""
		for _, ev := range rest(t, events) {
			if id = ev.Conversation; ev.Kind == ActivityStep && ev.Activity.Declined {
				told += ev.Activity.ID
			}
		}
		saved := ""
		for _, p := range last(t, h, id).Reply {
			if p.Activity != nil && p.Activity.Declined {
				saved += p.Activity.ID
			}
		}
		if told != want || saved != want {
			t.Errorf("in %s: told %q, saved %q", mode, told, saved)
		}
	}
	h.Close()
}
