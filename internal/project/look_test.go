package project

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLookForConversations(t *testing.T) {
	o := newOldPlace(t)
	line := `{"type":"user","sessionId":"%s","cwd":"%s","timestamp":"%d-01-01T00:00:10Z","message":{"content":"%s"}}` + "\n"
	talk := func(name, folder string, year int, text string) {
		o.write(filepath.Join(o.claude, name+".jsonl"), fmt.Sprintf(line, name, folder, year, text))
	}
	talk("old", o.folder, 2020, "Said long ago")
	talk("new", o.folder, 2026, "Said to the engine")
	talk("ours", o.folder, 2026, "Said here")
	talk("other", "/another/project", 2026, "Said elsewhere")
	p := openIn(t, t.TempDir(), o.folder)
	ours := func(engine, session string) bool { return engine == "claude" && session == "ours" }
	look := func() map[string]string {
		found, notes := p.LookForConversations(ours)
		if len(notes) != 0 {
			t.Error(notes)
		}
		texts := map[string]string{}
		for _, c := range found {
			turns, err := p.EarlierTurns(c.ID)
			if err != nil || len(turns) != 1 || c.Engine != "Claude Code" || c.Time.IsZero() {
				t.Errorf("%+v: %v, %v", c, turns, err)
				continue
			}
			texts[c.Title] = turns[0].Text
		}
		return texts
	}
	same(t, "found", look(), map[string]string{"Said long ago": "Said long ago", "Said to the engine": "Said to the engine"})
	for _, id := range []string{"claude/new", "engine/claude/other", "engine/last", "engine/journal/x", "engine/", "engine"} {
		if _, err := p.EarlierTurns(id); err == nil {
			t.Errorf("%q was read", id)
		}
	}

	// What OwnSession was told of is left out by itself: after a restart, and after
	// a copy from before was brought back.
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	first := openIn(t, dir, o.folder)
	before, err := first.SaveCopy()
	must(err)
	must(first.OwnSession("claude", "new"))
	must(first.OwnSession("codex", "old")) // of another engine
	must(first.OwnSession("claude", ""))
	_, err = first.RestoreCopy(before.ID)
	must(err)
	titles := func(p *Project, known func(engine, session string) bool) string {
		found, _ := p.LookForConversations(known)
		var all []string
		for _, c := range found {
			all = append(all, c.Title)
		}
		slices.Sort(all)
		return strings.Join(all, ", ")
	}
	again := openIn(t, dir, o.folder)
	same(t, "without its own", titles(again, nil), "Said here, Said long ago")
	same(t, "and without the known ones", titles(again, ours), "Said long ago")

	// With an earlier Marshal, what its list has is not found again, and what the
	// user forbade it to read stays unread.
	state := o.base(o.state("state.db"), o.sample("state.sql"))
	talk("late", o.folder, 2099, "Said after it")
	same(t, "found beside the list", look(), map[string]string{"Said after it": "Said after it"})
	if _, err := state.Exec("INSERT INTO operator_read_grants VALUES ('any', ?, 0, '')", filepath.Dir(o.claude)); err != nil {
		t.Fatal(err)
	}
	if found, notes := p.LookForConversations(nil); len(found) != 0 || len(notes) != 1 {
		t.Errorf("forbidden, and yet %v, %v", found, notes)
	}
}
