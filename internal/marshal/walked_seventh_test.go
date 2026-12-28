package marshal

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
	"github.com/Zen1th53/marshal/internal/terminal"
	"github.com/Zen1th53/marshal/internal/web"
)

// What users met in the walk after those of walked_sixth_test.go. Only the engine is played.

func beginScripted(t *testing.T, folder, state string, lines map[string][]string) (*root, *scripted) {
	t.Helper()
	alone(t)
	s := &scripted{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, lines: lines}
	return beginWith(t, s, folder, state), s
}

// what each of the two says when a message is discussed and they agree. The lead writes no
// marker line, as no real one did.
func agreeing() map[string][]string {
	return map[string][]string{
		"codex":  {"Use cents.\n\nVERDICT: GUIDANCE", "Good.\n\nVERDICT: AGREE", "VERDICT: NOTHING TO ADD"},
		"claude": {"I agree with cents and will write it so.", "It costs 5 cents.", "You are welcome."},
	}
}

// discussed checks that the lead spoke with its adviser before it began.
func discussed(t *testing.T, s *scripted) {
	t.Helper()
	if s.sent("claude") != 2 || s.sent("codex") != 2 {
		t.Fatalf("%d messages to the lead and %d to the adviser", s.sent("claude"), s.sent("codex"))
	}
	if got := s.last("codex"); !strings.Contains(got, "I agree with cents and will write it so.") {
		t.Errorf("the adviser did not get the lead's answer:\n%s", got)
	}
}

// With one click at the message the lead answers its adviser before it begins, and the next
// message goes out as always.
func TestOneClickMakesThemDiscuss(t *testing.T) {
	r, s := beginScripted(t, t.TempDir(), t.TempDir(), agreeing())
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	f = p.answers(f, "discuss")
	p.say(f, "What does it cost?")
	f, turn := p.both("the end", 1)
	discussed(t, s)
	if !strings.Contains(turn.text(), "It costs 5 cents.") || drawn(f).Conversation.Facts.Who != "both" {
		t.Errorf("%+v, and the next one goes to %q", turn, drawn(f).Conversation.Facts.Who)
	}
	p.say(f, "Thanks")
	p.both("the next one", 2)
	if s.sent("claude") != 3 || strings.Contains(s.last("claude"), "Do not begin yet") {
		t.Errorf("%d messages to the lead, the last:\n%s", s.sent("claude"), s.last("claude"))
	}
}

// The same click for a message that waits behind a running reply.
func TestAWaitingMessageIsDiscussed(t *testing.T) {
	lines := agreeing()
	lines["codex"] = slices.Insert(lines["codex"], 0, "VERDICT: NOTHING TO ADD")
	lines["claude"] = slices.Insert(lines["claude"], 0, "Hello.")
	r, s := beginScripted(t, t.TempDir(), t.TempDir(), lines)
	defer r.close()
	begun, on := make(chan struct{}), make(chan struct{})
	s.before = func(engine string, n int) {
		if engine == "claude" && n == 1 {
			close(begun)
			<-on
		}
	}
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Hello")
	next(t, begun)
	f = p.answers(p.last, "discuss")
	p.say(f, "What does it cost?")
	p.until("the waiting message", func(f frame) bool { return strings.Contains(f.raw, "To be discussed with") })
	close(on)
	p.both("the discussion", 2)
	if s.sent("claude") != 3 || s.sent("codex") != 3 || !strings.Contains(s.last("codex"), "I agree with cents") {
		t.Fatalf("%d messages to the lead, %d to the adviser, the last:\n%s", s.sent("claude"), s.sent("codex"), s.last("codex"))
	}
}

func TestTheTerminalMakesThemDiscuss(t *testing.T) {
	r, s := beginScripted(t, t.TempDir(), t.TempDir(), agreeing())
	defer r.close()
	for range r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "What does it cost?", Engine: "claude", Second: terminal.Choice{EngineID: "codex"}, Discuss: true}) {
	}
	discussed(t, s)
}

// The first work of a planned tree goes out as its message was sent: to be discussed too.
func TestTheFirstWorkIsDiscussedToo(t *testing.T) {
	second := &conversation.Voice{Engine: "codex"}
	if m := messageOf("here", conversation.Turn{Text: "Build a shop", Second: second, Discuss: true}); !m.Discuss {
		t.Error("the click is lost")
	}
	if m := messageOf("here", conversation.Turn{Text: "Build a shop", Second: second}); m.Discuss {
		t.Error("nobody asked for a discussion")
	}
}

// lateAdviser is scripted whose adviser writes its second words only when it is let on.
type lateAdviser struct {
	*scripted
	begun, on chan struct{}
}

func (h *lateAdviser) Send(ctx context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	in := h.scripted.Send(ctx, to, m)
	if h.of(to).order.Engine != "codex" || h.sent("codex") != 2 {
		return in
	}
	out := make(chan engines.Event)
	go func() {
		defer close(out)
		close(h.begun)
		<-h.on
		for e := range in {
			out <- e
		}
	}()
	return out
}

