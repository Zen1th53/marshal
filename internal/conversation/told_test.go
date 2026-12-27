package conversation

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func last(t *testing.T, h *Head, id string) Turn {
	t.Helper()
	c, err := h.Open(id)
	must(t, err)
	return c.Turns[len(c.Turns)-1]
}

func TestKnownForGetsConversationAndEngine(t *testing.T) {
	s := newStage()
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(),
		KnownFor: func(conversation, engine string) string { return "known for " + conversation + " and " + engine },
	})
	id := ""
	for n, engine := range []string{"a", "b"} {
		events := h.Take(context.Background(), Message{Conversation: id, Text: "Go", Engine: engine})
		s.ends <- Event{Kind: Finished}
		id = rest(t, events)[0].Conversation
		if !strings.Contains(s.full[n], "known for "+id+" and "+engine) {
			t.Fatalf("the engine was told: %s", s.full[n])
		}
	}
}

func TestNameOfThePointedPartStays(t *testing.T) {
	store, s := memoryStore(), newStage()
	h := connected(Needs{Engine: s.Engine, Store: store})
	events := h.Take(context.Background(), Message{Text: "Why?", Engine: "a", About: "the code of shop", AboutName: "Shop"})
	first, _ := next(t, events)
	id := first.Conversation
	eventually(t, "the engine has it", func() bool { return len(s.received()) == 1 })
	_, err := h.Queue(Message{Conversation: id, Text: "And here?", About: "the code of cart", AboutName: "Cart"})
	must(t, err)
	h.StopTurn(id, first.Turn) // it is held now
	rest(t, events)
	h.Close()

	h = connected(Needs{Engine: s.Engine, Store: store}) // Marshal is started again
	w, err := h.Waiting(id)
	must(t, err)
	if got := last(t, h, id); got.AboutName != "Shop" || len(w) != 1 || w[0].AboutName != "Cart" {
		t.Fatalf("after a restart: %+v, waiting %+v", got, w)
	}
	must(t, h.GoOn(id))
	s.ends <- Event{Kind: Finished}
	eventually(t, "the waiting one is sent", func() bool { return last(t, h, id).State == TurnFinished })
	if got := last(t, h, id); got.AboutName != "Cart" || strings.Contains(s.full[1], "Cart") {
		t.Fatalf("sent: %+v, the engine was told %s", got, s.full[1])
	}
}

func TestModeThatMovesBetweenRepliesIsToldAndStays(t *testing.T) {
	var set, opened []string
	s := newStage()
	s.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c.PermissionMode)
		return "s", nil
	}
	s.SetMode = func(_ context.Context, _ Session, mode string) error { set = append(set, mode); return nil }
	store, full := memoryStore(), false
	save := store.Save
	store.Save = func(r Record) error {
		if full {
			return errors.New("no room")
		}
		return save(r)
	}
	needs := Needs{Engine: s.Engine, Store: store}
	h := connected(needs)
	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", PermissionMode: "default"})
	first, _ := next(t, events)
	id := first.Conversation
	if h.ModeMoved(id, "plan") {
		t.Fatal("it was taken while a reply runs")
	}
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	free(t, h, id)

	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	news := h.Watch(ctx)
	full = true
	if h.ModeMoved(id, "plan") {
		t.Fatal("it was taken and not saved")
	}
	full = false
	events = h.Take(context.Background(), Message{Conversation: id, Text: "still"})
	s.ends <- Event{Kind: Finished}
	still := rest(t, events)[0].Turn
	free(t, h, id)
	if len(set) != 0 || last(t, h, id).PermissionMode != "default" {
		t.Fatalf("after a move that was not saved: set %q", set)
	}
	for range 2 { // started and ended
		<-news
	}
	if !h.ModeMoved(id, "plan") || h.ModeMoved("unknown", "plan") {
		t.Fatal("taken wrongly")
	}
	if n := <-news; n.Kind != NewsMode || n.Conversation != id || n.Turn != still || n.PermissionMode != "plan" {
		t.Fatalf("news: %+v", n)
	}
	if got := last(t, h, id); got.PermissionMode != "plan" || got.State != TurnFinished {
		t.Fatalf("saved: %+v", got)
	}
	events = h.Take(context.Background(), Message{Conversation: id, Text: "two"})
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	if len(set) != 0 || last(t, h, id).PermissionMode != "plan" {
		t.Fatalf("the next message set %q and has %q", set, last(t, h, id).PermissionMode)
	}

	h.Close()
	h = connected(needs) // Marshal is started again
	if h.ModeMoved(id, "default") {
		t.Fatal("taken without a session")
	}
	events = h.Take(context.Background(), Message{Conversation: id, Text: "three"})
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	if !slices.Equal(opened, []string{"default", "plan"}) {
		t.Fatalf("opened in %q", opened)
	}
}

