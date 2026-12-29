package marshal

import (
	"bytes"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal"
)

// All that a user does with the memory, through the requests of both windows. After each
// step both show the same, and once more after a restart.

// shownMemory is a memory as a window shows it.
type shownMemory struct {
	ID, Title, Body, Kind string
	Changed               time.Time
	Replaces              *shownMemory
	Choices               []struct{ ID, Label string }
}

// remembering is an open Marshal and what its memory has to be.
type remembering struct {
	*testing.T
	folder, state string
	r             *root
	d             *duo
	p             *page
	f             frame

	kept    map[string]string // title to body
	waiting []string          // titles
	gone    []string          // titles, the last one first
}

func remembers(t *testing.T, folder, state string) *remembering {
	t.Helper()
	m := &remembering{T: t, folder: folder, state: state, kept: map[string]string{}}
	t.Setenv(stateVariable, state)
	m.open()
	t.Cleanup(func() { m.r.close() })
	return m
}

func (m *remembering) open() {
	m.Helper()
	m.r, m.d = beginDuo(m.T, m.folder, m.state)
	m.p, m.f = startPage(m.T, m.r)
}

func (m *remembering) reads(what string, out any) {
	m.Helper()
	if err := json.Unmarshal([]byte(m.p.get("/api/places/memory?"+what)), out); err != nil {
		m.Fatal(err)
	}
}

// one is the kept memory with that title, as the page shows it.
func (m *remembering) one(title string) shownMemory {
	m.Helper()
	var all struct{ Entries []shownMemory }
	m.reads("find=", &all)
	at := slices.IndexFunc(all.Entries, func(s shownMemory) bool { return s.Title == title })
	if at < 0 {
		m.Fatalf("%q is not kept: %+v", title, all.Entries)
	}
	return all.Entries[at]
}

func (m *remembering) waits(title string) (found shownMemory) {
	m.Helper()
	m.p.shows("the proposal "+title, func(f frame) bool {
		var s struct {
			Places struct {
				Memory struct{ Waiting []shownMemory }
			}
		}
		if json.Unmarshal([]byte(f.raw), &s) != nil {
			return false
		}
		at := slices.IndexFunc(s.Places.Memory.Waiting, func(s shownMemory) bool { return s.Title == title })
		if at >= 0 {
			found = s.Places.Memory.Waiting[at]
		}
		return at >= 0
	})
	return found
}

func (m *remembering) press(action string, body map[string]any) map[string]any {
	m.Helper()
	body["section"], body["action"] = "memory", action
	got := m.p.ask("/api/do", body)
	if got["status"] != "done" {
		m.Fatalf("%s: %v", action, got)
	}
	return got
}

// answer presses Keep or Drop on the page.
func (m *remembering) answer(one shownMemory, label string) {
	m.Helper()
	for _, c := range one.Choices {
		if strings.HasPrefix(c.Label, label) {
			body := map[string]any{"id": one.ID, "choice": c.ID, "seen": one.Changed}
			if one.Replaces != nil {
				body["target"], body["targetSeen"] = one.Replaces.ID, one.Replaces.Changed
			}
			m.press("choose", body)
			return
		}
	}
	m.Fatalf("no %s: %+v", label, one.Choices)
}

// uses is a call of a memory tool by an engine, whose tool server is a program of its own.
func (m *remembering) uses(tool string, arguments map[string]any) string {
	m.Helper()
	call, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": tool, "arguments": arguments}})
	start, err := m.r.memory.ToolsStart(m.folder, m.f.Conversation.ID)
	if err != nil {
		m.Fatal(err)
	}
	var told bytes.Buffer
	if _, err := serveTools(start.Args, bytes.NewReader(append(call, '\n')), &told); err != nil || strings.Contains(told.String(), `"isError":true`) {
		m.Fatalf("%s: %v %s", tool, err, told.String())
	}
	return told.String()
}