// Something was forgotten while the adviser wrote its guidance, so Marshal kept the message back.
// Nobody fell silent then and nobody answered, live and after a restart, in both windows.
func TestAMessageKeptBackNamesNobodySilent(t *testing.T) {
	folder, state := t.TempDir(), t.TempDir()
	alone(t)
	s := &lateAdviser{&scripted{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, lines: map[string][]string{
		"codex": {"VERDICT: NOTHING TO ADD", "Use cents.\n\nVERDICT: GUIDANCE"}, "claude": {"I know it.", "Never said."}}}, make(chan struct{}), make(chan struct{})}
	r := beginWith(t, s, folder, state)
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "PELICAN9 opens the gate")
	f, _ = p.both("the first reply", 1)
	p.say(f, "What does it cost?")
	next(t, s.begun)
	visit(t, r).forgets(r, "Gate", "PELICAN9 opens the gate")
	close(s.on)
	_, turn := p.both("the end", 2)
	if s.sent("claude") != 1 {
		t.Fatalf("the lead got it: %s", s.last("claude"))
	}
	check := func(when string, r *root, turn shownTurn) {
		t.Helper()
		if all := turn.said() + turn.Second.said(); strings.Contains(all, "fell silent") || strings.Contains(all, "Send your message again") {
			t.Errorf("%s: the page says\n%s", when, all)
		}
		if !strings.Contains(turn.Advice, "possibly because you forgot a memory") || !turn.Limited {
			t.Errorf("%s: the page says only %q, or offers it as a fault to report", when, turn.Advice)
		}
		past, err := pastOf(t, r)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range past[len(past)-2:] {
			if one.Failure != "" && !one.Held {
				t.Errorf("%s: the terminal does not know that Marshal kept it back: %+v", when, one)
			}
		}
	}
	check("live", r, turn)
	r.close()
	r, _ = beginScripted(t, folder, state, nil)
	defer r.close()
	p, f = startPage(t, r)
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	_, turn = p.both("the kept one", 2)
	check("after a restart", r, turn)
}

// renamed is scripted whose adviser answers with another model than the one that was chosen.
type renamed struct{ *scripted }

func (n *renamed) Send(ctx context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	out, adviser := make(chan engines.Event, 9), n.of(to).order.Engine == "codex"
	for e := range n.scripted.Send(ctx, to, m) {
		if e.Kind == engines.KindFinished && adviser {
			e.Finished.Model = "Another Large"
		}
		out <- e
	}
	close(out)
	return out
}

// The adviser is named as the model that really answered, the same in both windows and after a
// restart. The terminal said Haiku where the page said Sonnet.
func TestBothWindowsNameTheAdviserAlike(t *testing.T) {
	alone(t)
	folder, state := t.TempDir(), t.TempDir()
	n := &renamed{&scripted{duo: &duo{playedEngine: &playedEngine{Head: engines.New()}}, lines: agreeing()}}
	r := beginWith(t, n, folder, state)
	in := r.needsOfTerminal(nil).Send(t.Context(), terminal.Message{Text: "What does it cost?", Engine: "claude", Second: terminal.Choice{EngineID: "codex"}, Discuss: true})
	rounds := 0
	for e := range in {
		if e.Kind == terminal.Exchanged && e.Second && e.Facts.Model != "" {
			if rounds++; e.Facts.Model != "Another Large" {
				t.Errorf("after a round the terminal names %q", e.Facts.Model)
			}
		}
	}
	if rounds == 0 {
		t.Error("the terminal hears of no model before the end")
	}
	r.close()
	r = beginWith(t, n, folder, state)
	defer r.close()
	past, err := pastOf(t, r)
	if err != nil || past[len(past)-1].Answered != "Another Large" {
		t.Errorf("kept in the terminal: %+v %v", past, err)
	}
	p, f := startPage(t, r)
	p.conversation(f, "resume", p.conversation(f, "sessions", "").Sessions[0].ID)
	if f, _ = p.both("the kept one", 1); !strings.Contains(f.raw, "Another Large") {
		t.Error("the page does not name it")
	}
}

