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

// A question of a worker says in every place how long it has waited, and that goes on
// without the question being drawn anew.
func TestAQuestionSaysHowLongItWaits(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	events, since := make(chan web.WorkEvent), time.Now().Add(-10*time.Minute).UTC().Truncate(time.Second)
	needs.Work.Build = func(context.Context, web.Task, web.WorkWith) <-chan web.WorkEvent { return events }
	needs.Work.AnswerJob = func(string, string, string) error { return nil }
	_, p := openWith(t, needs)
	p.until("the engines", func(f frame) bool { return len(f.Conversation.Facts.Model.Options) > 0 })
	p.says(p.do("work", "build", fields{"text": "A page"}), "done")
	events <- web.WorkEvent{Kind: web.WorkAsked, Job: "r1", Question: web.WorkQuestion{ID: "q", Text: "Which page?", At: since, Choices: []web.WorkChoice{{ID: "a", Label: "The first"}}}}
	board := p.shows("waits.0.text", "Which page?")
	if got := at(board, "waits.0.since"); got != since.Format(time.RFC3339) {
		t.Errorf("it waits since %v", got)
	}
	close(events)

	b := newBrowser(t)
	b.module("cards", "console-waits.js")
	said, _ := json.Marshal(at(board, "waits"))
	b.run(`globalThis.host = document.createElement("div"); document.body.append(host);
	  globalThis.box = cards.mountWaits(host, () => {}, () => {}); globalThis.waits = ` + string(said) + `;
	  globalThis.later = minutes => box.update(waits, {now: Date.parse(waits[0].since) + minutes * 60000});
	  later(10); globalThis.first = host.querySelector("li")`)
	b.says(`first.textContent`, "Asked 10 min ago")
	b.run(`later(12)`)
	b.says(`first.textContent + (first === host.querySelector("li"))`, "Asked 12 min ago", "true")
	b.run(`box.update([{place: "memory", id: "m", name: "Phones first", text: "It is new."}], {})`)
	if words := b.says(`[...host.querySelectorAll("li")].filter(x => !x.dataset.leaving).map(x => x.textContent).join()`, "Phones first"); strings.Contains(words, "Asked") {
		t.Error("a memory did not ask:", words)
	}
	b.calm()
}

// The other Marshals of this computer and what was measured in the project stand on the
// page of the computer. One that cannot be read is said, and the other stays.
func TestWhatRunsAndWasMeasured(t *testing.T) {
	t.Parallel()
	needs := newOutside().needs()
	needs.Computer = web.ComputerNeeds{
		Read: func(context.Context) (web.Reading, error) { return web.Reading{Processor: number(10)}, nil },
		Running: func() ([]web.ComputerRunning, error) {
			return []web.ComputerRunning{{Name: "shop", Folder: "/work/shop", Self: true, Same: true, Started: time.Now().Add(-time.Hour)},
				{Name: "films", Folder: "/work/films", Background: true, Version: "1.2", Started: time.Now().Add(-2 * time.Hour)}}, nil
		},
		Figures: func() ([]web.ComputerFigure, error) {
			return []web.ComputerFigure{{Kind: web.FigureCheck, About: "go test ./...", Count: 12, Usual: int64(2 * time.Minute), Most: int64(5 * time.Minute)},
				{Kind: web.FigureMemory, About: "Marshal", Count: 1, Usual: 3.5e9, Most: 3.5e9}}, errors.New("a file is broken")
		},
	}
	_, p := openWith(t, needs)
	said, _ := json.Marshal(p.shows("system.running.1.name", "films"))
	b := newBrowser(t)
	b.module("health", "console-health.js")
	b.run(`globalThis.slot = document.createElement("div"); globalThis.board = ` + string(said) + `;
	  globalThis.page = health.renderHealth(slot, {view: "host", now: Date.now(), frame: board});
	  globalThis.lists = () => [...slot.querySelectorAll(".ch-short")].filter(x => !x.hidden).map(x => x.textContent).join(" | ")`)
	b.says(`lists()`, "shopthis one · /work/shop · for 1 h", "films/work/films · in the background · version 1.2 · for 2 h",
		"Check · go test ./...usually 2 min · at most 5 min · 12 times", "Most memory at once · Marshal3.5 GB, once")
	b.says(`slot.textContent`, "could not all be read")
	// This one alone is not told, and nothing measured leaves no heading behind.
	b.run(`page.update({system: {...board.system, running: board.system.running.slice(0, 1), figures: [], unread: ""}}, Date.now())`)
	if words := b.says(`lists() + "."`); words != "." {
		t.Error("it still says", words)
	}
	b.calm()
}
