package web_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

func TestPlanKeepsItsRevision(t *testing.T) {
	needs := newOutside().needs()
	needs.Work.TasksText = func() (string, string, error) { return "A", "first", nil }
	needs.Work.SaveTasks = func(text, revision string) ([]web.Task, error) {
		if text != "new A" || revision != "first" {
			t.Error("lost edit or revision")
		}
		return nil, errors.New("The list changed.")
	}
	_, p := openWith(t, needs)
	url := "/api/places/work?what=text"
	got := p.json("GET", url, nil)
	if got["revision"] != "first" {
		t.Fatal("no revision")
	}
	p.says(p.do("work", "text", fields{"text": "new A", "revision": got["revision"]}), "refused", "list changed")
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`answers["/api/places/work?what=text"]={status:"done",text:"A",revision:"first"};
 show({work:{ready:true,loaded:true,version:1,can:{text:true},functions:[],tasks:[],own:[],jobs:[],runs:[]}});
 press(slot,"Edit the plan as text")`)
	b.run(`const area=slot.querySelector(".ct-text textarea"); area.value="new A"; replies.text=null; press(slot,"Save")`)
	b.last(`"text",{"text":"new A","revision":"first"}`)
	b.says(`slot.querySelector(".ct-text textarea").value`, "new A")
	b.calm()
}

func TestRestartRecognizesThePreviousTab(t *testing.T) {
	needs := newOutside().needs()
	w, p := openWith(t, needs)
	needs.PreviousSession = w.Restarting()
	p.shows("restarting", true)
	_, next := openWith(t, needs)
	for _, session := range []string{p.bearer, "unknown"} {
		q, _ := http.NewRequest("GET", next.base+"/api/events", nil)
		q.Header.Set("Authorization", "Bearer "+session)
		r, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 401 || (r.Header.Get("X-Marshal-Restart") == "1") != (session == p.bearer) {
			t.Fatal("wrong restart response", r.StatusCode)
		}
	}
}

func TestLimitsFollowTheDisplayedModel(t *testing.T) {
	needs := newOutside().needs()
	seen := make(chan string, 10)
	needs.Limits.LimitsFor = func(_ context.Context, engine, model string) ([]web.Account, error) {
		seen <- engine + " " + model
		return nil, nil
	}
	_, p := openWith(t, needs)
	p.shows("marshal.model", "opus")
	p.waitFor("limits for opus", func() bool {
		select {
		case s := <-seen:
			return s == "claude opus"
		default:
			return false
		}
	})
	p.tell(fields{"action": "resume", "target": "kept-2"})
	p.shows("marshal.model", "gpt")
	p.waitFor("limits for gpt", func() bool {
		select {
		case s := <-seen:
			return s == "codex gpt"
		default:
			return false
		}
	})
}
