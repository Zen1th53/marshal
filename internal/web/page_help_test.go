package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/web"
)

// TestHelpOnThePage meets a reply that failed and goes on from it to a report,
// and uses what the page's own menu offers.
func TestHelpOnThePage(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	needs.Conversation.Project = func() (web.Project, error) {
		return web.Project{Name: "notes", Folder: "/work/notes", Branch: "main", Dirty: 3}, nil
	}
	needs.Install.Version = func() string { return "1.0.0" }
	needs.Install.NewVersion = func(context.Context) web.Update { return web.Update{Newer: true, Version: "9.9.9"} }
	needs.Install.PrepareReportWith = func(words, _ string) (web.Report, error) {
		return web.Report{ID: "r", Fields: []web.Field{{Name: "What went wrong", Value: words}}, Issue: "https://example.org/issues/new?version=1"}, nil
	}
	needs.Install.SendReport = func(context.Context, string) web.Outcome { return web.Outcome{Sent: true, Sentence: "Sent."} }
	needs.Install.Sent = func(context.Context) ([]web.SentReport, error) {
		return []web.SentReport{{At: time.Now(), Sent: true, About: "The map was empty", State: "Fixed in 1.0.1", Page: "https://example.org/1"}}, nil
	}
	_, p := openWith(t, needs)
	p.waitFor("the newer version", func() bool { return at(p.json("GET", "/api/board", nil), "places.install.update.version") == "9.9.9" })
	p.shows("console.status.repository.branch", "main")
	b := newBrowser(t)
	feed := b.whole(p)
	b.says(`document.getElementById("console-news").textContent`, "Marshal 9.9.9 is there.")
	b.says(`document.getElementById("console-dots").hidden`, "false")
	b.run(`press(document.getElementById("console-menu"), "Link for another browser")`)
	if link := b.run("globalThis.copied").String(); !strings.HasPrefix(link, p.base+"/?t=") {
		t.Errorf("copied %q", link)
	}
	if menu := b.says(`document.getElementById("console-menu").querySelectorAll("a").length + "!"`, "!"); menu != "0!" {
		t.Errorf("the menu leads out of Marshal: %s", menu)
	}
	b.run(`document.getElementById("console-skip").onclick({preventDefault() {}})`)
	b.says("document.activeElement.id", "console-lead")

	p.tell(map[string]any{"action": "send", "text": "bad button"})
	p.waitFor("the failure", func() bool { return at(p.json("GET", "/api/board", nil), "thread.turns.0.state") == "failed" })
	feed()
	b.says(`document.getElementById("console-dots").hidden`, "true")
	b.run(`press(document.getElementById("console-thread"), "Report this")`)
	feed()
	b.says(`document.getElementById("console-section").textContent`, "The map was empty", "Fixed in 1.0.1")
	b.says(`document.querySelector(".rp-words").value`, "The reply ended early: It failed.")
	b.run(`press(document.getElementById("console-section"), "Show the report")`)
	// The public page has none of the user's words.
	if links := b.says(`[...document.getElementById("console-section").querySelectorAll("a")].map(a => a.getAttribute("href") || a.href).join(" ")`, "https://example.org/issues/new?version=1"); strings.Contains(links, "ended") {
		t.Errorf("the words of the user stand in a public link: %s", links)
	}
	b.says(`document.getElementById("console-section").textContent`, "Save it as a file")
	b.calm()
}

func TestAMemoryThatReplacesAnother(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("memory", "console-memory.js")
	b.run(`show({memory: {ready: true, version: 1, can: {choose: true}, waiting: [{id: "2", title: "Use tabs", body: "New", kind: "decision", replaces: {id: "1", title: "Use spaces", body: "Old"}, choices: [{id: "keep", label: "Keep"}]}]}})`)
	b.says("slot.textContent", "takes the place of “Use spaces”", "Old")
	b.calm()
}

func TestAStepOfAWorkerShowsItsOutput(t *testing.T) {
	t.Parallel()
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`show({work: {ready: true, loaded: true, version: 1, can: {}, runs: [], tasks: [], functions: [], own: [],
	  jobs: [{id: "j", kind: "build", title: "Notes", run: "", state: "running", text: "", button: {}, started: "2026-01-02T09:00:00Z", steps: [{title: "Run go test", state: "failed", output: "FAIL notes"}]}]}});
	  slot.querySelectorAll(".ct-toggle").find(n => n.textContent.includes("Notes")).click()`)
	b.says("slot.textContent", "Run go test", "FAIL notes")
	b.calm()
}

func TestPinnedConversations(t *testing.T) {
	t.Parallel()
	o := newOutside()
	needs := o.needs()
	pinned := map[string]bool{}
	needs.Conversation.Conversations = func() ([]web.Summary, error) {
		return []web.Summary{{ID: "a", Title: "New"}, {ID: "b", Title: "Old", Pinned: pinned["b"]}}, nil
	}
	needs.Conversation.Pin = func(id string, on bool) error { pinned[id] = on; return nil }
	_, p := openWith(t, needs)
	p.tell(map[string]any{"action": "pin", "target": "b", "value": "on"})
	if r := p.tell(map[string]any{"action": "sessions"}); len(r.Sessions) != 2 || r.Sessions[0].ID != "b" {
		t.Errorf("the pinned one is not first: %+v", r.Sessions)
	}
}
