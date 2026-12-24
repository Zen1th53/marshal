package engines

import (
	"context"
	"strings"
	"testing"
	"time"
)

// A refusal of Antigravity counts for the group of the model that was asked, and an answer
// of a model only for its own group.
func TestGroupsOfAntigravity(t *testing.T) {
	h, f := headWith(t, "antigravity", func(*fake, <-chan struct{}) object { return object{"stopReason": "end_turn"} })
	f.models = []object{{"value": "gemini-4-neon", "name": "Gemini Neon"}, {"value": "claude-opus-5-6", "name": "Opus"}}
	f.model = "gemini-4-neon"
	if _, failed := h.Models(context.Background(), "antigravity"); failed != nil {
		t.Fatal(failed.Text)
	}
	account := func() Account { return of(h, "antigravity")[0] }
	if a := account(); len(a.Limits) != 0 || !strings.Contains(a.NoLimits, "does not tell") {
		t.Errorf("%+v", a)
	}
	say := func(model, refusal string) Event {
		t.Helper()
		anew(h, "antigravity", func(one *fake) {
			one.models, one.model = f.models, "gemini-4-neon"
			one.play = f.play
			if refusal != "" {
				one.refuse = map[string]object{"session/prompt": {"code": -32603, "message": refusal}}
			}
		})
		s, failed := h.Open(context.Background(), Order{Engine: "antigravity", Model: model, Folder: t.TempDir()})
		if failed != nil {
			t.Fatal(failed.Text)
		}
		defer h.Close(s)
		var e Event
		for e = range h.Send(context.Background(), s, Message{Text: "Go."}) {
		}
		return e
	}
	e := say("claude-opus-5-6", "Individual quota reached. Resets in 100h11m27s.")
	if !e.Failed.Limit.Reached || !e.Failed.Limit.Model || !strings.HasPrefix(e.Failed.Text, "The usage limit of your Antigravity account for Claude and GPT models is reached. It is free again at ") {
		t.Errorf("%+v", e.Failed)
	}
	a := account()
	if a.Full || a.NoLimits != "" || len(a.Limits) != 1 || a.Limits[0].Pool != "Claude and GPT" || a.Limits[0].Used != 100 || time.Until(a.Limits[0].Resets) < 100*time.Hour {
		t.Errorf("%+v", a)
	}
	if !h.RoomFor("antigravity", "", "") || h.RoomFor("antigravity", "", "claude-opus-5-6") || h.RoomFor("antigravity", "", "something") {
		t.Error("the room of one group is taken for that of another")
	}
	if say("", ""); len(account().Limits) != 1 {
		t.Error("an answer of Gemini freed the limit of Claude")
	}
	say("", "Individual quota reached. Resets in 2h.")
	if a = account(); !a.Full || len(a.Limits) != 2 || time.Until(a.Free) > 2*time.Hour || h.RoomFor("antigravity", "", "") {
		t.Errorf("%+v", a)
	}
	if say("claude-opus-5-6", ""); account().Full || len(account().Limits) != 1 {
		t.Errorf("%+v", account())
	}

	now := time.Now()
	if (spent{at: now}).over(now) || !(spent{at: now.Add(-spentAtLeast)}).over(now) || !(spent{now, now}).over(now) {
		t.Error("a refusal counts for a wrong time")
	}
}

// A used-up account is told with the one that has room, and nothing moves to that one
// before an order names it.
func TestAccountStaysChosen(t *testing.T) {
	h, _ := headWith(t, "codex", nil)
	second := twoAccounts(t)
	var used []string
	anew(h, "codex", func(f *fake) {
		folder := "usual"
		for _, one := range f.env {
			if one == "CODEX_HOME="+second {
				folder = "second"
			}
		}
		used = append(used, folder)
		f.who = object{"state": "authenticated", "accounts": []object{{"label": "Plus", "email": folder + "@example.org"}}}
		f.pools = []object{}
		if folder == "usual" {
			f.refuse = map[string]object{"session/prompt": {"code": -32003, "message": "Quota exceeded", "data": object{"poolId": "codex", "resetsAt": "2099-10-06T18:00:00Z"}}}
		}
		f.play = func(*fake, <-chan struct{}) object { return object{"stopReason": "end_turn"} }
	})
	other := of(h, "codex")[1].ID
	if _, failed := h.Check(context.Background(), "codex", other, nil); failed != nil {
		t.Fatal(failed.Text)
	}
	send := func(s Session) (last Event) {
		for last = range h.Send(context.Background(), s, Message{Text: "Go."}) {
		}
		return last
	}
	s := start(t, h, "codex")
	used = nil
	for range 2 {
		if e := send(s); !e.Failed.Limit.Reached || e.Failed.Limit.Account != "" {
			t.Errorf("%+v", e)
		}
	}
	if room := h.WithRoom("codex", ""); len(room) != 1 || room[0].ID != other || h.RoomFor("codex", "", "") || !h.RoomFor("codex", other, "") {
		t.Errorf("%+v", room)
	}
	if len(used) != 0 {
		t.Errorf("another engine was started: %q", used)
	}
	start(t, h, "codex")
	s, failed := h.Open(context.Background(), Order{Engine: "codex", Account: other, Folder: t.TempDir()})
	if failed != nil {
		t.Fatal(failed.Text)
	}
	if len(used) != 2 || used[0] != "usual" || used[1] != "second" {
		t.Errorf("the accounts of two orders: %q", used)
	}
	if e := send(s); e.Kind != KindFinished {
		t.Errorf("%+v", e)
	}
	if all := of(h, "codex"); !all[0].Full || all[1].Full {
		t.Errorf("%+v", all)
	}
}
