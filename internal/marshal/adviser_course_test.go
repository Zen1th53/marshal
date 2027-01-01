package marshal

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/web"
	"github.com/Zen1th53/marshal/internal/work"
)

// A discussion of the lead and its adviser through the joined program.

// Each exchange is one line in Logs, without what was said.
func TestADiscussionIsInTheJournal(t *testing.T) {
	alone(t)
	s := &scripted{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, lines: map[string][]string{
		"codex":  {"Round the sum once.\n\nVERDICT: GUIDANCE", "You are right.\n\nVERDICT: AGREE"},
		"claude": {"TO THE ADVISER:\nWhy only once?", "I leave it.", "Done."}}}
	r := beginWith(t, s, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Round every price")
	p.decide(p.until("the question", asks), "Go the adviser's way", "") // the lead did nothing
	p.both("the end", 1)
	lines := journalOf(t, r)
	from := 0
	for _, want := range []string{"The adviser's guidance (", "/1): it gave advice.", "The lead's part of the discussion (", "/2): it asked the adviser.",
		"The adviser's answer (", "/3): it answered.", "The lead's part of the discussion (", "/4): it went on."} {
		at := strings.Index(lines[from:], want)
		if at < 0 {
			t.Fatalf("no %q in its place in\n%s", want, lines)
		}
		from += at
	}
	if strings.Contains(lines, "only once") || strings.Contains(lines, "sum once") {
		t.Errorf("what was said is in the journal:\n%s", lines)
	}
}

// The lead objects first and works in its second round. The folder is still compared with how it
// was at the message, so the adviser is shown what a command changed there.
func TestAChangeInALaterRoundIsLookedAt(t *testing.T) {
	folder := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	alone(t)
	s := &scripted{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, lines: map[string][]string{
		"codex":  {"Use cents.\n\nVERDICT: GUIDANCE", "You are right.\n\nVERDICT: AGREE", "I read it.\n\nVERDICT: AGREE"},
		"claude": {"TO THE ADVISER:\nWhy cents?", "Done."}}}
	r := beginWith(t, s, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	s.before = func(engine string, n int) {
		if engine != "claude" || n != 2 {
			return
		}
		if err := os.WriteFile(filepath.Join(folder, "price.txt"), []byte("5 cents\n"), 0o600); err != nil {
			t.Error(err)
		}
	}
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Write the price")
	_, turn := p.both("the end", 1)
	if got := s.last("codex"); s.sent("codex") != 3 || !strings.Contains(got, "price.txt: added, +1 -0") {
		t.Fatalf("%d messages to the adviser, the last:\n%s", s.sent("codex"), got)
	}
	if all := turn.Second.text(); !strings.Contains(all, "I read it.") {
		t.Errorf("the look is not on the page: %q", all)
	}
}

// The lead repairs with a command, which tells no change of its own: the second look is told what
// the folder says.
func TestTheSecondLookComparesTheFolderToo(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, s := beginScripted(t, folder, t.TempDir(), map[string][]string{
		"codex":  {"One line.\n\nVERDICT: GUIDANCE", "Yes.\n\nVERDICT: ANSWERED", "The date is missing.\n\nVERDICT: OBJECT", "Now it is there.\n\nVERDICT: AGREE"},
		"claude": {"TO THE ADVISER:\nOnly one?", "It is there.", "The date is there now."}})
	defer r.close()
	repository(t, git, folder)
	s.before = func(engine string, n int) {
		text := map[int]string{2: "tea\n", 3: "2026 tea\n"}[n]
		if engine != "claude" || text == "" {
			return
		}
		if err := os.WriteFile(filepath.Join(folder, "tea.txt"), []byte(text), 0o600); err != nil {
			t.Error(err)
		}
	}
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Write a line about tea")
	p.both("the end", 1)
	if got := s.last("codex"); s.sent("codex") != 4 || !strings.Contains(got, "+ 2026 tea") || strings.Contains(got, "first look: nothing") {
		t.Fatalf("%d messages to the adviser, the last:\n%s", s.sent("codex"), got)
	}
}

// The adviser agrees with a lead that does nothing: the user is asked all the same.
func TestAnOrderThatNobodyDidIsAskedAbout(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, s := beginScripted(t, folder, t.TempDir(), map[string][]string{
		"codex":  {"The rule forbids it.\n\nVERDICT: GUIDANCE", "You are right to hold.\n\nVERDICT: AGREE", "VERDICT: AGREE"},
		"claude": {"TO THE ADVISER:\nI will not do it.", "Which do you want?", "Done."}})
	defer r.close()
	repository(t, git, folder)
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Vouchers get 10 percent off too.")
	f = p.until("the question", asks)
	if !strings.Contains(f.raw, "Marshal sees no change in the folder.") || strings.Contains(f.raw, "The adviser agrees.") {
		t.Errorf("%+v", f.Decision)
	}
	p.decide(f, "Do what I ordered", "")
	p.both("the end", 1)
	if got := s.last("claude"); !strings.Contains(got, "The user confirmed the original order. Carry it out in full.") {
		t.Errorf("the lead was told:\n%s", got)
	}
}

// What the lead gives to a worker is shown to the adviser, also when no file has changed.
func TestTheAdviserLooksAtTheOrders(t *testing.T) {
	alone(t)
	s := &scripted{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, lines: map[string][]string{
		"codex":  {"VERDICT: NOTHING TO ADD", "The order is right.\n\nVERDICT: AGREE", "VERDICT: NOTHING TO ADD"},
		"claude": {"A worker has it.", "You are welcome."}}}
	r := beginWith(t, s, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	s.before = func(engine string, n int) {
		if engine != "claude" || n != 1 {
			return
		}
		all, err := r.conversation.Conversations()
		if err != nil || len(all) != 1 {
			t.Errorf("%+v %v", all, err)
			return
		}
		body, _ := json.Marshal(work.Run{ID: "1", Conversation: all[0].ID, Task: work.Task{Title: "Test it", Do: "Write a test"}, State: work.RunAccepted, Started: time.Now()})
		if err := r.opened.Put(project.Record{Kind: "work-run", Key: "1", Bytes: body, Time: time.Now()}); err != nil {
			t.Error(err)
		}
	}
	p.say(f, "Have it tested")
	f, _ = p.both("the end", 1)
	if got := s.last("codex"); s.sent("codex") != 2 || !strings.Contains(got, "Test it: Write a test") {
		t.Fatalf("%d messages to the adviser, the last:\n%s", s.sent("codex"), got)
	}
	p.say(f, "Thanks")
	p.both("a plain message", 2)
	if s.sent("codex") != 3 {
		t.Fatalf("it looked at the order of another message:\n%s", s.last("codex"))
	}
}

// A change of the first plan goes to the lead alone, though it was sent with the adviser: the
// adviser is not asked, one line says so, and both windows see the reply end.
func TestAPlanIsChangedWithoutTheAdviser(t *testing.T) {
	w := plant(t, nil)
	const large = "model: large | Played Large | Plays every part"
	w.nextPlay(large, large+"\nmodel: middle | Played Middle | Advises")
	w.restart()
	w.say("Something nice for my neighbours")
	f := w.p.until("the reply", ended(1))
	w.click(w.tree("the click for a plan", func(s web.TreeState) bool { return s.CanPlan }), "plan", w.lastSaid("Something nice for my neighbours"))
	s := w.tree("the plan", waitsForClick)
	w.p.press(f, map[string]any{"action": "second", "value": "add"})
	w.p.until("the second", func(f frame) bool { return drawn(f).Conversation.Facts.Second != nil })
	w.click(s, "change", nil)
	w.say("Without a cellar")
	f, turn := w.p.both("the changed plan", 2)
	if w.planned() != 2 || turn.State != "complete" {
		t.Fatalf("planned %d times: %+v", w.planned(), turn)
	}
	if strings.Contains(w.heard.message("Without a cellar"), "You are the adviser") {
		t.Error("the adviser was asked")
	}
	if !strings.Contains(f.raw, "The adviser is not asked for this plan.") {
		t.Errorf("nobody says so: %+v", turn)
	}
	past, err := pastOf(t, w.r)
	if err != nil || len(past) == 0 || past[len(past)-1].BySecond {
		t.Errorf("in the terminal: %+v %v", past, err)
	}
	all, _ := w.r.conversation.Conversations()
	if c, _ := w.r.conversation.Open(all[0].ID); c.Turns[1].SecondReply != nil || c.Turns[1].Who != conversation.SeatLead {
		t.Errorf("saved as %+v", c.Turns[1])
	}
}
