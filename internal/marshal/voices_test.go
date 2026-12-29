package marshal

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// Two models in one conversation, seen from the Web page and the terminal, and what the
// second may do. Most tests play two engines, each session by itself.

type duo struct {
	*playedEngine
	mu     sync.Mutex
	all    []*duoSession
	told   []heardBy
	gone   string                         // an engine that is not on this computer after all
	advice atomic.Pointer[engines.Advice] // what is told of Codex before it advises
}

type duoSession struct {
	key     engines.Session
	order   engines.Order
	id      string
	mode    string // needs duo.mu
	answers chan string
	stop    chan struct{} // one for each Cancel
}

// heardBy is a message as an engine got it.
type heardBy struct {
	*duoSession
	mode, text string
}

func (d *duo) Engines() []engines.Engine {
	all := d.playedEngine.Engines()
	for i := range all {
		all[i].Found, all[i].SignIn, all[i].Modes = true, engines.SignedIn, duoModes("")
		all[i].Advice = engines.Advice{Can: true}
		if a := d.advice.Load(); a != nil && all[i].Name == "codex" {
			all[i].Advice = *a
		}
	}
	return all
}

func duoModes(now string) engines.Modes {
	return engines.Modes{Usual: "asks", Now: now, Told: true, List: []engines.Mode{
		{ID: "asks", Name: "Asks", About: "Asks before each change"}, {ID: "edits", Name: "Edits", About: "Edits files"}, {ID: "look", Name: "Read only", About: "Only reads"}}}
}

func (d *duo) ModelsOf(ctx context.Context, engine, account string) (engines.Models, *engines.Failure) {
	if engine == "codex" {
		return engines.Models{Usual: "gpt", List: []engines.Model{{ID: "gpt", Name: "GPT"}, {ID: "mini", Name: "Mini"}}}, nil
	}
	return d.playedEngine.ModelsOf(ctx, engine, account)
}

func (d *duo) OpenTelling(_ context.Context, o engines.Order, _ func(string)) (engines.Session, *engines.Failure) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if o.Engine == d.gone {
		return "", &engines.Failure{Text: "Codex is not installed on this computer.", Missing: true}
	}
	s := &duoSession{key: engines.Session(string(rune('a' + len(d.all)))), order: o, id: o.Resume, mode: cmp.Or(o.Mode, "asks"), answers: make(chan string, 1), stop: make(chan struct{}, 9)}
	if s.id == "" {
		s.id = o.Engine + "-" + string(rune('a'+len(d.all)))
	}
	d.all = append(d.all, s)
	return s.key, nil
}

func (d *duo) of(key engines.Session) *duoSession {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.all[slices.IndexFunc(d.all, func(s *duoSession) bool { return s.key == key })]
}

func (d *duo) Modes(s engines.Session) engines.Modes {
	one := d.of(s)
	d.mu.Lock()
	defer d.mu.Unlock()
	return duoModes(one.mode)
}

func (d *duo) SetMode(_ context.Context, s engines.Session, mode string) (engines.Modes, *engines.Failure) {
	one := d.of(s)
	d.mu.Lock()
	one.mode = mode
	d.mu.Unlock()
	return d.Modes(s), nil
}

func (d *duo) EngineID(s engines.Session) string { return d.of(s).id }

func (d *duo) Cancel(s engines.Session) { d.of(s).stop <- struct{}{} }

// Answer takes only the question of its own session, as the real branch does: there each
// question has a name of its own.
func (d *duo) Answer(s engines.Session, question, choice string) *engines.Failure {
	if question != "q-"+d.of(s).order.Engine {
		return &engines.Failure{Text: "This question is no longer open."}
	}
	d.of(s).answers <- choice
	return nil
}

func (d *duo) Functions(engines.Session) []engines.Function { return nil }

