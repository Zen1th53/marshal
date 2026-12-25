package marshal

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the twenty-second join connected, through the requests of the page. Only the engines
// are played.

// boardShown is what these tests read of the sections of the page.
type boardShown struct {
	Work struct {
		Runs []struct {
			ID, State                        string
			Paused, Reopens, Talk, Reviewing bool
		}
	}
	Install struct {
		Sent []struct {
			About      string
			Sent, File bool
		}
	}
}

func (p *page) board() boardShown {
	p.t.Helper()
	var d struct{ Places boardShown }
	if err := json.Unmarshal([]byte(p.get("/api/board")), &d); err != nil {
		p.t.Fatal(err)
	}
	return d.Places
}

// A first message that leaves while the models are still read has the engine for itself: the
// one for the next conversation starts only when the reply has ended.
func TestNothingStartsBesideTheFirstReply(t *testing.T) {
	st := &stage{list: time.Second}
	r := timedRoot(t, st)
	defer r.close()
	r.beside.Go(r.openEarly) // as in root.show
	st.ready(t, r, 1)
	window := r.needsOfTerminal(nil)
	modelsRead := func() bool {
		return slices.ContainsFunc(r.engines.Engines(), func(e engines.Engine) bool { return e.Name == "antigravity" && e.Models.Read })
	}
	if modelsRead() {
		t.Fatal("the models were read too soon for this test")
	}
	read, pieces := false, 0
	for e := range window.Send(t.Context(), terminal.Message{Text: "long"}) { // three seconds
		if e.Kind != terminal.TextPiece {
			continue
		}
		pieces++
		if read = modelsRead(); st.opened() != 1 {
			t.Fatalf("%d sessions were opened during the reply", st.opened())
		}
	}
	if !read || pieces < 10 {
		t.Fatalf("the reply had %d pieces, and the models were read during it: %v", pieces, read)
	}
	st.ready(t, r, 2)
}

// A notice that is closed on the page goes from the terminal too, and stays away in both
// while it only changes.
func TestPutAwayOnThePageGoesFromTheTerminal(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	says := r.needsOfTerminal(nil).Says(t.Context())
	p, f := startPage(t, r)
	r.before.say(notice{id: "one", text: "First words"})
	f = p.until("the notice", func(f frame) bool { return len(f.Told) == 1 })
	if s := next(t, says); s.Text != "First words" {
		t.Fatalf("the terminal is told %+v", s)
	}
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "close-told", "value": f.Told[0].Number, "request": "close"})
	if s := next(t, says); s.ID != "one" || !s.Gone {
		t.Fatalf("the terminal is told %+v", s)
	}
	p.until("the end of the notice", func(f frame) bool { return len(f.Told) == 0 })

	r.before.say(notice{id: "one", text: "Changed words"})
	r.before.say(notice{id: "two", text: "Another matter"})
	if s := next(t, says); s.ID != "two" {
		t.Fatalf("the terminal is told %+v", s)
	}
	f = p.until("the other one", func(f frame) bool { return len(f.Told) > 0 })
	if len(f.Told) != 1 || f.Told[0].Text != "Another matter" {
		t.Fatalf("it came back: %+v", f.Told)
	}

	r.before.say(notice{id: "one"}) // the thing is over
	if s := next(t, says); s.ID != "one" || !s.Gone {
		t.Fatalf("the terminal is told %+v", s)
	}
	r.before.say(notice{id: "one", text: "It is so again"})
	if s := next(t, says); s.Text != "It is so again" {
		t.Fatalf("the terminal is told %+v", s)
	}
	p.until("the new one", func(f frame) bool { return len(f.Told) == 2 })
}

// The first page names a reply that was cut off also when many conversations are newer.
func TestOldCutOffIsNamed(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	before, _ := beginDuo(t, folder, state)
	defer before.close()
	p, f := startPage(t, before)
	p.say(f, "First wait")
	p.until("the reply", rawHas("claude says "))
	left := killed(t, state, func() bool {
		all, err := before.needsOfConversation().Store.List("turn")
		return err == nil && slices.ContainsFunc(all, func(c conversation.Record) bool { return strings.Contains(string(c.Data), "claude says ") })
	})

	r, _ := beginDuo(t, folder, left)
	window := r.needsOfTerminal(nil)
	cuts, err := window.CutOffs(t.Context())
	if err != nil || len(cuts) != 1 {
		t.Fatalf("not cut off: %+v %v", cuts, err)
	}
	for range 5 {
		for range window.Send(t.Context(), terminal.Message{Text: "Something newer"}) {
		}
	}
	r.close()

	r, _ = beginDuo(t, folder, left)
	defer r.close()
	visit(t, r).until("the old one on the first page", func(f frame) bool {
		return strings.Contains(waiting(f)[cuts[0].Conversation], "before the reply was done")
	})
}