// holds compares both windows with what has to be.
func (m *remembering) holds(when string) {
	m.Helper()
	var page struct {
		Entries []shownMemory
		Trouble string
	}
	var past struct{ Gone []shownMemory }
	m.reads("find=", &page)
	m.reads("what=gone", &past)
	glass := m.r.needsOfTerminal(nil).Memory
	kept, err := glass.Search("")
	gone, bad := glass.Gone()
	waiting, worse := glass.Waiting()
	if err != nil || bad != nil || worse != nil || page.Trouble != "" || len(page.Entries) != len(m.kept) || len(kept) != len(m.kept) {
		m.Fatalf("%s: %v %v %v %+v %+v instead of %v", when, err, bad, worse, page, kept, m.kept)
	}
	for i := range kept {
		if m.kept[kept[i].Title] != kept[i].Body || m.kept[page.Entries[i].Title] != page.Entries[i].Body {
			m.Fatalf("%s: %+v %+v instead of %v", when, kept[i], page.Entries[i], m.kept)
		}
	}
	names := func(all []shownMemory) []string { return convert(all, func(s shownMemory) string { return s.Title }) }
	if got := names(past.Gone); !slices.Equal(got, m.gone) || !slices.Equal(convert(gone, func(g terminal.MemoryGone) string { return g.Title }), m.gone) {
		m.Fatalf("%s: gone %v %+v instead of %v", when, got, gone, m.gone)
	}
	if got := convert(waiting, func(c terminal.Candidate) string { return c.Title }); !slices.Equal(got, m.waiting) {
		m.Fatalf("%s: %v waits instead of %v", when, got, m.waiting)
	}
	m.p.shows(when+": what waits on the page", func(f frame) bool { return len(f.Places.Memory.Waiting) == len(m.waiting) })
}

// step compares, starts Marshal again and compares once more.
func (m *remembering) step(when string) {
	m.Helper()
	m.holds(when)
	m.r.close()
	m.open()
	m.holds(when + ", after a restart")
}

// told is what the engine of a new conversation is told with its first message.
func (m *remembering) told(engine string) string {
	m.Helper()
	if len(m.f.Thread.Turns) > 0 {
		m.p.conversation(m.f, "new", "")
		m.f = m.p.until("a new conversation", func(f frame) bool { return f.Conversation.ID != m.f.Conversation.ID && len(f.Thread.Turns) == 0 })
	}
	if model := map[string]string{"claude": "opus", "codex": "gpt"}[engine]; m.f.Conversation.Facts.Model.Current != model { // a new one starts with the last one chosen
		m.p.press(m.f, map[string]any{"action": "model", "provider": engine, "value": model})
		m.f = m.p.until("the other engine", usesModel(model))
	}
	m.p.say(m.f, "Look at the "+engine+" part")
	m.f = m.p.until("the reply", ended(1))
	return m.d.last(m.T, engine).text
}