// Send answers "<engine> says yes.", and does what the end of the message names: "wait"
// goes on until it is stopped, "may I" asks first, and "codex fails", "codex waits" and
// "codex may not", a step that needs a yes, are only for that one.
func (d *duo) Send(_ context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	s := d.of(to)
	d.mu.Lock()
	d.told = append(d.told, heardBy{s, s.mode, m.Text})
	d.mu.Unlock()
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		titles := map[string]string{"codex": "Codex", "claude": "Claude Code"}
		failed := func(f engines.Failed) {
			f.Engine = titles[s.order.Engine]
			out <- engines.Event{Kind: engines.KindFailed, Failed: f}
		}
		out <- engines.Event{Kind: engines.KindText, Text: s.order.Engine + " says "}
		switch {
		case strings.HasSuffix(m.Text, "wait"), strings.HasSuffix(m.Text, s.order.Engine+" waits"):
			<-s.stop
			failed(engines.Failed{Text: "Stopped.", Stopped: true})
			return
		case strings.HasSuffix(m.Text, s.order.Engine+" fails"):
			failed(engines.Failed{Text: "The connection was lost."})
			return
		case strings.HasSuffix(m.Text, "may I"):
			out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "q-" + s.order.Engine, Text: "Change it, " + s.order.Engine + "?",
				Choices: []engines.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
			out <- engines.Event{Kind: engines.KindText, Text: "after " + <-s.answers + " "}
		case strings.HasSuffix(m.Text, s.order.Engine+" may not"):
			step := engines.Activity{ID: "1", Title: "Change notes.txt", State: engines.Started}
			out <- engines.Event{Kind: engines.KindActivity, Activity: step}
			out <- engines.Event{Kind: engines.KindQuestion, Question: engines.Question{ID: "q-" + s.order.Engine, Text: "Change it?",
				Choices: []engines.Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}
			if <-s.answers == "n" {
				step.State = engines.Broken
			}
			out <- engines.Event{Kind: engines.KindActivity, Activity: step}
		case strings.HasSuffix(m.Text, "change it"):
			out <- engines.Event{Kind: engines.KindActivity, Activity: engines.Activity{ID: "1", Title: "Change notes.txt", State: engines.Done, Change: "- old line\n+ new line"}}
		}
		out <- engines.Event{Kind: engines.KindText, Text: "yes."}
		out <- engines.Event{Kind: engines.KindFinished, Finished: engines.Finished{Engine: titles[s.order.Engine], TokensIn: 7, TokensOut: 3}}
	}()
	return out
}

// last is the last message that an engine got.
func (d *duo) last(t *testing.T, engine string) heardBy {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, h := range slices.Backward(d.told) {
		if h.order.Engine == engine {
			return h
		}
	}
	t.Fatalf("%s got nothing", engine)
	return heardBy{}
}

// sessions are those that an engine has opened.
func (d *duo) sessions(engine string) (all []*duoSession) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.all {
		if s.order.Engine == engine {
			all = append(all, s)
		}
	}
	return all
}

func (d *duo) count(engine string) (n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, h := range d.told {
		if h.order.Engine == engine {
			n++
		}
	}
	return n
}

func beginDuo(t *testing.T, folder, state string) (*root, *duo) {
	t.Helper()
	alone(t)
	d := &duo{playedEngine: &playedEngine{Head: engines.New()}}
	return beginWith(t, d, folder, state), d
}

// spoke is what a frame shows of the replies.
type spoke struct {
	Conversation struct {
		Facts struct {
			Who, Leads string
			Model      struct{ Current string }
			Adds       *struct{ Says string }
			Second     *struct {
				Provider string
				Model    struct{ Current string }
			}
		}
	}
	Thread struct{ Turns []shownTurn }
}

type shownTurn struct {
	ID, State string
	Absent    bool
	Limited   bool // not offered as a fault to report
	Advice    string
	Alone     *struct{ Who string }
	Blocks    []shownBlock
	Second    *shownTurn
}

type shownBlock struct{ ID, Kind, State, Text string }

func (s shownTurn) text() (all string) {
	for _, b := range s.Blocks {
		if b.Kind == "text" {
			all += b.Text
		}
	}
	return all
}

// said is all that a reply shows, also the lines of Marshal.
func (s shownTurn) said() (all string) {
	for _, b := range s.Blocks {
		all += b.Text + "\n"
	}
	return all
}

func drawn(f frame) (s spoke) {
	_ = json.Unmarshal([]byte(f.raw), &s)
	return s
}

// press is one press on the page about its models.
func (p *page) press(f frame, more map[string]any) {
	p.t.Helper()
	more["conversation"] = f.Conversation.ID
	p.post("/api/conversation/provider", more)
}