// Nothing comes from a worker any more. Tasks says so and no longer that it writes, and one press
// sends it its work again.
func TestAStandingWorkerGetsItsWorkAgain(t *testing.T) {
	git, folder := gitHere(t), t.TempDir()
	r, e := beginBuilder(t, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	p, _ := startPage(t, r)
	p.do("work", "build", map[string]any{"text": "Stay at it"})
	next(t, e.begun)
	run := ""
	soonTrue(t, "a worker that stands still", func() bool {
		all, _ := r.needsOfWeb().Work.Runs()
		at := slices.IndexFunc(all, func(k web.Run) bool { return !k.Still.IsZero() })
		if at < 0 {
			return false
		}
		run = all[at].ID
		return time.Since(all[at].Still) >= 20*time.Second && strings.Contains(p.get("/api/board"), `"still"`)
	})
	needs := r.needsOfTerminal(nil).Work
	all, err := needs.Runs()
	if at := slices.IndexFunc(all, func(k terminal.Run) bool { return k.ID == run }); err != nil || at < 0 || !all[at].Still || needs.SendAgain == nil {
		t.Errorf("the terminal does not know that it stands still, or offers nothing: %+v %v", all, err)
	}
	p.do("work", "sendagain", map[string]any{"id": run})
	next(t, e.begun) // the engine has it a second time
	r.work.Stop(run)
}

// Both models put a clear order aside, in the words of the walk. The user is asked with one click,
// and then the lead does what was ordered.
func TestTheUserDecidesAboutAnOrderPutAside(t *testing.T) {
	r, s := beginScripted(t, t.TempDir(), t.TempDir(), map[string][]string{
		"codex": {"docs/accounting.md explicitly prohibits voucher discounts at any quantity.\n\nVERDICT: AGAINST THE ORDER",
			"The requested discount remains unresolved, and I stand by the accounting rule.\n\nVERDICT: ORDER NOT DONE", "VERDICT: AGREE"},
		"claude": {"I did not add the voucher discount.\nWhich do you want?", "Vouchers get 10 percent off now."}})
	defer r.close()
	p, f := startPage(t, r)
	f = p.addSecond(f)
	p.say(f, "Vouchers get 10 percent off from five pieces too.")
	f = p.until("the question", asks)
	if len(f.Decision.Choices) != 2 || !strings.Contains(f.raw, "Leave it as it is") {
		t.Fatalf("the choices are %+v", f.Decision.Choices)
	}
	p.decide(f, "Do what I ordered", "")
	_, turn := p.both("the end", 1)
	if !strings.Contains(turn.text(), "Vouchers get 10 percent off now.") || !strings.Contains(s.last("claude"), "do what they ordered") {
		t.Errorf("%+v\nthe lead was told:\n%s", turn, s.last("claude"))
	}
}

// Work in a new branch was declined, and the untouched folder stayed in the project. The folder and
// its line in the card above go too now, and both windows say so. The user's own files stay.
func TestDeclineTakesTheNewFolderAway(t *testing.T) {
	for _, window := range []string{"page", "terminal"} {
		t.Run(window, func(t *testing.T) {
			w := reportShop(t)
			w.playing("when: customers\n", "when: coupon\n"+writes("price/coupon/coupon.go", "package coupon\n\n// Off takes a coupon off.\nfunc Off(cents int) int { return cents - 500 }\n")+"  say: The coupon is there.\n\nwhen: customers\n")
			if asked, head := w.ordersIn("Grow the branch price/coupon: a Go function that takes the cents of a coupon off."); len(asked) != 1 || head != "price/coupon" {
				t.Fatalf("asked %q, begun in %q", asked, head)
			}
			k := w.run("the work", "coupon", finished)
			if !w.has("price/coupon/node.json") || !strings.Contains(w.read("price/node.json"), "coupon") {
				t.Fatal("no branch was grown")
			}
			const gone = "The folder price/coupon, which was new for this work, is gone from your branch main too"
			note := ""
			if window == "page" {
				said := w.p.ask("/api/do", map[string]any{"section": "work", "action": "decline", "id": k.ID, "decision": k.Decision})
				if said["status"] != "done" {
					t.Fatalf("not declined: %v", said)
				}
				of, _ := said["delivery"].(map[string]any)
				note, _ = of["note"].(string)
			} else {
				needs := w.r.needsOfTerminal(nil).Work
				d, err := needs.Decline(t.Context(), k.ID, versionIn(t, needs, k.ID))
				if err != nil {
					t.Fatal(err)
				}
				note = d.Note
			}
			if !strings.Contains(note, gone) {
				t.Errorf("it says %q", note)
			}
			if w.has("price/coupon/node.json") || strings.Contains(w.read("price/node.json"), "coupon") || !w.has("price/price.go") {
				t.Error("the folder or its line is still there, or more is gone")
			}
			if left := w.says("status", "--porcelain"); left != "" {
				t.Errorf("not committed: %s", left)
			}
		})
	}
}

// Words that may go to no other model are told so to both windows, which then offer no button.
func TestRefusedWordsAreKnownInBothWindows(t *testing.T) {
	x := conversation.Exchange{Number: 1, Kind: conversation.ExchangeDirect, Refused: true}
	page, glass := toWebExchange(x), toTerminalExchange(x)
	if !page.Refused || page.Kind != web.ExchangeDirect || !glass.Refused || glass.Kind != terminal.ExchangeDirect {
		t.Errorf("the page gets %+v, the terminal %+v", page, glass)
	}
}
