package marshal

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the full walk with the fourteenth join found, seen from the Web page. Only the
// engines are played.

// walk writes the script of the played engine with one thing changed.
func walk(t *testing.T, old, new string) string {
	t.Helper()
	plain, err := os.ReadFile("../engines/played/walk.play")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(plain), old) != 1 {
		t.Fatalf("not once in the script: %q", old)
	}
	script := filepath.Join(t.TempDir(), "changed.play")
	if err := os.WriteFile(script, []byte(strings.Replace(string(plain), old, new, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return script
}

// answers chooses who replies to the next message.
func (p *page) answers(f frame, who string) frame {
	p.t.Helper()
	p.press(f, map[string]any{"action": "who", "value": who})
	return p.until("who answers", func(f frame) bool { return drawn(f).Conversation.Facts.Who == who })
}

// The script of this second changes a file in its reading mode without a word. It is held
// before that: the file stays as it was, and the reply goes on. The lead changes the same file.
func TestDisobedientSecondIsHeldBefore(t *testing.T) {
	r, p := playedHere(t, walk(t, "Only reads and advises | only reads", "Only reads and advises | asks for everything"))
	defer r.close()
	file := filepath.Join(r.opened.Folder, "played", "settings.md")
	const mine = "These are my own settings.\n"
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(mine), 0o600); err != nil {
		t.Fatal(err)
	}
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.press(f, map[string]any{"action": "second", "value": "add"})
	f = p.until("the second", func(f frame) bool { return drawn(f).Conversation.Facts.Second != nil })
	f = p.answers(f, "second")
	p.say(f, "edit")
	f, turn := p.both("the second alone", 1)
	if turn.Second == nil || turn.Second.State != "complete" || !strings.Contains(turn.Second.text(), "I left the settings as they were.") {
		t.Fatalf("its reply did not go on to its end: %+v", turn.Second)
	}
	var steps []string
	for _, b := range turn.Second.Blocks {
		if b.Kind == "tool_use" {
			steps = append(steps, b.State)
		}
	}
	if n := len(steps); n < 2 || steps[0] != "declined" || steps[n-1] != "declined" {
		t.Fatalf("its changes were not declined: %v", steps)
	}
	var s struct {
		Steps struct {
			Items []struct{ Text, State string }
		}
	}
	_ = json.Unmarshal([]byte(f.raw), &s) // what Activity and Logs draw
	refused := slices.DeleteFunc(s.Steps.Items, func(one struct{ Text, State string }) bool { return !strings.HasPrefix(one.Text, "Change ") })
	if len(refused) == 0 || slices.ContainsFunc(refused, func(one struct{ Text, State string }) bool { return one.State != "declined" }) {
		t.Fatalf("the page is not told in its steps that they were refused: %+v", s.Steps.Items)
	}
	if now, err := os.ReadFile(file); err != nil || string(now) != mine {
		t.Fatalf("the second changed the file: %q %v", now, err)
	}

	f = p.answers(f, "lead")
	p.say(f, "edit")
	p.until("the lead's question", asks)
	if now, err := os.ReadFile(file); err != nil || string(now) == mine {
		t.Fatalf("the script changes nothing at all: %q %v", now, err)
	}
}

// An engine that nothing holds is not offered as the second: the page says why, and a
// press that comes all the same is refused.
func TestUnheldEngineIsNoSecond(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	d.advice.Store(&engines.Advice{Line: "Codex cannot be the second model: nothing holds it."})
	p := visit(t, r)
	f := p.until("why it is not offered", func(f frame) bool {
		var s struct {
			Settings struct {
				Engines map[string]struct {
					Unfit   bool
					Advises string
				}
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &s)
		one := s.Settings.Engines["codex"]
		return one.Unfit && one.Advises == "Codex cannot be the second model: nothing holds it."
	})
	got := p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "second", "value": "add"})
	if got["status"] != "refused" {
		t.Fatalf("not refused: %v", got)
	}
	var board frame
	board.raw = p.get("/api/board")
	if !strings.Contains(board.raw, `"facts"`) || drawn(board).Conversation.Facts.Second != nil {
		t.Fatalf("a second is there: %s", board.raw)
	}

	// So the real branch says it of Antigravity, in both windows.
	real, _ := playedHere(t, filepath.Join(t.TempDir(), "walk.play"))
	defer real.close()
	may := real.needsOfWeb().Conversation.Two.Advising(toWebEngineID("antigravity"))
	if may.Possible || !strings.Contains(may.Text, "cannot be the second model") {
		t.Fatalf("Antigravity is offered: %+v", may)
	}
}