func TestAllOfTheMemoryInBothWindows(t *testing.T) {
	m := remembers(t, t.TempDir(), t.TempDir())
	m.holds("an empty memory")

	// Proposed by an engine: it waits, no engine is told, and Keep keeps it.
	m.uses("memory_remember", map[string]any{"title": "Deploy day", "body": "On Mondays.", "kind": "decision"})
	m.uses("memory_remember", map[string]any{"title": "Use tabs", "body": "Everywhere.", "kind": "preference"})
	m.waits("Deploy day")
	m.waits("Use tabs")
	all, err := m.r.needsOfTerminal(nil).Memory.Waiting()
	if err != nil || len(all) != 2 {
		t.Fatalf("%+v %v", all, err)
	}
	m.waiting = convert(all, func(c terminal.Candidate) string { return c.Title })
	m.step("two proposals")
	if told := m.told("claude"); strings.Contains(told, "Deploy day") || strings.Contains(told, "Use tabs") {
		t.Fatalf("told before the user kept it: %q", told)
	}
	m.answer(m.waits("Deploy day"), "Keep")
	m.waiting, m.kept["Deploy day"] = []string{"Use tabs"}, "On Mondays."
	m.step("Keep")

	// Dropped in the terminal.
	glass := m.r.needsOfTerminal(nil).Memory
	all, _ = glass.Waiting()
	if err := glass.ChooseSeen(all[0].ID, "drop", all[0].Changed, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	m.waiting, m.gone = nil, []string{"Use tabs"}
	m.step("Drop")

	// Written in the terminal, changed on the page, and brought back in the terminal.
	glass = m.r.needsOfTerminal(nil).Memory
	if err := glass.Add("Port", "The shop listens at 8080.", "fact"); err != nil {
		t.Fatal(err)
	}
	m.kept["Port"] = "The shop listens at 8080."
	m.step("Add")
	port := m.one("Port")
	m.press("edit", map[string]any{"id": port.ID, "title": "Port", "body": "The shop listens at 9090.", "kind": "fact", "seen": port.Changed})
	m.kept["Port"] = "The shop listens at 9090."
	m.step("Edit")
	if got := m.p.ask("/api/do", map[string]any{"section": "memory", "action": "edit", "id": port.ID, "title": "Port", "body": "stale", "kind": "fact", "seen": port.Changed}); got["status"] != "refused" {
		t.Fatalf("a stale edit went through: %v", got)
	}
	glass = m.r.needsOfTerminal(nil).Memory
	past, err := glass.History(port.ID)
	if err != nil || len(past) == 0 || past[len(past)-1].Before == nil || past[len(past)-1].Before.Body != "The shop listens at 8080." {
		t.Fatalf("not its history: %+v %v", past, err)
	}
	if err := glass.BringBack(port.ID, past[len(past)-1].At); err != nil {
		t.Fatal(err)
	}
	m.kept["Port"] = "The shop listens at 8080."
	m.step("an earlier wording")

	// A new one beside a kept one: both windows show the one that it would replace, and a
	// click on one that changed since is refused.
	old := m.one("Port")
	m.uses("memory_remember", map[string]any{"title": "Port now", "body": "The shop listens at 7070.", "kind": "fact", "replaces": old.Title})
	next := m.waits("Port now")
	if all, _ = m.r.needsOfTerminal(nil).Memory.Waiting(); next.Replaces == nil || next.Replaces.Body != old.Body || len(all) != 1 || all[0].Replaces == nil || all[0].Replaces.Body != old.Body {
		t.Fatalf("not shown beside it: %+v %+v", next, all)
	}
	m.waiting = []string{"Port now"}
	m.step("one that replaces another")
	m.press("edit", map[string]any{"id": old.ID, "title": "Port", "body": "The shop listens at 6060.", "kind": "fact", "seen": old.Changed})
	m.kept["Port"] = "The shop listens at 6060."
	if err := m.r.needsOfTerminal(nil).Memory.ChooseSeen(next.ID, "keep", next.Changed, old.ID, old.Changed); err == nil {
		t.Fatal("it replaced a memory that the window did not show")
	}
	m.holds("the refused click")
	soonTrue(t, "the changed one beside it", func() bool {
		all, _ = m.r.needsOfTerminal(nil).Memory.Waiting()
		return len(all) == 1 && all[0].Replaces != nil && all[0].Replaces.Body == "The shop listens at 6060."
	})
	if err := m.r.needsOfTerminal(nil).Memory.ChooseSeen(all[0].ID, "keep", all[0].Changed, all[0].Replaces.ID, all[0].Replaces.Changed); err != nil {
		t.Fatal(err)
	}
	delete(m.kept, "Port")
	m.kept["Port now"], m.waiting = "The shop listens at 7070.", nil
	m.step("Keep in the place of another")

	// Found by its words, also by an engine and for a worker.
	var found struct{ Entries []shownMemory }
	m.reads("find="+url.QueryEscape("listens shop"), &found)
	if at, err := m.r.needsOfTerminal(nil).Memory.Search("mondays"); len(found.Entries) != 1 || found.Entries[0].Title != "Port now" || err != nil || len(at) != 1 || at[0].Title != "Deploy day" {
		t.Fatalf("%+v %+v %v", found, at, err)
	}
	if told := m.uses("memory_recall", map[string]any{"question": "port of the shop"}); !strings.Contains(told, "7070") || strings.Contains(told, "8080") || strings.Contains(told, "6060") {
		t.Fatalf("an engine finds %s", told)
	}
	if told := m.r.knownFor("Change the port of the shop"); !strings.Contains(told, "7070") || strings.Contains(told, "6060") {
		t.Fatalf("a worker is told %q", told)
	}

	// Each engine is told what is kept and nothing of what is not any more, and what the
	// other one did, until the user takes that away.
	for _, engine := range []string{"claude", "codex"} {
		told := m.told(engine)
		if !strings.Contains(told, "7070") || !strings.Contains(told, "On Mondays.") || strings.Contains(told, "Use tabs") || strings.Contains(told, "6060") || strings.Contains(told, "8080") {
			t.Fatalf("%s is told %q", engine, told)
		}
	}
	if told := m.told("codex"); !strings.Contains(told, "Look at the claude part") {
		t.Fatalf("Codex does not hear of Claude's work: %q", told)
	}
	m.press("tell", map[string]any{"reader": "codex", "author": "claude", "told": false})
	m.step("work that is not told")
	if hidden, err := m.r.needsOfTerminal(nil).Memory.NotTold(); err != nil || len(hidden) != 1 || hidden[0].Reader != "codex" || hidden[0].Author != "claude" {
		t.Fatalf("%+v %v", hidden, err)
	}
	if told := m.told("codex"); strings.Contains(told, "Look at the claude part") || !strings.Contains(told, "7070") {
		t.Fatalf("Codex hears of Claude's work all the same: %q", told)
	}
	if told := m.told("claude"); !strings.Contains(told, "Look at the codex part") {
		t.Fatalf("Claude does not hear of Codex's work: %q", told)
	}

	// Out in a file, and into another project through the other window.
	var out struct {
		File struct{ Name, Content string }
	}
	m.reads("what=file", &out)
	other := &remembering{T: t, folder: t.TempDir(), state: t.TempDir(), kept: map[string]string{}}
	other.r, other.d = beginDuo(t, other.folder, other.state)
	other.p, other.f = startPage(t, other.r)
	glass = other.r.needsOfTerminal(nil).Memory
	inside, err := glass.LookInFile([]byte(out.File.Content))
	if err != nil || len(inside) != 2 || inside[0].Known {
		t.Fatalf("%+v %v", inside, err)
	}
	if n, err := glass.TakeFromFile([]byte(out.File.Content), convert(inside, func(i terminal.MemoryInFile) string { return i.ID })); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	other.kept = m.kept
	other.step("taken from a file")
	if got := other.press("look", map[string]any{"content": out.File.Content}); len(got["found"].([]any)) != 2 || got["found"].([]any)[0].(map[string]any)["known"] != true {
		t.Fatalf("not known: %v", got)
	}
	other.r.close()

	// Forgotten: gone from both windows and from what engines are told.
	gone := m.one("Port now")
	m.press("delete", map[string]any{"id": gone.ID, "why": "It moved.", "seen": gone.Changed})
	delete(m.kept, "Port now")
	m.gone = slices.Insert(m.gone, 0, "") // that one was forgotten, without its name
	if before := m.one("Deploy day"); before.Body != "On Mondays." {
		t.Fatalf("%+v", before)
	}
	soonTrue(t, "it is gone", func() bool { return !strings.Contains(m.r.knownFor("the port of the shop"), "7070") })
	m.gone = goneNow(m)
	m.step("Forget")
	if told := m.told("claude"); strings.Contains(told, "7070") || !strings.Contains(told, "On Mondays.") {
		t.Fatalf("told what is forgotten: %q", told)
	}
}

// goneNow is the list of the terminal, after a look that it names what was dropped, and not
// what was forgotten.
func goneNow(m *remembering) []string {
	m.Helper()
	all, err := m.r.needsOfTerminal(nil).Memory.Gone()
	names := convert(all, func(g terminal.MemoryGone) string { return g.Title })
	if err != nil || names[0] != "" || slices.Contains(names, "Port now") || !slices.Contains(names, "Use tabs") {
		m.Fatalf("%v %v", names, err)
	}
	return names
}