// A worker is held with a press on the page and goes on with another, one or all.
func TestPauseOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	for i, press := range []string{"pause", "pauseall"} {
		p.do("work", "build", map[string]any{"text": "Stay at it"})
		next(t, e.begun)
		run := ""
		is := func(state string, paused bool) func() bool {
			return func() bool {
				for _, k := range p.board().Work.Runs {
					if (run == "" || k.ID == run) && k.State == state && k.Paused == paused {
						run = k.ID
						return true
					}
				}
				return false
			}
		}
		soonTrue(t, "the worker on the page", is("running", false))
		p.do("work", press, map[string]any{"id": run, "on": true})
		soonTrue(t, press, is("running", true))
		p.do("work", press, map[string]any{"id": run, "on": false})
		soonTrue(t, "that it goes on to its end", is("finished", false))
		if all := p.board().Work.Runs; len(all) != i+1 {
			t.Fatalf("not the same worker: %+v", all)
		}
	}
}

// An ended worker is spoken to in its own session from the page, until it may finish.
func TestReopenOnThePage(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	p.do("work", "build", map[string]any{"text": "Make made.txt"})
	first, second := "", ""
	soonTrue(t, "the ended worker", func() bool {
		for _, k := range p.board().Work.Runs {
			if k.State == "finished" && k.Reopens {
				first = k.ID
			}
		}
		return first != ""
	})
	p.do("work", "reopen", map[string]any{"id": first, "text": "And why?"})
	soonTrue(t, "the open session", func() bool {
		for _, k := range p.board().Work.Runs {
			if k.ID != first && k.State == "running" && k.Talk {
				second = k.ID
			}
		}
		return second != ""
	})
	p.do("work", "talk", map[string]any{"id": second, "on": false})
	soonTrue(t, "its end", func() bool {
		all, _ := r.work.Runs()
		return !slices.ContainsFunc(all, func(k work.Run) bool { return k.State == work.Running })
	})
}

// When the terminal's click on merging was refused for the user's own files, the page has the
// two buttons too, without a click on Accept there.
func TestOwnFilesInTheWayAreKnownOnThePage(t *testing.T) {
	w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
	defer w.r.close()
	w.offers(false)
	if _, err := w.window.Work.Accept(t.Context(), w.run); err == nil {
		t.Fatal("not refused")
	}
	w.offers(true)
	if status, text := w.press("settle", false); status != "done" {
		t.Fatalf("not settled: %q %q", status, text)
	}
	w.offers(false)
}

// A report that is only kept on this computer does not stand among those that were sent.
func TestKeptReportIsNotSent(t *testing.T) {
	r, _ := begin(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, _ := startPage(t, r)
	got := p.ask("/api/do", map[string]any{"section": "install", "action": "prepare", "words": "The list jumps"})
	report, _ := got["report"].(map[string]any)
	if report == nil {
		t.Fatalf("not prepared: %v", got)
	}
	p.do("install", "keep", map[string]any{"id": report["id"]})
	soonTrue(t, "the kept report", func() bool { return len(p.board().Install.Sent) == 1 })
	if one := p.board().Install.Sent[0]; one.Sent || !one.File {
		t.Errorf("the page has %+v", one)
	}
	sent, err := r.needsOfWeb().Install.Sent(t.Context())
	if all := r.install.EarlierReports(); err != nil || len(sent) != 1 || sent[0].Sent != all[0].Sent {
		t.Errorf("%+v %v", sent, err)
	}
}

// The page's "This computer" has what else this computer tells of itself, and no figure that
// was not measured.
func TestOtherDisksAndCards(t *testing.T) {
	all := toWebReading(project.Computer{
		Disks: []project.ComputerDisk{{Place: "/", Total: 100, Free: 40, Project: true}, {Place: "/films", Total: 10, Free: 4, System: true, GoCache: true}},
		Cards: []project.GraphicsCard{{Name: "Card", Busy: 30, BusyKnown: true, Celsius: 9}}, Drives: []project.DriveHeat{{Celsius: 41}},
	}).Devices
	if len(all) != 3 {
		t.Fatalf("%+v", all)
	}
	disk, card, drive := all[0], all[1], all[2]
	if disk.Name != "/films" || disk.Space.Used != 6 || disk.Space.Total != 10 || disk.Note != "The system is on it. Go keeps its builds on it" {
		t.Errorf("the disk is %+v", disk)
	}
	if card.Temperature != nil || card.Space != nil || card.Busy == nil || *card.Busy != 30 {
		t.Errorf("the card is %+v", card)
	}
	if drive.Name != "Drive" || *drive.Temperature != 41 {
		t.Errorf("the drive is %+v", drive)
	}
}

// A step that failed after it had printed something says both, in a reply and of a worker.
func TestFailedStepSaysBoth(t *testing.T) {
	for _, one := range []struct{ printed, why, want string }{
		{"FAIL one\n", "It ended with exit code 1.", "FAIL one\nIt ended with exit code 1."},
		{"", "There is no such page.", "There is no such page."},
		{"There is no such page.\n", "There is no such page.", "There is no such page.\n"},
		{"done\n", "", "done\n"},
	} {
		told := engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{State: engines.Broken, Output: one.printed, Why: one.why}}
		reply, worker := fromEngine(told), toWorkEvent(told)
		if a, b, c := reply.Activity.Output, toWebWorkEvent(worker).Activity.Output, toTerminalWorkEvent(worker).Output; a != one.want || b != one.want || c != one.want {
			t.Errorf("%q and %q: %q, %q, %q", one.printed, one.why, a, b, c)
		}
	}
}
