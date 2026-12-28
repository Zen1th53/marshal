package web_test

import (
	"strings"
	"testing"
)

// A connected result can break a rule of the tree and not build either. Tasks says both.
func TestTasksSaysThatABrokenResultDoesNotBuild(t *testing.T) {
	b := newBrowser(t)
	b.section("tasks", "console-tasks.js")
	b.run(`show({work: {ready: true, loaded: true, version: 1, can: {accept: true, fixtree: true, decline: true}, functions: [], tasks: [], own: [], jobs: [],
	  runs: [{id: "r1", title: "Gift wrap", engine: "codex", state: "finished", button: {}, started: "2026-01-02T09:00:00Z", ended: "2026-01-02T09:05:00Z", branch: "work/r1", into: "main", yours: true,
	    tree: {Refused: true, First: "price points sideways to store."}, breaks: ["price points sideways to store."], why: "The project does not build with this connection: web/web.go:38:33."}]}})`)
	got := b.says(`slot.querySelector(".ct-lanes").textContent`, "price points sideways to store.", "does not build with this connection: web/web.go:38:33.")
	if strings.Count(got, "does not build") != 1 {
		t.Error(got)
	}
	b.calm()
}