func TestWhatEnginesTellBesideTheText(t *testing.T) {
	long := strings.Repeat("line\n", 5000)
	h := connected(Needs{Store: memoryStore(), Engine: scripted(
		Event{Kind: StepsTold, Steps: []Step{{Text: "Read", State: ActivityStarted}, {Text: "Write", State: StepWaiting}}},
		Event{Kind: TriesAgain, Text: "The engine was busy."},
		Event{Kind: ActivityStep, Activity: Activity{ID: "a", Title: "Run", State: ActivityStarted, Output: long}},
		Event{Kind: CommandQuiet, Quiet: Quiet{Activity: "a", Title: "Run", For: time.Minute}},
		Event{Kind: ActivityStep, Activity: Activity{ID: "a", State: ActivityDone, Took: 3 * time.Second}},
		Event{Kind: ActivityStep, Activity: Activity{ID: "b", Title: "Look", State: ActivityDone, Output: "end", Cut: true}},
		Event{Kind: Asked, Question: Question{ID: "q", Text: "Go on?", Reason: "It cleans up.", Plan: "# Plan\n\n- one", Choices: []Choice{{ID: "y", Label: "Yes"}}}},
		Event{Kind: StepsTold, Steps: []Step{{Text: "Read", State: ActivityDone}}},
		Event{Kind: Finished},
	)})
	all := rest(t, h.Take(context.Background(), Message{Text: "Go"}))
	var kinds []EventKind
	for _, ev := range all {
		kinds = append(kinds, ev.Kind)
		switch {
		case ev.Kind == StepsTold && len(ev.Steps) == 2 && ev.Steps[1] != (Step{Text: "Write", State: StepWaiting}),
			ev.Kind == TriesAgain && ev.Text != "The engine was busy.",
			ev.Kind == CommandQuiet && ev.Quiet != (Quiet{Activity: "a", Title: "Run", For: time.Minute}),
			ev.Kind == Asked && (ev.Question.Reason != "It cleans up." || ev.Question.Plan != "# Plan\n\n- one"):
			t.Fatalf("event: %+v", ev)
		}
	}
	want := []EventKind{Progress, Progress, Progress, StepsTold, TriesAgain, ActivityStep, CommandQuiet, ActivityStep, ActivityStep, Asked, StepsTold, Finished}
	if !slices.Equal(kinds, want) {
		t.Fatalf("stream: %v", kinds)
	}
	id := all[0].Conversation
	got := last(t, h, id)
	if len(got.Reply) != 3 || !reflect.DeepEqual(got.Steps, []Step{{Text: "Read", State: ActivityDone}}) {
		t.Fatalf("saved: %+v", got)
	}
	a, b := got.Reply[0].Activity, got.Reply[1].Activity
	if !a.Cut || a.Took != 3*time.Second || a.State != ActivityDone || !b.Cut || b.Output != "end" || got.Reply[2].Question.Reason != "It cleans up." || got.Reply[2].Question.Plan != "# Plan\n\n- one" {
		t.Fatalf("saved: %+v %+v %+v", a, b, got.Reply[2].Question)
	}
	must(t, h.Pin(id, true))
	if found, err := h.Find(context.Background(), "go"); err != nil || len(found) != 2 || !found[0].Pinned || !found[1].Pinned {
		t.Fatalf("found: %+v %v", found, err)
	}
}