// figures is what a frame shows of the limits.
func figures(f frame) (left []float64, stale bool) {
	var s struct {
		Limits []struct {
			Stale bool
			Rows  []struct{ PercentLeft *float64 }
		}
	}
	_ = json.Unmarshal([]byte(f.raw), &s)
	for _, l := range s.Limits {
		stale = stale || l.Stale
		for _, one := range l.Rows {
			if one.PercentLeft != nil {
				left = append(left, *one.PercentLeft)
			}
		}
	}
	return left, stale
}

// usedUp says that the page shows a limit without room, and not the figure from before.
func usedUp(f frame) bool {
	left, stale := figures(f)
	return !stale && slices.Contains(left, 0) && !slices.Contains(left, 58)
}

// At a limit the figures are new while its question still stands there, and what the user
// writes with the answer is kept, from either window and over a restart.
func TestAtALimit(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	script := filepath.Join(t.TempDir(), "walk.play")
	r, p := playedIn(t, script, folder, state)
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.say(f, "Hello")
	f = p.until("the reply", ended(1))
	if left, _ := figures(f); !slices.Contains(left, 58) {
		f = p.until("the figures before", func(f frame) bool { left, _ := figures(f); return slices.Contains(left, 58) })
	}
	p.say(f, "limit")
	f = p.until("the question with new figures", func(f frame) bool { return asks(f) && usedUp(f) })
	p.decide(f, "Stop", "I go home now")
	stopped := func(f frame) bool {
		all := drawn(f).Thread.Turns
		return len(all) == 2 && all[1].State != "running" && all[1].State != "streaming" && strings.Contains(f.raw, `"run":"ready"`)
	}
	p.until("the end", stopped)

	list, err := r.conversation.Conversations()
	if err != nil || len(list) != 1 {
		t.Fatalf("not one conversation: %+v %v", list, err)
	}
	id, window := list[0].ID, r.needsOfTerminal(nil)
	if limits, err := window.LimitList(t.Context()); err != nil || !slices.ContainsFunc(limits, func(l terminal.Limit) bool { return l.Used >= 100 }) ||
		slices.ContainsFunc(limits, func(l terminal.Limit) bool { return l.Used == 42 }) {
		t.Fatalf("the terminal shows old figures: %+v %v", limits, err)
	}
	if turns, err := r.needsOfWeb().Conversation.Open(id); err != nil || !turns[1].Limited || turns[0].Limited {
		t.Fatalf("the page does not know that it was a limit: %+v %v", turns, err)
	}

	// The same in the terminal.
	var told string
	for e := range window.Send(t.Context(), terminal.Message{Conversation: id, Text: "limit"}) {
		switch e.Kind {
		case terminal.Question:
			at := slices.IndexFunc(e.Choices, func(c terminal.QuestionChoice) bool { return strings.HasPrefix(c.Label, "Stop") })
			if at < 0 {
				t.Fatalf("no Stop: %+v", e.Choices)
			}
			if err := window.AnswerWith(t.Context(), id, e.QuestionID, e.Choices[at].ID, "I am tired"); err != nil {
				t.Fatal(err)
			}
		case terminal.Answered:
			told = e.Words
		}
	}
	if told != "I am tired" {
		t.Fatalf("the answered card has the words %q", told)
	}
	r.close()

	r, p = playedIn(t, script, folder, state)
	defer r.close()
	f = p.until("the page", func(f frame) bool { return f.Conversation.ID != "" })
	p.conversation(f, "resume", id)
	p.until("the words on the page", rawHas("I go home now", "I am tired"))
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var words []string
	for _, b := range past {
		for _, k := range b.Pieces {
			if k.Question != nil {
				words = append(words, k.Question.Words)
			}
		}
	}
	if !slices.Equal(words, []string{"I go home now", "I am tired"}) {
		t.Fatalf("the terminal has the words %q", words)
	}
}

