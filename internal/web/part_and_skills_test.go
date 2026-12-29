package web_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// The page of a part: what an engine read in it, who builds it, and a problem that is
// followed. Work on the part goes to the one who was chosen for it.
func TestThePageOfAPart(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	planned, asked := make(chan bool, 1), make(chan string, 1)
	chosen := make(chan web.MapBuilder, 1)
	release := make(chan struct{})
	built := make(chan web.WorkWith, 1)
	needs.Work.Build = func(_ context.Context, _ web.Task, with web.WorkWith) <-chan web.WorkEvent {
		built <- with
		out := make(chan web.WorkEvent)
		close(out)
		return out
	}
	needs.Map = web.MapNeeds{
		Show: func(web.MapLook) (web.Drawing, error) {
			return web.Drawing{Revision: 1, Digest: "one", Accepted: true, Parts: []web.MapBox{{ID: "store", Name: "Store"}}}, nil
		},
		Point: func(context.Context, web.Selection, string) (web.Pointed, error) {
			return web.Pointed{Text: "store"}, nil
		},
		Conform: func(context.Context, string) (web.MapReport, error) {
			return web.MapReport{}, errors.New("not now")
		},
		LastReport: func(context.Context) (web.MapReport, bool, error) {
			return web.MapReport{Made: time.Now(), Old: true, Findings: []web.MapFinding{{Part: "store", Text: "It uses the shop."}, {Part: "store", Text: "No reader.", Unknown: true}}}, true, nil
		},
		Problems: func() ([]web.MapProblem, error) {
			return []web.MapProblem{{ID: "p1", State: web.ProblemOpen, Since: time.Now(), Finding: web.MapFinding{Part: "store", Text: "It uses the shop."}}}, nil
		},
		PlanProblem: func(id string, on bool) error { planned <- on && id == "p1"; return nil },
		Builders: func() (map[string]web.MapBuilder, error) {
			return map[string]web.MapBuilder{"store": {Engine: "codex", Model: "gpt"}}, nil
		},
		ChooseBuilder: func(part string, who web.MapBuilder) error { chosen <- who; return nil },
		Inside: func(string) (web.MapPartRead, bool, error) {
			return web.MapPartRead{Made: time.Now(), Old: true}, true, nil
		},
		ReadPartWith: func(_ context.Context, part string, _ web.MapBuilder) <-chan web.MapEvent {
			asked <- part
			out := make(chan web.MapEvent, 2)
			out <- web.MapEvent{Kind: web.MapProgress, Text: "Reading 3 files"}
			go func() { <-release; out <- web.MapEvent{Kind: web.MapFinished}; close(out) }()
			return out
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.map.state", "map")
	m := p.json("GET", "/api/architecture", nil)
	if at(m, "findings.store.1.id") != "p1" || at(m, "findings.store.2") != nil || at(m, "conform.old") != true || at(m, "conform.differences") != 1.0 || at(m, "builders.store.engine") != "codex" {
		t.Fatalf("the map is %v", m)
	}
	p.says(p.do("map", "order", fields{"kind": "part", "id": "store", "name": "Store", "words": "Mend it"}), "done")
	if with := <-built; with.Engine != "codex" || with.Model != "gpt" {
		t.Errorf("it was given to %v", with)
	}
	p.says(p.do("map", "plan", fields{"id": "p1", "on": true}), "done")
	if !<-planned {
		t.Error("another problem was planned")
	}
	p.says(p.do("map", "builder", fields{"id": "store", "engine": "claude", "model": "opus", "effort": "high"}), "done")
	if who := <-chosen; who != (web.MapBuilder{Engine: "claude", Model: "opus", Effort: "high"}) {
		t.Errorf("chosen was %v", who)
	}
	if in := p.json("GET", "/api/places/map?what=inside&text=store", nil); in["read"] != true || in["old"] != true {
		t.Errorf("the part says %v", in)
	}
	p.says(p.do("map", "readpart", fields{"id": "store", "name": "Store"}), "done")
	if got := <-asked; got != "store" {
		t.Errorf("%s was read", got)
	}
	p.shows("places.map.drawing.progress", "Reading 3 files")
	p.shows("places.map.drawing.part", "Store")
	p.says(p.do("map", "create", nil), "refused")
	close(release)
	p.shows("places.map.drawing", nil)

	place, _ := json.Marshal(fields{"ready": true, "state": "map", "can": fields{"point": true, "talk": true, "readpart": true, "inside": true, "plan": true, "builder": true}})
	b := mountMap(t, m, fields{"places": fields{"map": json.RawMessage(place)}})
	b.run(`globalThis.show = place => map.update({folder: "/p", settings: {engines: {claude: {model: {options: [{id: "opus", name: "Opus", efforts: [{id: "high", name: "High"}]}]}}, codex: {model: {options: [{id: "gpt", name: "GPT"}]}}}},
	  places: {map: {version: ++version, trouble: "", busy: "", indexed: true, ...place}}}, {current: "architecture"});
	  found = {status: "done", read: true, old: true, made: "2026-01-02T09:00:00Z"}; globalThis.here = ` + string(place) + `; show(here)`)
	b.run(`press(slot, "Select Store")`)
	b.says(`slot.textContent`, "The code or the map has changed since then.", "It uses the shop.", "Who builds this part", "Its files have changed since.")
	b.run(`press(slot, "It will be mended: It uses the shop.")`)
	b.last(`"plan",{"id":"p1","on":true}`)
	b.run(`press(slot, "Engine for this part: Claude")`)
	b.last(`"builder",{"id":"store","engine":"claude","model":"","effort":""}`)
	b.run(`press(slot, "Read what happens in Store")`)
	b.last(`"readpart",{"id":"store","name":"Store"}`)
	b.run(`show({...here, drawing: {state: "running", part: "Store", progress: "Reading 3 files", steps: []}})`)
	b.says(`slot.textContent`, "Reading what happens in Store", "Reading 3 files")
	b.run(`press(slot, "Stop reading")`)
	b.last(`"stop"`)
	b.calm()
}

// The skills of the engines, the last changes of the settings and a test command of
// the user's own.
func TestSkillsChangesAndOwnCommand(t *testing.T) {
	needs := newOutside().needs()
	kept := make(chan string, 1)
	needs.Team.Skills = func() []web.EngineSkill {
		return []web.EngineSkill{{Name: "deploy", Engine: "claude", Whose: "project"}}
	}
	needs.Settings.History = func() ([]web.SettingPast, error) {
		return []web.SettingPast{{At: time.Now(), Title: "Appearance", Was: "Light", Is: "Dark", By: "Web window"}}, nil
	}
	needs.Settings.SetTestCommand = func(command string) error { kept <- command; return nil }
	_, p := openWith(t, needs)
	if skills := p.json("GET", "/api/places/team?what=skills", nil); at(skills, "skills.0.whose") != "project" {
		t.Errorf("the skills are %v", skills)
	}
	if past := p.json("GET", "/api/places/settings?what=history", nil); at(past, "past.0.was") != "Light" {
		t.Errorf("the changes are %v", past)
	}
	p.says(p.do("settings", "command", fields{"text": " make test "}), "done")
	if got := <-kept; got != "make test" {
		t.Errorf("kept was %q", got)
	}

	b := newBrowser(t)
	b.section("settings", "console-settings.js")
	b.run(`answers["/api/places/settings"] = {status: "done", past: [{at: "2026-01-02T09:00:00Z", title: "Appearance", was: "Light", is: "Dark", by: "Web window", onlyHere: false}]};
	  show({settings: {ready: true, trouble: "", can: {set: true, command: true, history: true}, groups: [{heading: "Tests", settings: [
	    {id: "test-command", title: "Test command", kind: "choice", ownText: true, default: true, parts: [{title: "", options: [{id: "", name: "Marshal finds it", chosen: true}]}]}]}]}});
	  replies.command = null; const field = slot.querySelector('[aria-label="Your own command"]'); field.value = "make test"; field.oninput(); press(slot, "Use this command")`)
	b.last(`"command",{"text":"make test"}`)
	// What was refused stays in the field.
	b.says(`slot.querySelector('[aria-label="Your own command"]').value`, "make test")
	b.run(`delete replies.command; press(slot, "Use this command")`)
	if got := b.run(`slot.querySelector('[aria-label="Your own command"]').value`).String(); got != "" {
		t.Errorf("the kept command is still in the field: %q", got)
	}
	b.run(`press(slot, "Last changes")`)
	b.says(`slot.textContent`, "Appearance", "Light → Dark", "Web window")
	b.calm()

	b = newBrowser(t)
	b.section("team", "console-team.js")
	b.run(`answers["/api/places/team"] = {status: "done", skills: [{name: "deploy", about: "Puts it online.", engine: "claude", whose: "plug-in", plugin: "tools"}]};
	  show({team: {can: {skills: true}}}); press(slot, "Show the skills of the engines")`)
	b.says(`slot.textContent`, "deploy", "Puts it online.", "from the plug-in tools")
	b.calm()
}

// A part names its files, and many of them only after a press.
func TestFilesOfAPart(t *testing.T) {
	needs := newOutside().needs()
	needs.Map = web.MapNeeds{
		Show: func(web.MapLook) (web.Drawing, error) {
			return web.Drawing{Revision: 1, Digest: "one", Accepted: true, Parts: []web.MapBox{{ID: "store", Name: "Store", Files: 600}}}, nil
		},
		Files: func(part string, own bool) ([]string, error) {
			if part != "store" {
				return nil, errors.New("There is no such part.")
			}
			if own {
				return []string{"store/own.go"}, nil
			}
			return strings.Split(strings.Repeat("store/a.go ", 599)+"store/z.go", " "), nil
		},
	}
	_, p := openWith(t, needs)
	p.shows("places.map.can.files", true)
	all := p.json("GET", "/api/places/map?what=files&text=store", nil)
	if at(all, "total") != 600.0 || len(at(all, "files").([]any)) != 500 {
		t.Errorf("it names %v of %v files", len(at(all, "files").([]any)), at(all, "total"))
	}
	if own := p.json("GET", "/api/places/map?what=files&text=store&own=1", nil); at(own, "files.0") != "store/own.go" {
		t.Errorf("its own files are %v", own)
	}
	p.says(p.json("GET", "/api/places/map?what=files&text=other", nil), "refused", "There is no such part.")

	b := mountMap(t, p.json("GET", "/api/architecture", nil), fields{"places": fields{"map": fields{"ready": true, "state": "map", "can": fields{"files": true}}}})
	b.run(`found = {status: "done", total: 600, files: Array.from({length: 500}, (_, i) => "store/f" + i + ".go")}; press(slot, "Select Store")`)
	b.says(`asked.at(-1)`, "what=files", "text=store")
	b.says(`slot.querySelector(".ca-files").children.length + slot.querySelector(".ca-files").textContent`, "8", "store/f0.go")
	b.run(`press(slot, "Show all files of Store")`)
	b.says(`slot.querySelector(".ca-files").textContent`, "store/f499.go", "and 100 more")
	b.calm()
}