// At a limit another account of the same engine goes on with the same model.
func TestAnotherAccountTakesOver(t *testing.T) {
	s := newStage()
	var opened []EngineChoice
	s.OpenTelling = func(_ context.Context, c EngineChoice, _ func(string)) (Session, error) {
		opened = append(opened, c)
		return c.Account, nil
	}
	s.Key = func(s Session) string { return "key of " + s.(string) }
	needs := Needs{Engine: s.Engine, Store: memoryStore(),
		Start:     func() EngineChoice { return EngineChoice{Engine: "a", Model: "usual"} },
		StartMode: func(string) (string, error) { return "start", nil },
		TakeOver: func(engine, account string) []OtherEngine {
			if account == "2" {
				return []OtherEngine{{ID: "a", Title: "A, first account"}}
			}
			return []OtherEngine{{ID: "a", Account: "2", Title: "A, second account"}, {ID: "b", Title: "B"}}
		}}
	h := connected(needs)
	id := ""
	send := func(text string) <-chan Event {
		return h.Take(context.Background(), Message{Conversation: id, Text: text, Engine: "a"})
	}
	refused := func(events <-chan Event, choice string) {
		t.Helper()
		s.ends <- Event{Kind: Failed, Text: "Limit.", Limit: &Limit{}, Facts: Facts{Engine: "A"}}
		all := until(t, events, Asked)
		q := all[len(all)-1].Question
		id = all[len(all)-1].Conversation
		if q.Choices[0].ID != choice {
			t.Fatalf("offered: %+v", q.Choices)
		}
		if choice == "engine:a/2" {
			_, err := h.Queue(Message{Conversation: id, Text: "two", Engine: "a", Model: "fast"})
			must(t, err)
		}
		must(t, h.Answer(id, q.ID, choice))
	}

	events := h.Take(context.Background(), Message{Text: "one", Engine: "a", Model: "big", PermissionMode: "plan"})
	refused(events, "engine:a/2")
	s.ends <- Event{Kind: Finished}
	if all := rest(t, events); !slices.ContainsFunc(all, func(e Event) bool {
		return e.Kind == Note && strings.HasPrefix(e.Text, "Another account of A goes on here.")
	}) {
		t.Fatalf("nothing says who took over: %+v", all)
	}
	s.ends <- Event{Kind: Finished}
	eventually(t, "what waited goes out", func() bool { g := last(t, h, id); return g.Text == "two" && g.State == TurnFinished })
	free(t, h, id)
	c, err := h.Open(id)
	must(t, err)
	one, two := c.Turns[0], c.Turns[1]
	if one.Account != "2" || one.Model != "big" || one.PermissionMode != "plan" || two.Account != "2" || two.Model != "fast" {
		t.Fatalf("saved: %+v", c.Turns)
	}

	// The conversation stays with the account over a restart, and can go back.
	h.Close()
	h = connected(needs)
	events = send("three")
	refused(events, "engine:a")
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	if got := last(t, h, id); got.Account != "" || got.Model != "fast" {
		t.Fatalf("back at the first account: %+v", got)
	}
	var got []string
	for _, c := range opened {
		got = append(got, c.Account+"/"+c.Model+"/"+c.PermissionMode+"/"+c.Resume)
	}
	want := []string{"/big/plan/", "2/big/plan/", "2/fast/plan/key of 2", "2/fast/plan/key of 2", "/fast/plan/"}
	if !slices.Equal(got, want) {
		t.Fatalf("opened:\n%q\nwant:\n%q", got, want)
	}
}

func TestSignInIsToldWithTheFailure(t *testing.T) {
	want := SignIn{Engine: "a", Account: "2"}
	atOpen := scripted()
	atOpen.OpenTelling = func(context.Context, EngineChoice, func(string)) (Session, error) {
		return nil, &Failure{Text: "Nobody is signed in.", SignIn: &want}
	}
	for _, engine := range []Engine{atOpen, scripted(Event{Kind: Failed, Text: "Nobody is signed in.", SignIn: &want})} {
		h := connected(Needs{Engine: engine, Store: memoryStore()})
		all := rest(t, h.Take(context.Background(), Message{Text: "Go"}))
		end := all[len(all)-1]
		saved := last(t, h, end.Conversation)
		if end.Kind != Failed || end.SignIn == nil || *end.SignIn != want || saved.SignIn == nil || *saved.SignIn != want {
			t.Fatalf("told %+v, saved %+v", end, saved)
		}
	}
}