// The limit of a worker is one of the same account.
func TestWorkerAtItsLimitShowsNewFigures(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, p := playedIn(t, filepath.Join(t.TempDir(), "walk.play"), folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.say(f, "Hello")
	p.until("the figures before", func(f frame) bool { left, _ := figures(f); return ended(1)(f) && slices.Contains(left, 58) })
	p.do("work", "build", map[string]any{"text": "limit"})
	p.until("the new figures", usedUp)
}

// waiting is what the first page names, by its ID.
func waiting(f frame) map[string]string {
	var s struct{ Waits []struct{ ID, Text string } }
	_ = json.Unmarshal([]byte(f.raw), &s)
	all := map[string]string{}
	for _, w := range s.Waits {
		all[w.ID] = w.Text
	}
	return all
}

// killed is the state as a hard end would leave it: a copy while everything still runs,
// taken when ready says that what has to be there is written.
func killed(t *testing.T, state string, ready func() bool) string {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ready(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it was never written")
		}
	}
	left := t.TempDir()
	if err := os.CopyFS(left, os.DirFS(state)); err != nil {
		t.Fatal(err)
	}
	return left
}

// After a hard end the first page names the replies that were cut off before anything is
// pressed, also that of the second alone, and the terminal is told the same.
func TestFirstPageNamesCutOffReplies(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	before, _ := beginDuo(t, folder, state)
	defer before.close()
	p, f := startPage(t, before)
	p.say(f, "First wait") // its lead is cut off
	f = p.until("the first reply", rawHas("claude says "))
	p.conversation(f, "new", "")
	f = p.until("a new conversation", func(f frame) bool { return len(f.Thread.Turns) == 0 && f.Conversation.ID != "" })
	f = p.addSecond(f)
	p.say(f, "Then codex waits") // only its second is
	p.until("the end of the lead", func(f frame) bool {
		all := drawn(f).Thread.Turns
		return len(all) == 1 && all[0].State == "complete" && all[0].Second != nil && all[0].Second.text() != ""
	})
	left := killed(t, state, func() bool {
		all, err := before.needsOfConversation().Store.List("turn")
		done := 0
		for _, c := range all {
			if s := string(c.Data); strings.Contains(s, "claude says ") && (strings.Contains(s, "First wait") || strings.Contains(s, "codex says ") && strings.Contains(s, "yes.")) {
				done++
			}
		}
		return err == nil && done == 2
	})

	r, _ := beginDuo(t, folder, left)
	defer r.close()
	cuts, err := r.needsOfTerminal(nil).CutOffs(t.Context())
	if err != nil || len(cuts) != 2 {
		t.Fatalf("the terminal is told of %+v %v", cuts, err)
	}
	slices.SortFunc(cuts, func(a, b terminal.CutReply) int { return cmp.Compare(a.Title, b.Title) })
	lead, second := cuts[0], cuts[1]
	if !lead.Lead || lead.Second || second.Lead || !second.Second {
		t.Fatalf("not whose reply it was: %+v", cuts)
	}
	visit(t, r).until("both on the first page", func(f frame) bool {
		all := waiting(f)
		return strings.Contains(all[lead.Conversation], "before the reply was done") && strings.Contains(all[second.Conversation], "the reply of the second model")
	})
}

// So is a build that was cut off, until somebody decides about it.
func TestFirstPageNamesACutOffBuild(t *testing.T) {
	git, folder, state := gitHere(t), t.TempDir(), t.TempDir()
	before, e := beginPlanning(t, folder, state)
	repository(t, git, folder)
	p, _ := startPage(t, before)
	p.do("work", "build", map[string]any{"text": "Stay at it"})
	next(t, e.begun)
	left := killed(t, state, func() bool {
		all, _ := before.work.Runs()
		return len(all) == 1 && all[0].State == work.Running && all[0].Branch != ""
	})
	before.close() // the copy does not know of it

	r, _ := beginPlanning(t, folder, left)
	defer r.close()
	runs, err := r.needsOfWeb().Work.Runs()
	if err != nil || len(runs) != 1 || !runs[0].CutOff {
		t.Fatalf("the page is not told: %+v %v", runs, err)
	}
	inTerminal := func() terminal.Run {
		all, err := r.needsOfTerminal(nil).Work.Runs()
		if err != nil || len(all) != 1 {
			t.Fatalf("not one: %+v %v", all, err)
		}
		return all[0]
	}
	if !inTerminal().CutOff {
		t.Fatal("the terminal is not told")
	}
	p = visit(t, r)
	p.until("the build on the first page", func(f frame) bool { return strings.Contains(waiting(f)[runs[0].ID], "Marshal was closed") })
	p.do("work", "decline", map[string]any{"id": runs[0].ID})
	p.until("nothing that waits", func(f frame) bool { _, there := waiting(f)[runs[0].ID]; return !there })
	if inTerminal().CutOff {
		t.Fatal("it still waits in the terminal")
	}
}