// both waits for the end of the last of so many turns.
func (p *page) both(what string, turns int) (frame, shownTurn) {
	p.t.Helper()
	over := func(s *shownTurn) bool { return s == nil || s.State != "running" && s.State != "streaming" }
	f := p.until(what, func(f frame) bool {
		all := drawn(f).Thread.Turns
		return len(all) == turns && over(&all[turns-1]) && over(all[turns-1].Second) && strings.Contains(f.raw, `"run":"ready"`)
	})
	return f, drawn(f).Thread.Turns[turns-1]
}

func (p *page) addSecond(f frame) frame {
	p.t.Helper()
	p.press(f, map[string]any{"action": "second", "value": "add"})
	return p.until("the second model", func(f frame) bool {
		s := drawn(f).Conversation.Facts.Second
		return s != nil && s.Provider == "codex" && s.Model.Current == "gpt"
	})
}

// The adviser speaks first and the lead has its words when it begins. Each has its own column, role
// and tools, and the user says who gets a message.
func TestTwoModelsAnswer(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Look at it")
	f, turn := p.both("both replies", 1)
	if turn.text() != "claude says yes." || turn.Second == nil || turn.Second.text() != "codex says yes." {
		t.Fatalf("not both, each under its name: %+v", turn)
	}
	d.mu.Lock()
	var order []string
	for _, h := range d.told {
		order = append(order, h.order.Engine)
	}
	d.mu.Unlock()
	lead, second := d.last(t, "claude"), d.last(t, "codex")
	if !slices.Equal(order, []string{"codex", "claude"}) || !strings.Contains(lead.text, "codex says yes.") || !strings.HasSuffix(lead.text, "Look at it") || !strings.HasSuffix(second.text, "Look at it") {
		t.Fatalf("the lead was not advised before it began: asked %v, the lead got %q", order, lead.text)
	}
	if lead.mode != "asks" || second.mode != "look" {
		t.Fatalf("the lead works in %q, the second in %q", lead.mode, second.mode)
	}
	if o := second.order; !o.Advises || o.Mode != "look" || lead.order.Advises {
		t.Fatalf("the second was not opened to advise: %+v", o)
	}
	if !strings.Contains(lead.text, "memory_remember") || strings.Contains(second.text, "memory_remember") {
		t.Fatalf("not only the lead is told of the memory tools: %q", second.text)
	}
	names := func(o engines.Order) []string {
		return convert(o.Tools, func(s engines.ToolServer) string { return s.Name })
	}
	if got := names(second.order); !slices.Equal(got, []string{"marshal-memory", "marshal-lookup"}) {
		t.Fatalf("the second has the tools %v", got)
	}
	var out strings.Builder
	t.Setenv(stateVariable, r.place)
	if _, err := serveTools(second.order.Tools[0].Args, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`), &out); err != nil ||
		!strings.Contains(out.String(), "memory_recall") || strings.Contains(out.String(), "memory_remember") {
		t.Fatalf("the second can do more than look in the memory: %v %s", err, out.String())
	}
	if got := names(lead.order); len(got) != 3 {
		t.Fatalf("the lead has the tools %v", got)
	}

	// Only the lead, until the user chooses again.
	p.press(f, map[string]any{"action": "who", "value": "lead"})
	f = p.until("who answers", func(f frame) bool { return drawn(f).Conversation.Facts.Who == "lead" })
	p.say(f, "Only you")
	f, turn = p.both("the lead alone", 2)
	if turn.text() != "claude says yes." || turn.Second != nil || d.count("codex") != 1 || drawn(f).Conversation.Facts.Who != "lead" {
		t.Fatalf("not only the lead: %+v", turn)
	}
	p.press(f, map[string]any{"action": "who", "value": "both"})
	f = p.until("both again", func(f frame) bool { return drawn(f).Conversation.Facts.Who == "both" })

	// Both want to change something. The adviser is told no, and only the lead's question reaches the user.
	p.say(f, "may I")
	f = p.until("the question of the lead", func(f frame) bool { return f.Decision != nil })
	if all := drawn(f).Thread.Turns; len(all) != 3 || all[2].Second == nil || all[2].Second.text() != "codex says after n yes." {
		t.Fatalf("the second was not told no: %+v", all)
	}
	if strings.Contains(f.raw, "Change it, codex?") || !strings.Contains(f.raw, "Change it, claude?") {
		t.Fatal("not only the question of the lead is on the page")
	}
	p.decide(f, "Yes", "")
	f, turn = p.both("the lead after its question", 3)
	if turn.text() != "claude says after y yes." {
		t.Fatalf("the lead got another answer: %q", turn.text())
	}
	// The lead has heard this advice already, so there is nothing to act on.
	if got := p.ask("/api/conversation/provider", map[string]any{"conversation": f.Conversation.ID, "action": "act-on", "turn": turn.Second.ID}); got["status"] != "refused" {
		t.Fatalf("the lead is told the same advice again: %v", got)
	}

	// The second alone answers the user, and the lead acts on what it said.
	f = p.answers(f, "second")
	p.say(f, "Only the other")
	f, turn = p.both("the second alone", 4)
	if !turn.Absent || turn.Second == nil || turn.Second.text() != "codex says yes." || d.count("claude") != 3 {
		t.Fatalf("not only the second: %+v", turn)
	}
	p.press(f, map[string]any{"action": "act-on", "turn": turn.Second.ID})
	f, turn = p.both("the lead acts", 5)
	if turn.Second != nil || d.count("codex") != 3 || !strings.HasSuffix(d.last(t, "claude").text, "codex says yes.") {
		t.Fatalf("not the lead alone, or without the words: %q", d.last(t, "claude").text)
	}
	f = p.answers(f, "both")

	// They change places.
	p.press(f, map[string]any{"action": "swap"})
	f = p.until("the swap", func(f frame) bool { return f.Marshal.Provider == "codex" })
	p.say(f, "And now")
	f, turn = p.both("both after the swap", 6)
	if turn.text() != "codex says yes." || turn.Second == nil || turn.Second.text() != "claude says yes." {
		t.Fatalf("not changed: %+v", turn)
	}
	if lead, second := d.last(t, "codex"), d.last(t, "claude"); lead.mode != "asks" || second.mode != "look" || len(lead.order.Tools) != 3 || len(second.order.Tools) != 2 {
		t.Fatalf("the lead works in %q with %d tools, the second in %q with %d", lead.mode, len(lead.order.Tools), second.mode, len(second.order.Tools))
	}

	// Neither session is one that the user held with an engine itself.
	past, err := pastOf(t, r)
	if err != nil || len(past) != 15 { // six messages, and both, one, both, one, one, both replies
		t.Fatalf("%d entries in the terminal: %v", len(past), err)
	}
	asked, one, two := past[12], past[13], past[14]
	if asked.Choice.EngineID != "codex" || asked.Second.EngineID != "claude" || one.By.EngineID != "codex" || one.BySecond || two.By.EngineID != "claude" || !two.BySecond {
		t.Fatalf("not the same in the terminal: %+v %+v %+v", asked, one, two)
	}
}

// reallyOver waits until the last of so many turns is saved. The page shows its end a moment
// before, and what is sent in that moment waits, held when the turn failed.
func (r *root) reallyOver(t *testing.T, turns int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		all, _ := r.conversation.Conversations()
		if c, _ := r.conversation.Open(all[0].ID); len(c.Turns) == turns && c.Turns[turns-1].State != conversation.TurnRunning && !r.atWork() {
			return
		}
	}
	t.Fatal("the turn never ended")
}

// One falls silent or is stopped, and the other one goes on.
func TestOneOfTwoFallsSilent(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "codex fails")
	f, turn := p.both("a failure of one", 1)
	if turn.State != "complete" || turn.text() != "claude says yes." || turn.Second.State != "failed" || turn.Second.Alone == nil || turn.Second.Alone.Who != "lead" || !strings.Contains(turn.Second.said(), "The connection was lost. The adviser was not reached. The lead goes on without it.") {
		t.Fatalf("the lead did not go on, or nothing is offered: %+v %+v", turn, turn.Second)
	}
	p.say(f, "claude fails")
	f, turn = p.both("a failure of the lead", 2)
	if turn.State != "failed" || turn.Second.State != "complete" || turn.Alone == nil || turn.Alone.Who != "second" {
		t.Fatalf("the second did not go on, or nothing is offered: %+v %+v", turn, turn.Second)
	}

	r.reallyOver(t, 2)
	p.say(f, "wait")
	p.until("the adviser at work", func(f frame) bool {
		all := drawn(f).Thread.Turns
		return len(all) == 3 && all[2].Second != nil && all[2].Second.text() != "" && all[2].text() == ""
	})
	p.press(f, map[string]any{"action": "stop", "value": "second"})
	p.until("the lead goes on without it", func(f frame) bool {
		all := drawn(f).Thread.Turns
		return all[2].text() == "claude says " && all[2].State == "streaming"
	})
	p.press(f, map[string]any{"action": "stop", "value": "lead"})
	f, turn = p.both("the end of both", 3)
	if turn.State != "interrupted" || turn.Second.State != "interrupted" {
		t.Fatalf("not both were stopped: %+v %+v", turn, turn.Second)
	}

	// The second goes on alone.
	before := d.count("claude")
	p.press(f, map[string]any{"action": "alone", "value": "second"})
	f = p.until("one model", func(f frame) bool { return f.Marshal.Provider == "codex" && drawn(f).Conversation.Facts.Second == nil })
	p.say(f, "Go on")
	if _, turn = p.both("the reply of one", 4); turn.Second != nil || turn.text() != "codex says yes." || d.count("claude") != before || d.last(t, "codex").mode != "asks" {
		t.Fatalf("not one that works: %+v in %q", turn, d.last(t, "codex").mode)
	}
}

// Stop names the reply that the window showed. One that comes late, for one of two models or for
// both, leaves the next reply alone, in both windows.
func TestOldStopLeavesTheNextReplyAlone(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	window, page := r.needsOfTerminal(nil), r.needsOfWeb().Conversation
	var id string
	at := func(turns int) conversation.Turn {
		p.until("the adviser at work", func(f frame) bool {
			all := drawn(f).Thread.Turns
			return len(all) == turns && all[turns-1].Second != nil && all[turns-1].Second.text() != ""
		})
		all, err := r.conversation.Conversations()
		if err != nil || len(all) != 1 {
			t.Fatalf("%+v %v", all, err)
		}
		id = all[0].ID
		c, err := r.conversation.Open(id)
		if err != nil || len(c.Turns) != turns {
			t.Fatalf("%+v %v", c.Turns, err)
		}
		return c.Turns[turns-1]
	}
	p.say(f, "wait")
	first := at(1)
	if err := window.Two.Stop(t.Context(), id, first.ID, true); err != nil {
		t.Fatal(err)
	}
	leads := func(turns int) {
		p.until("the lead at work", func(f frame) bool {
			all := drawn(f).Thread.Turns
			return len(all) == turns && all[turns-1].text() == "claude says " && all[turns-1].State == "streaming"
		})
	}
	leads(1)
	if err := window.StopReply(t.Context(), id, first.ID); err != nil {
		t.Fatal(err)
	}
	f, _ = p.both("the end of both", 1)
	r.reallyOver(t, 1)
	p.say(f, "wait")
	second := at(2)
	for what, err := range map[string]error{
		"the whole reply in the terminal": window.StopReply(t.Context(), id, first.ID),
		"the lead in the terminal":        window.Two.Stop(t.Context(), id, first.ID, false),
		"the second in the terminal":      window.Two.Stop(t.Context(), id, first.ID, true),
		"the whole reply on the page":     page.StopTurn(id, first.ID),
		"the lead on the page":            page.Two.StopTurn(id, first.ID, web.OnlyLead),
		"the second on the page":          page.Two.StopTurn(id, first.ID, web.OnlySecond),
	} {
		if err == nil || err.Error() != "The reply has already ended." {
			t.Errorf("%s: %v", what, err)
		}
	}
	if c, _ := r.conversation.Open(id); c.Turns[1].State != conversation.TurnRunning || c.Turns[1].SecondReply == nil || c.Turns[1].SecondReply.State != conversation.TurnRunning {
		t.Fatalf("an old Stop met the next reply: %+v", c.Turns[1])
	}
	// The page's own button names the turn of now.
	p.press(p.last, map[string]any{"action": "stop", "value": "second"})
	leads(2)
	for what, err := range map[string]error{"in the terminal": window.Two.Stop(t.Context(), id, first.ID, false), "on the page": page.Two.StopTurn(id, first.ID, web.OnlyLead)} {
		if err == nil {
			t.Errorf("an old Stop of the lead counts while it works, %s", what)
		}
	}
	if c, _ := r.conversation.Open(id); c.Turns[1].State != conversation.TurnRunning {
		t.Fatalf("an old Stop met the lead: %+v", c.Turns[1])
	}
	if err := window.StopReply(t.Context(), id, second.ID); err != nil {
		t.Fatal(err)
	}
	p.both("the end", 2)
}

func TestTwoModelsOverARestart(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, d := beginDuo(t, folder, state)
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Look at it")
	p.both("both replies", 1)
	before := d.last(t, "codex").id
	r.close()

	r, d = beginDuo(t, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	f = p.until("the conversation", func(f frame) bool { return len(f.Thread.Turns) == 1 && drawn(f).Conversation.Facts.Second != nil })
	if turn := drawn(f).Thread.Turns[0]; turn.text() != "claude says yes." || turn.Second == nil || turn.Second.text() != "codex says yes." {
		t.Fatalf("not both replies: %+v", turn)
	}
	p.say(f, "Once more")
	if _, turn := p.both("both again", 2); turn.text() != "claude says yes." || turn.Second == nil || turn.Second.text() != "codex says yes." {
		t.Fatalf("not both: %+v", turn)
	}
	if now := d.last(t, "codex"); now.order.Resume != before || now.mode != "look" {
		t.Fatalf("the second went on in %q as %q instead of %q", now.mode, now.order.Resume, before)
	}
}

// The terminal gets one stream in which each of the two ends for itself, also when the
// message cannot begin.
func TestTwoModelsInTheTerminal(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	window := r.needsOfTerminal(nil)
	lead, second := terminal.Choice{EngineID: "claude"}, terminal.Choice{EngineID: "codex"}
	send := func(id, text string) <-chan terminal.Event {
		return window.Send(t.Context(), terminal.Message{Conversation: id, Text: text, Engine: lead.EngineID, Second: second})
	}
	ends := func(in <-chan terminal.Event) (id string, first, other []terminal.EventKind) {
		for e := range in {
			id = cmp.Or(id, e.Conversation)
			if e.Kind == terminal.Finished || e.Kind == terminal.Failed {
				if e.Second {
					other = append(other, e.Kind)
				} else {
					first = append(first, e.Kind)
				}
			}
		}
		return id, first, other
	}
	id, first, other := ends(send("", "codex fails"))
	if !slices.Equal(first, []terminal.EventKind{terminal.Finished}) || !slices.Equal(other, []terminal.EventKind{terminal.Failed}) {
		t.Fatalf("the lead ended with %v, the second with %v", first, other)
	}

	running := send(id, "wait")
	next(t, running)
	followed, runs := window.Follow(t.Context(), id)
	if !runs {
		t.Fatal("nothing to follow")
	}
	_, first, other = ends(send(id, "Too early"))
	if want := []terminal.EventKind{terminal.Failed}; !slices.Equal(first, want) || !slices.Equal(other, want) {
		t.Fatalf("a message that could not begin: the lead %v, the second %v", first, other)
	}
	go func() {
		for range running {
		}
	}()
	// The adviser speaks and waits; without it the lead does.
	var spoke []bool
	for e := range followed {
		if e.Kind != terminal.TextPiece {
			continue
		}
		stop := window.Two.Stop(t.Context(), id, e.Turn, true)
		if spoke = append(spoke, e.Second); !e.Second {
			stop = window.StopReply(t.Context(), id, e.Turn)
		}
		if stop != nil {
			t.Fatal(stop)
		}
	}
	if !slices.Equal(spoke, []bool{true, false}) {
		t.Fatalf("the follower heard the adviser and the lead as %v", spoke)
	}
}

// What went wrong only at the end of both replies is told, and nothing is told twice.
func TestEndOfTwoReplies(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	told := r.told(t.Context())
	in := make(chan conversation.Event, 9)
	for _, e := range []conversation.Event{{Kind: conversation.VoiceStarted, Voice: conversation.SeatLead}, {Kind: conversation.VoiceStarted, Voice: conversation.SeatSecond},
		{Kind: conversation.VoiceEnded, Voice: conversation.SeatSecond, Text: "It broke."}, {Kind: conversation.VoiceEnded, Voice: conversation.SeatLead},
		{Kind: conversation.Failed, Text: "Not saved."}} {
		in <- e
	}
	close(in)
	var ends []conversation.EventKind
	for e := range r.eachEnd(t.Context(), in, true) {
		ends = append(ends, e.Kind)
	}
	if !slices.Equal(ends, []conversation.EventKind{conversation.Failed, conversation.Finished}) || next(t, told).text != "Not saved." {
		t.Fatalf("ended with %v", ends)
	}
}

// The second model of the played engine keeps to its reading mode: what it changes without
// asking is not written, and reads as declined in both windows. The same words to the lead
// write the file.
func TestSecondWritesNothing(t *testing.T) {
	r, p := playedHere(t, filepath.Join(t.TempDir(), "walk.play"))
	defer r.close()
	f := p.until("the played engine", func(f frame) bool { return f.Conversation.Facts.Model.Current == "large" })
	p.press(f, map[string]any{"action": "second", "value": "add"})
	f = p.until("the second", func(f frame) bool { return drawn(f).Conversation.Facts.Second != nil })
	written := filepath.Join(r.opened.Folder, "played", "settings.md")

	p.press(f, map[string]any{"action": "who", "value": "second"})
	f = p.until("who answers", func(f frame) bool { return drawn(f).Conversation.Facts.Who == "second" })
	p.say(f, "edit")
	f, turn := p.both("the second alone", 1)
	if turn.Second == nil || !turn.Absent || !strings.Contains(turn.Second.text(), "Now the real change") {
		t.Fatalf("the second did not come to its change: %+v", turn)
	}
	if !slices.ContainsFunc(turn.Second.Blocks, func(b shownBlock) bool { return b.Kind == "tool_use" && b.State == "declined" }) {
		t.Fatalf("no step was refused by the mode: %+v", turn.Second.Blocks)
	}
	past, err := pastOf(t, r)
	if err != nil || !slices.ContainsFunc(past, func(m terminal.Past) bool {
		return slices.ContainsFunc(m.Pieces, func(x terminal.PastPiece) bool {
			return x.Activity != nil && x.Activity.State == terminal.ActivityRefused
		})
	}) {
		t.Fatalf("not declined in the terminal: %+v %v", past, err)
	}
	if _, err := os.Stat(written); !os.IsNotExist(err) {
		t.Fatalf("the second wrote into the project: %v", err)
	}

	p.press(f, map[string]any{"action": "who", "value": "lead"})
	f = p.until("who answers", func(f frame) bool { return drawn(f).Conversation.Facts.Who == "lead" })
	p.say(f, "edit")
	p.until("the lead's question", asks)
	if _, err := os.Stat(written); err != nil {
		t.Fatalf("the script writes nothing at all: %v", err)
	}
}

// An engine that is not sure is no second, and both windows say why.
func TestSecondIsToldBefore(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	d.advice.Store(&engines.Advice{Line: "It can write."})
	says := func(want string) func(frame) bool {
		return func(f frame) bool {
			adds := drawn(f).Conversation.Facts.Adds
			return adds != nil && adds.Says == want
		}
	}
	inTerminal := func() terminal.Engine {
		all, _, err := r.needsOfTerminal(nil).Engines(t.Context())
		at := slices.IndexFunc(all, func(e terminal.Engine) bool { return e.ID == "codex" })
		if err != nil || at < 0 {
			t.Fatalf("no Codex: %+v %v", all, err)
		}
		return all[at]
	}
	if e := inTerminal(); e.AsSecond != "It can write." || !e.NotSecond {
		t.Fatalf("the terminal says %q, %v", e.AsSecond, e.NotSecond)
	}
	if may := r.needsOfWeb().Conversation.Two.Advising("codex"); may.Possible || may.Text == "" {
		t.Fatalf("the page offers it: %+v", may)
	}
	d.advice.Store(&engines.Advice{Can: true})
	p := visit(t, r)
	p.until("no sentence", says(""))
	if e := inTerminal(); e.AsSecond != "" || e.NotSecond {
		t.Fatalf("the terminal says %q, %v", e.AsSecond, e.NotSecond)
	}
	d.advice.Store(&engines.Advice{Line: "It cannot only read."})
	if e := inTerminal(); e.AsSecond == "" || !e.NotSecond {
		t.Fatalf("the terminal offers it: %q, %v", e.AsSecond, e.NotSecond)
	}
}

// pastOf is the only conversation as the terminal opens it, once its last reply is saved. Of two
// models each tells its end before the turn is saved, so the page can show it a moment earlier. A
// window that opens the conversation in that moment follows the reply to its end.
func pastOf(t *testing.T, r *root) (past []terminal.Past, err error) {
	t.Helper()
	c, _ := r.conversation.Conversations()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		past, err = r.needsOfTerminal(nil).OpenConversation(t.Context(), c[0].ID)
		if err != nil || len(past) > 0 && !past[len(past)-1].Running {
			break
		}
	}
	return past, err
}

// A step that Marshal refused is declined and not failed, in both windows.
func TestRefusedStepIsDeclined(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "codex may not")
	_, turn := p.both("both replies", 1)
	if turn.Second == nil || !slices.ContainsFunc(turn.Second.Blocks, func(b shownBlock) bool { return b.Kind == "tool_use" && b.State == "declined" }) {
		t.Fatalf("not declined on the page: %+v", turn.Second)
	}
	past, err := pastOf(t, r)
	if err != nil || len(past) != 3 || !slices.ContainsFunc(past[2].Pieces, func(x terminal.PastPiece) bool {
		return x.Activity != nil && x.Activity.State == terminal.ActivityRefused
	}) {
		t.Fatalf("not declined in the terminal: %+v %v", past, err)
	}
}

// cutSecond makes of the last turn that a conversation has kept what Marshal 1.1.1 left when it was
// killed while only its second was still writing: both had been asked at once.
func cutSecond(t *testing.T, r *root, id string) {
	t.Helper()
	store := r.needsOfConversation().Store
	c, err := r.conversation.Open(id)
	if err != nil || len(c.Turns) == 0 {
		t.Fatal(c, err)
	}
	all, err := store.List("turn")
	if err != nil {
		t.Fatal(err)
	}
	for _, kept := range all {
		var turn map[string]any
		if json.Unmarshal(kept.Data, &turn) != nil || turn["id"] != c.Turns[len(c.Turns)-1].ID {
			continue
		}
		plain := func(of map[string]any) {
			parts, _ := of["reply"].([]any)
			of["reply"] = slices.DeleteFunc(parts, func(p any) bool { return p.(map[string]any)["exchange"] != nil })
		}
		second, _ := turn["secondReply"].(map[string]any)
		if second == nil {
			t.Fatalf("no second in %s", kept.Data)
		}
		plain(turn)
		plain(second)
		second["state"], second["cutOff"], second["endedByMarshal"] = conversation.TurnStopped, true, true
		if kept.Data, err = json.Marshal(turn); err != nil {
			t.Fatal(err)
		}
		if err := store.Save(kept); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("the turn is not kept")
}

// A conversation of Marshal 1.1.1, in which only the second was cut off: its message can be sent
// again, and only to it.
func TestOnlyTheSecondIsAskedAgain(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	r, _ := beginDuo(t, folder, state)
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Look at it")
	p.both("both replies", 1)
	r.reallyOver(t, 1)
	all, _ := r.conversation.Conversations()
	cutSecond(t, r, all[0].ID)
	r.close()

	r, d := beginDuo(t, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	f = p.until("the offer", rawHas(`"onlySecond":true`))
	past, err := r.needsOfTerminal(nil).OpenConversation(t.Context(), all[0].ID)
	if err != nil || len(past) != 3 || past[1].CutOff || !past[2].CutOff {
		t.Fatalf("not only the second is cut off in the terminal: %+v %v", past, err)
	}
	p.post("/api/conversation", map[string]any{"conversation": f.Conversation.ID, "action": "send-again", "message": past[0].Turn, "request": "again"})
	soonTrue(t, "the second at work", func() bool { return d.count("codex") == 1 })
	r.reallyOver(t, 2)
	if n := d.count("claude"); n != 0 {
		t.Fatalf("the lead was asked %d times", n)
	}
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