// Every window hears when a question was asked, however late it looks, and the
// engine and the model have their titles before the engine names itself.
func TestTimeOfAQuestionAndTitles(t *testing.T) {
	for _, question := range []Event{
		{Kind: Asked, Question: Question{ID: "q", Text: "Go on?", Choices: []Choice{{ID: "stop", Label: "No"}}}},
		{Kind: Failed, Text: "Limit.", Limit: &Limit{}},
	} {
		engine, cancelled := scripted(), make(chan struct{})
		engine.Cancel = func(Session) error { close(cancelled); return nil }
		engine.Send = func(context.Context, Session, EngineMessage) <-chan Event {
			out := make(chan Event, 2)
			out <- question
			go func() {
				defer close(out)
				<-cancelled
				out <- Event{Kind: Finished}
			}()
			return out
		}
		h := connected(Needs{Engine: engine, Store: memoryStore(), TitlesFor: func(engine, _, model string) (string, string) {
			return map[string]string{"claude": "Claude Code"}[engine], map[string]string{"haiku": "Haiku 5.5"}[model]
		}})
		before := time.Now()
		events := h.Take(context.Background(), Message{Text: "one", Engine: "claude", Model: "haiku"})
		all := until(t, events, Asked)
		first := all[len(all)-1]
		id, asked := first.Conversation, first.Question.At
		if asked.Before(before) || asked.After(time.Now()) {
			t.Fatalf("asked at %v", asked)
		}
		ctx, end := context.WithCancel(context.Background())
		follow, _ := h.Follow(ctx, id)
		late := until(t, follow, Asked)
		if at := late[len(late)-1].Question.At; !at.Equal(asked) {
			t.Fatalf("a late window hears %v, not %v", at, asked)
		}
		for n := range h.Watch(ctx) {
			if n.Kind == NewsAsked {
				if !n.Question.At.Equal(asked) {
					t.Fatalf("the news says %v, not %v", n.Question.At, asked)
				}
				break
			}
		}
		if got := last(t, h, id); got.Facts.Engine != "Claude Code" || got.Facts.Model != "Haiku 5.5" || got.Engine != "claude" || got.Model != "haiku" {
			t.Fatalf("while it runs: %+v", got)
		}
		end()
		h.Close()
	}
}

// A model has one name on the screen: the title, however the engine spells it at the end.
// Another model, and one without a title, is named as the engine does.
func TestOneModelHasOneName(t *testing.T) {
	for _, c := range [][3]string{{"Stand-in Middle", "Stand In Middle", "Stand-in Middle"}, {"Large 5.1", "Large 5.2", "Large 5.2"}, {"large-5", "Large 5", "Large 5"}} {
		h := connected(Needs{Engine: scripted(Event{Kind: Finished, Facts: Facts{Engine: "A", Model: c[1]}}), Store: memoryStore(),
			TitlesFor: func(string, string, string) (string, string) { return "A", c[0] }})
		all := rest(t, h.Take(context.Background(), Message{Text: "Go", Engine: "a", Model: "large-5"}))
		if got := all[len(all)-1].Facts.Model; got != c[2] {
			t.Errorf("%q and %q: %q", c[0], c[1], got)
		}
		h.Close()
	}
}