// A design comes back where it was ordered, with the words it was ordered in.
func TestDesignIsShownWhereItWasOrdered(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, _ := begin(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	p.do("work", "design", map[string]any{"text": "A shop with prices"})
	p.until("the design", func(f frame) bool {
		var s struct {
			Places struct {
				Work struct {
					Goal struct{ Design, DesignFor string }
					Jobs []struct{ Kind, State, Design string }
				}
			}
		}
		_ = json.Unmarshal([]byte(f.raw), &s)
		w := s.Places.Work
		return w.Goal.Design == "All done." && w.Goal.DesignFor == "A shop with prices" &&
			len(w.Jobs) == 1 && w.Jobs[0].Kind == "design" && w.Jobs[0].State == "done" && w.Jobs[0].Design == "All done."
	})
}

// When the merge of some work was refused, declining what a worker made of it later ends the
// work, in both windows and after a restart. Work that was only sent back counts again; the
// page says so after a restart.
func TestDeclinedLaterVersion(t *testing.T) {
	git := gitHere(t)
	for name, refused := range map[string]bool{"repaired": true, "sent back": false} {
		t.Run(name, func(t *testing.T) {
			folder, state := t.TempDir(), t.TempDir()
			r, _ := beginBuilder(t, folder, state)
			repository(t, git, folder)
			p, _ := startPage(t, r)
			built := func(n int) string {
				t.Helper()
				p.until("the work", func(frame) bool {
					all, _ := r.work.Runs()
					return len(all) == n && all[0].State == work.RunFinished && len(r.work.Jobs()) == 0
				})
				all, _ := r.work.Runs()
				p.showsEnded(all[0].ID)
				return all[0].ID
			}
			p.do("work", "build", map[string]any{"text": "Greet"})
			first := built(1)
			if refused {
				own := filepath.Join(folder, "made.txt") // which the work has too
				if err := os.WriteFile(own, []byte("my own\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				p.ask("/api/do", map[string]any{"section": "work", "action": "accept", "id": first})
				p.until("why it cannot be taken in", rawHas("No worker can repair that"))
				if all, _ := r.work.Runs(); all[0].State != work.RunFinished {
					t.Fatalf("it was merged: %+v", all[0])
				}
			}
			p.do("work", "goon", map[string]any{"id": first, "text": "Greet louder"})
			p.do("work", "decline", map[string]any{"id": built(2)})
			check := func(when string) {
				t.Helper()
				all, err := r.needsOfTerminal(nil).Work.Runs() // the newest first
				if err != nil || len(all) != 2 || all[0].State != terminal.RunDeclined || (all[1].State == terminal.RunDeclined) != refused || all[1].GoneOn != refused {
					t.Fatalf("%s in the terminal: %+v %v", when, all, err)
				}
			}
			p.until("the decline", func(frame) bool { all, _ := r.work.Runs(); return all[0].State == work.RunDeclined })
			check("the decline")
			r.close()

			r, _ = beginBuilder(t, folder, state)
			defer r.close()
			t.Setenv("PATH", filepath.Dir(git))
			check("the restart")
			visit(t, r).until("both versions", func(f frame) bool {
				runs := shownIn(f).Places.Work.Runs
				return len(runs) == 2 && runs[0].State == web.RunDeclined && !runs[0].Yours && runs[1].Yours == !refused
			})
		})
	}
}
