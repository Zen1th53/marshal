//go:build linux && !governed

package tui

import (
	"slices"
	"strings"
	"testing"
)

const paletteGoldenName = "palette"

// shippedPaletteAllowList is the reviewed list of what the shipped palette
// (Space / Ctrl+K) offers, in order: the Board's keys, then the user
// commands no key runs. A new row is a product decision: add it here only
// with the review, so the registry's internal menus (claims, evidence,
// budget, goal, team, policy…) cannot creep back.
var shippedPaletteAllowList = []string{
	// v0.9.4 ("One screen, few keys"): every view, overlay and inspector is
	// in Ctrl+K; the core Home keys come first.
	"view.board", "view.host", "view.memory", "view.providers", "view.plan", "view.architecture",
	"view.verify", "view.security", "view.classic", "view.from-classic", "view.worker", "view.split", "view.focus", "view.chat-native", "view.chat-tmux",
	"home.chat", "home.web", "marshal.say", "workers.stop", "home.quit", "task.retry", "home.decide", "home.run", "home.inbox", "home.ready", "board.close", "task.diff", "architecture.browse",
	"memory.decide", "memory.scroll", "providers.verify", "providers.route", "arch.open",
	"marshal.pick", "marshal.chat", "command.line", "palette", "help", "interrupt",
	"fkey.help", "fkey.review", "fkey.status", "fkey.models", "fkey.mcp", "fkey.codex", "fkey.claude", "fkey.opencode", "fkey.update", "fkey.agy",
	// "Report a problem from inside Marshal" (/report).
	"run.resume", "run.close", "web.open", "app.doctor", "report.problem",
}

// shippedPaletteRunRows are the families of rows a run adds to the live
// palette since v0.9.4: one inspector and one model change per task, one
// row per worker pane, and the steps a Manual task may take now.
var shippedPaletteRunRows = []string{"task.details/", "task.model/", "worker.pane/", "manual.build/", "manual.review/", "manual.merge/", "manual.return/"}

func TestShippedPaletteAllowList(t *testing.T) {
	check := func(name string, actions []PaletteAction) {
		var got []string
		for _, a := range actions {
			if family, _, ok := strings.Cut(a.ID, "/"); ok {
				if !slices.Contains(shippedPaletteRunRows, family+"/") {
					t.Errorf("%s palette lists an unreviewed run row %q", name, a.ID)
				}
				continue
			}
			got = append(got, a.ID)
		}
		if !slices.Equal(got, shippedPaletteAllowList) {
			t.Errorf("%s palette lists\n%q\nwant the reviewed list\n%q", name, got, shippedPaletteAllowList)
		}
	}
	// The palette as the workspace builds it and as it rebuilds on open.
	check("static", append(boardPaletteActions(nil), paletteRegistryActions()...))
	w, _ := boardWorkspace(t)
	defer w.Close()
	check("live", w.palette.refresh())
}

func TestShippedPaletteRunControls(t *testing.T) {
	w, _ := boardWorkspace(t)
	defer w.Close()
	row := func(id string) PaletteAction {
		t.Helper()
		for _, a := range w.palette.refresh() {
			if a.ID == id {
				return a
			}
		}
		t.Fatalf("the palette has no %s row", id)
		return PaletteAction{}
	}
	if stop := row("workers.stop"); stop.Key == nil || stop.Shortcut != "Ctrl+X" || stop.Disabled {
		t.Fatalf("stop-all row: %+v", stop)
	}
	if resume := row("run.resume"); resume.Command != "/continue" || resume.Disabled {
		t.Fatalf("Continue row: %+v", resume)
	}
	for _, a := range w.palette.refresh() {
		if slices.Contains([]string{"run.pause", "goal.pause", "goal.resume", "goal.cancel", "team.pause_resume"}, a.ID) {
			t.Fatalf("obsolete work control: %+v", a)
		}
	}
}