func TestReplyLanguagePreference(t *testing.T) {
	const kept = "Kept preference: Answer briefly in Russian and end each answer with a completion mark."
	s := newStage()
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(),
		KnownFor: func(string, string) string { return kept },
	})
	defer h.Close()
	id := ""
	for i, question := range []string{"Should I record the tea price as 1.20 dollars?", "Explain the price in French this time."} {
		events := h.Take(t.Context(), Message{Conversation: id, Engine: "claude", Model: "haiku", Text: question})
		s.ends <- Event{Kind: Finished}
		id = rest(t, events)[0].Conversation
		prompt := s.full[i]
		if i == 0 && !strings.Contains(prompt, kept) {
			t.Fatal("the kept preference is missing")
		}
		rest := prompt
		for _, part := range []string{
			"explicit request for this reply first",
			"Otherwise follow the user's kept language preference or standing request",
			"Only if neither applies, use the language of the latest user message",
			"The user's message:\n\n" + question,
		} {
			_, after, ok := strings.Cut(rest, part)
			if !ok {
				t.Errorf("missing or misplaced %q in:\n%s", part, prompt)
				break
			}
			rest = after
		}
	}
}

func TestEarlierConversationDoesNotChooseReplyOrMemoryLanguage(t *testing.T) {
	const earlier = "Какое кодовое слово у наших ворот и у кого оно хранится?"
	const message = "The spare key hangs behind the blue door, number 88. Remember this fact."
	s := newStage()
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(),
		Previous: func(string, string) []Said {
			return []Said{{Turn: "earlier", User: earlier, Reply: "Кодового слова у ворот я не знаю."}}
		},
	})
	defer h.Close()
	events := h.Take(t.Context(), Message{Engine: "claude", Model: "haiku", Text: message})
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	_, instruction, ok := strings.Cut(s.full[0], earlier)
	if !ok {
		t.Fatal("the earlier conversation is missing")
	}
	contains(t, instruction, "use the language of the latest user message", "Latin script", "The user's message:\n\n"+message,
		"Earlier conversations do not set a language preference", "memory titles and notes in the same language as your reply")
}

func TestLeadInstructionsKeepFirstRequest(t *testing.T) {
	s := newStage()
	h := connected(Needs{Engine: s.Engine, Store: memoryStore()})
	defer h.Close()
	const request = "What can you do in this empty folder?"
	events := h.Take(context.Background(), Message{Text: request, Engine: "a"})
	s.ends <- Event{Kind: Finished}
	id := rest(t, events)[0].Conversation
	prompt, message, ok := strings.Cut(s.full[0], "The user's message:\n\n")
	if !ok || message != request || last(t, h, id).Text != request || strings.Contains(strings.ToLower(prompt), "plan") {
		t.Fatalf("unexpected first request: %s", s.full[0])
	}
	contains(t, prompt, "change files and run commands yourself", "current permission mode",
		"hire workers", "tools available to you", "large", "in parallel", "user asks", "way forward")
}

func TestLeadInstructionsFollowProjectTree(t *testing.T) {
	s := newStage()
	rules := ""
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), TreeProtocol: func() string { return rules }})
	defer h.Close()
	id := ""
	say := func() string {
		events := h.Take(context.Background(), Message{Conversation: id, Text: "Continue", Engine: "a"})
		s.ends <- Event{Kind: Finished}
		id = rest(t, events)[0].Conversation
		return s.full[len(s.full)-1]
	}
	if got := say(); strings.Contains(got, "tree rules") {
		t.Fatal(got)
	}
	rules = "Import only direct children."
	contains(t, say(), rules)
	if got := say(); strings.Contains(got, rules) {
		t.Fatalf("unchanged rules repeated: %s", got)
	}
	rules = ""
	contains(t, say(), "no longer apply")
}

func TestLeadGetsTreeRulesOnRetryAfterLimit(t *testing.T) {
	s := newStage()
	const rules = "Import only direct children."
	h := connected(Needs{Engine: s.Engine, Store: memoryStore(), TreeProtocol: func() string { return rules }})
	defer h.Close()
	events := h.Take(context.Background(), Message{Text: "Build a shop", Engine: "a"})
	s.ends <- Event{Kind: Failed, Text: "The limit is reached.", Limit: &Limit{}}
	all := until(t, events, Asked)
	must(t, h.Answer(all[0].Conversation, all[len(all)-1].Question.ID, "now"))
	s.ends <- Event{Kind: Finished}
	rest(t, events)
	contains(t, s.full[1], rules)
}
