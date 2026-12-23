package console

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/tui/board/model"
)

func attentionReview(t *testing.T, kind string) AttentionItem {
	t.Helper()
	r := model.NewInboxItem(permission.Request{Kind: kind, Object: "export", SourceOccurrence: "first"})
	d := vm.Decision{Kind: "inbox", Revision: "review", Binding: "scope", Title: "Review the export", Summary: "Keep the final newline.", Choices: []vm.Choice{
		{ID: "inbox.decide", Value: "allow", Key: "a", Label: "Allow"},
		{ID: "inbox.decide", Value: "deny", Key: "d", Label: "Deny"},
		{ID: "inbox.return", Key: "r", Label: "Return with a reason"},
	}}
	it, ok := AttentionDecision(d, func(rev string) (model.InboxItem, bool) { return r, rev == d.Revision })
	if !ok {
		t.Fatal("missing inbox item")
	}
	it.Tree = "reviewed"
	it.Files = []AttentionFile{{"output.go", "-write(text)\n+write(text + newline)"}, {"output_test.go", "-want := text\n+want := text + newline"}}
	return it
}

func attentionHome() AttentionItem {
	request := model.NewInboxItem(permission.Request{Kind: "marshal-command", OwnerConfirmation: true})
	it, _ := AttentionDecision(vm.Decision{Kind: "inbox", Revision: "homes", Title: "Switch Codex home?",
		Summary: "Blue resets at 16:00. Green has 40% left.", Choices: []vm.Choice{
			{ID: "from-you.decide", Key: "⏎/y", Value: "allow", Label: "Switch"},
			{ID: "from-you.decide", Key: "n", Value: "deny", Label: "Wait for reset"},
		}}, func(string) (model.InboxItem, bool) { return request, true })
	return it
}

type attentionHarness struct {
	Attention
	hooks   AttentionController
	answers []AttentionAnswer
}

func newAttentionHarness() *attentionHarness {
	h := &attentionHarness{}
	h.hooks = AttentionController{Arm: func() {}, Supports: func(AttentionID, vm.Choice) bool { return true },
		Submit: func(a AttentionAnswer) AttentionResult {
			h.answers = append(h.answers, a)
			return AttentionResult{Sent: true}
		}}
	return h
}

func (h *attentionHarness) show(items ...AttentionItem) string {
	h.Sync(items, time.Time{}, true, AttentionWarning{}, h.hooks)
	return h.draw()
}
func (h *attentionHarness) draw() string {
	return strings.Join(h.Render(ThreadView{Cols: 80, Rows: 21, Plain: true}), "\n")
}
func (h *attentionHarness) press(keys ...string) {
	for _, k := range keys {
		h.Handle(AttentionKey{Key: k, Target: h.Target(), Deliberate: true})
		h.draw()
	}
}
func (h *attentionHarness) paste(text string) {
	h.Handle(AttentionKey{Key: "paste", Paste: text, Target: h.Target()})
	h.draw()
}

func TestAttentionQueue(t *testing.T) {
	h := newAttentionHarness()
	first, second := attentionReview(t, "read"), attentionHome()
	if s := h.show(first, second); !strings.Contains(s, "1 of 2") || strings.Contains(s, second.Card.Title) {
		t.Fatal(s)
	}
	h.press("enter", "y", "right", "enter")
	if s := h.draw(); !strings.Contains(s, "2 of 2") || !strings.Contains(s, second.Card.Title) || len(h.answers) > 0 {
		t.Fatal(s)
	}
	if s := h.show(second, first); !strings.Contains(s, second.Card.Title) {
		t.Fatal("lost selection")
	}
	h.press("left", "n")
	h.paste("old note")
	old := h.Target()
	if s := h.show(second); strings.Contains(s, "old note") || !strings.Contains(s, second.Card.Title) {
		t.Fatal(s)
	}
	h.Handle(AttentionKey{Target: old, Key: "y"})
	h.press("enter")
	if len(h.answers) != 0 {
		t.Fatal("key crossed requests")
	}
	h.press("y", "enter", "enter", "y", "enter")
	if len(h.answers) != 1 || h.answers[0].ID != second.ID() {
		t.Fatal("repeat or wrong target")
	}
	if s := h.show(); s != "" {
		t.Fatal(s)
	}
}

// The key that asked keeps its question, and its pause starts over. Another
// answer key cancels the question and stays with the card.
func TestAttentionSameKeyKeepsQuestion(t *testing.T) {
	h := newAttentionHarness()
	arms := 0
	h.hooks.Arm = func() { arms++ }
	it := attentionHome()
	h.show(it)
	h.press("y", "y", "enter")
	if arms != 2 || len(h.answers) != 1 || h.answers[0].Choice.Value != "allow" {
		t.Fatalf("y twice: armed %d times, answers %v", arms, h.answers)
	}
	h = newAttentionHarness()
	h.show(it)
	h.press("y")
	if !h.Handle(AttentionKey{Key: "n", Target: h.Target()}) {
		t.Fatal("n left the card")
	}
	h.draw()
	h.press("enter")
	if len(h.answers) != 0 {
		t.Fatalf("a cancelled question answered: %v", h.answers)
	}
}

func TestAttentionStale(t *testing.T) {
	for name, change := range map[string]func(*AttentionItem){
		"same label": func(i *AttentionItem) {
			r := *i.request
			r.Request.Reason = "changed"
			i.request = &r
		},
		"kind":     func(i *AttentionItem) { i.Card.Kind = "plan" },
		"rev":      func(i *AttentionItem) { i.Card.Revision += "2" },
		"call":     func(i *AttentionItem) { i.Call += "2" },
		"binding":  func(i *AttentionItem) { i.Card.Binding += "2" },
		"expiry":   func(i *AttentionItem) { i.Expires = time.Unix(100, 0) },
		"tree":     func(i *AttentionItem) { i.Tree += "2" },
		"files":    func(i *AttentionItem) { i.Files = nil },
		"delivery": func(i *AttentionItem) { i.Card.AnswerPending = true },
		"choices":  func(i *AttentionItem) { i.Card.Choices = nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newAttentionHarness()
			it := attentionReview(t, "read")
			h.show(it)
			h.press("y")
			change(&it)
			h.show(it)
			h.press("enter")
			if len(h.answers) != 0 {
				t.Fatal("stale approval")
			}
		})
	}
	h := newAttentionHarness()
	r := model.NewInboxItem(permission.Request{Kind: "read", ReadOncePath: "entry", ReadOnceUntil: 123})
	d := attentionReview(t, "read").Card
	if _, ok := AttentionDecision(d, func(string) (model.InboxItem, bool) { return r, false }); ok {
		t.Fatal("withdrawn request")
	}
	it, ok := AttentionDecision(d, func(string) (model.InboxItem, bool) { return r, true })
	if !ok {
		t.Fatal("missing request")
	}
	h.show(it)
	h.press("y")
	h.Sync([]AttentionItem{it}, time.Unix(0, 123), true, AttentionWarning{}, h.hooks)
	h.press("enter")
	if len(h.answers) != 0 || h.draw() != "" {
		t.Fatal("expired request")
	}
}

func TestAttentionControllerRace(t *testing.T) {
	it := attentionHome()
	calls, receipts := 0, 0
	submit := func(answer AttentionAnswer) AttentionResult {
		calls++
		if answer.ID != it.ID() || receipts > 0 {
			return AttentionResult{Stale: true}
		}
		receipts++
		return AttentionResult{Sent: true}
	}
	one, two := newAttentionHarness(), newAttentionHarness()
	for _, h := range []*attentionHarness{one, two} {
		h.hooks.Submit = submit
		h.show(it)
		h.press("y")
	}
	one.press("enter")
	two.press("enter", "y", "enter")
	if calls != 2 || receipts != 1 || !strings.Contains(two.draw(), "changed or closed") {
		t.Fatal("stale reply retried or hidden")
	}
}

func TestAttentionFocusAndPrecedence(t *testing.T) {
	h := newAttentionHarness()
	it := attentionHome()
	h.Sync([]AttentionItem{it}, time.Time{}, false, AttentionWarning{}, h.hooks)
	if !strings.Contains(h.draw(), "tab y enter") {
		t.Fatal("no focus hint")
	}
	for _, k := range []string{"y", "n", "enter", "d", "tab"} {
		if h.Handle(AttentionKey{Key: k, Target: h.Target()}) {
			t.Fatal("stole TYPE", k)
		}
	}
	h.show(it)
	for _, k := range []string{"o", "s", "?", "r", "ctrl+k", "tab", "d", "esc"} {
		if h.Handle(AttentionKey{Key: k, Target: h.Target()}) {
			t.Fatal("stole legacy key", k)
		}
	}
	h.press("y")
	if h.Handle(AttentionKey{Key: "enter", Target: h.Target(), Legacy: true, Deliberate: true}) {
		t.Fatal("stole modal confirmation")
	}
	h.press("enter", "y")
	h.Handle(AttentionKey{Key: "enter", Target: h.Target()})
	h.Handle(AttentionKey{Key: "y", Burst: true, Target: h.Target()})
	h.press("enter")
	h.paste("y\n")
	h.press("enter", "y", "esc", "enter", "y")
	h.Sync([]AttentionItem{it}, time.Time{}, false, AttentionWarning{}, h.hooks)
	h.show(it)
	h.press("enter")
	if len(h.answers) > 0 {
		t.Fatal("unconfirmed switch")
	}
	h.press("n", "enter")
	if len(h.answers) != 1 || h.answers[0].Choice != it.Card.Choices[1] {
		t.Fatal("wait changed")
	}
}

func TestAttentionInbox(t *testing.T) {
	h := newAttentionHarness()
	it := attentionReview(t, "project-contract")
	h.show(it)
	h.press("n")
	h.paste("wrong")
	h.press("enter")
	if !strings.Contains(h.draw(), "ID does not match") {
		t.Fatal("typed gate bypassed")
	}
	h.press("esc", "d", "n")
	h.paste(it.request.Canonical)
	h.press("enter", "enter")
	if len(h.answers) > 0 {
		t.Fatal("empty reason accepted")
	}
	h.paste("fix 界")
	h.press("backspace", "y", "X", "s", "enter")
	if len(h.answers) != 1 {
		t.Fatal("missing decision")
	}
	a := h.answers[0]
	if a.Expected == nil || *a.Expected != it.request.Request || a.Inbox == nil || a.Inbox.Action != 'r' || a.Inbox.Reason != "fix yXs" || a.Inbox.RequestKey != it.request.Request.Key() || a.Choice.ID != "inbox.return" {
		t.Fatal("wrong return")
	}
	h = newAttentionHarness()
	h.show(it)
	h.press("y", "enter")
	if len(h.answers) != 0 {
		t.Fatal("missing typed ID")
	}
	h.paste(it.request.Canonical)
	h.press("enter")
	if len(h.answers) != 1 || !h.answers[0].Inbox.Allow {
		t.Fatal("typed approval lost")
	}
}

func TestAttentionManualWarningAndChecks(t *testing.T) {
	h := newAttentionHarness()
	warning := AttentionWarning{Reading: "93 C", Reason: "Machine is hot", Suggestion: "Consider fewer workers"}
	h.Sync(nil, time.Time{}, true, warning, h.hooks)
	s := h.draw()
	if !strings.Contains(s, warning.Reading) || !strings.Contains(s, warning.Reason) || !strings.Contains(s, warning.Suggestion) || strings.Contains(s, "waits") || h.Handle(AttentionKey{Key: "enter"}) {
		t.Fatal(s)
	}
	it := attentionReview(t, "marshal-command")
	r := model.NewInboxItem(permission.Request{Kind: "marshal-command", Object: "/marshal merge T1", TaskID: "T1"})
	it.request = &r
	it.Card.Title = "Merge the export?"
	it.Card.Lines = []vm.CardLine{{Label: "Lint", Text: "skipped"}, {Label: "Build", Text: "not run"}}
	h.Sync([]AttentionItem{it}, time.Time{}, true, warning, h.hooks)
	s = h.draw()
	if !strings.Contains(s, "skipped") || !strings.Contains(s, "not run") || strings.Contains(s, "pass") || strings.Contains(s, "blocked") {
		t.Fatal(s)
	}
	h.press("y")
	h.paste(r.Canonical)
	h.press("enter")
	if len(h.answers) != 1 || !h.answers[0].Inbox.Allow {
		t.Fatal("notice or skipped check blocked action")
	}
}

func TestAttentionStopRouting(t *testing.T) {
	for _, key := range []string{"ctrl+x", "X"} {
		t.Run(key, func(t *testing.T) {
			h := newAttentionHarness()
			armed, stops := false, 0
			// The host owns the window and debounce. Simulate its two presses,
			// counting every intervening event delivered to the confirmation path.
			h.hooks.RouteStop = func(k AttentionKey) bool {
				if k.Key != key {
					armed = false
					return false
				}
				if armed {
					stops++
				}
				armed = !armed
				return true
			}
			h.show(attentionHome())
			h.press("y", key)
			if stops != 0 || !armed {
				t.Fatal("first press")
			}
			h.press("enter", key)
			if stops != 0 || !armed || len(h.answers) != 0 {
				t.Fatal("intervening key")
			}
			h.press(key)
			if stops != 1 {
				t.Fatal("second press")
			}
		})
	}
}

// After an answer the next card is there at once. Its own key only asks, however
// often it is pressed.
func TestAttentionNextCardNeedsItsOwnEnter(t *testing.T) {
	h := newAttentionHarness()
	next := attentionHome()
	next.Card.Revision = "next"
	h.show(attentionHome(), next)
	h.press("y", "enter")
	h.show(next)
	h.press("y", "y")
	if len(h.answers) != 1 || h.answers[0].ID.Revision == "next" {
		t.Fatalf("%+v", h.answers)
	}
}

func TestNewQuestionComesBeforeAQuietCard(t *testing.T) {
	h := newAttentionHarness()
	quiet := AttentionItem{Card: vm.Decision{Kind: "finished", Revision: "finished:1", Title: "Done"}}
	h.Sync([]AttentionItem{quiet}, time.Time{}, false, AttentionWarning{}, h.hooks)
	h.Sync([]AttentionItem{attentionHome(), quiet}, time.Time{}, false, AttentionWarning{}, h.hooks)
	if h.current().Card.Kind == "finished" {
		t.Fatal("the new question is hidden behind the quiet card")
	}
	h.selectItem(1)
	h.Sync([]AttentionItem{attentionHome(), quiet}, time.Time{}, false, AttentionWarning{}, h.hooks)
	if h.current().Card.Kind != "finished" {
		t.Fatal("the owner's own choice of card did not hold")
	}
}

// A question that ends by itself comes to the front once, and never over an
// answer the owner has begun.
func TestAttentionUrgentCardComesToTheFrontOnce(t *testing.T) {
	other, urgent := attentionReview(t, "review"), attentionReview(t, "credential")
	urgent.Card.Revision, urgent.Urgent = "sign-in", true
	h := newAttentionHarness()
	h.show(other)
	h.show(other, urgent)
	if h.current().Card.Revision != "sign-in" {
		t.Fatalf("front: %+v", h.current().ID())
	}
	h.selectItem(0)
	h.show(other, urgent)
	if h.current().Card.Revision != other.Card.Revision {
		t.Fatal("the owner's own choice of a card was undone")
	}
	begun := newAttentionHarness()
	begun.show(other)
	begun.choice = other.Card.Choices[0]
	begun.show(other, urgent)
	if begun.current().Card.Revision != other.Card.Revision {
		t.Fatal("the card changed under an answer")
	}
}

func TestRecoveryChoiceClickBoundToVisibleCard(t *testing.T) {
	item := AttentionItem{Clickable: true, Card: vm.Decision{Kind: "pause", Revision: "current", Title: "Interrupted build", Choices: []vm.Choice{
		{ID: "pause.continue", Key: "y", Label: "Continue"},
		{ID: "pause.keep", Key: "b", Label: "Keep branch and close run"},
	}}}
	for _, keys := range []bool{false, true} {
		dock := newAttentionHarness()
		dock.Sync([]AttentionItem{item}, time.Now(), keys, AttentionWarning{}, dock.hooks)
		lines := dock.Render(ThreadView{Rows: 12, Cols: 80, Plain: true})
		count := 0
		dock.OptionRows(func(row, width int, key string) {
			label := map[string]string{"y": "Continue", "b": "Keep branch and close run"}[key]
			count++
			if label == "" || !strings.Contains(lines[row], label) || width < len(label) {
				t.Fatalf("wrong button row %q", lines[row])
			}
		})
		if count != 2 {
			t.Fatalf("buttons: %d", count)
		}
		dock.Click("old", "b")
		dock.Click("current", "b")
		if len(dock.answers) != 1 || dock.answers[0].Choice.ID != "pause.keep" {
			t.Fatalf("answers: %+v", dock.answers)
		}

	}
}

func TestUnreviewedChoiceKeys(t *testing.T) {
	for _, c := range []vm.Choice{{ID: "manual.turn", Key: "r", Value: "review", Label: "Review again"}, {ID: "manual.turn", Key: "m", Label: "Merge without a review"}, {ID: "manual.turn", Key: "n", Value: "return", Label: "Return"}, {ID: "pause.continue", Key: "1", Value: "pause/check-1", Label: "Check with Claude"}} {
		h := newAttentionHarness()
		h.show(AttentionItem{Card: vm.Decision{Kind: "manual", Revision: "review", Title: "Not reviewed", Choices: []vm.Choice{c}}})
		if !h.Offers(c.Key) {
			t.Fatal(c)
		}
		h.press(c.Key, "enter")
		if len(h.answers) != 1 || h.answers[0].Choice != c {
			t.Fatal(h.answers)
		}
	}
}

// The work goes on without an adapter, so the owner sees the finished order
// before the card about the adapter, and can still page back to that card.
func TestFinishedOrderIsNotBehindTheAdapterCard(t *testing.T) {
	h := newAttentionHarness()
	adapter := AttentionItem{Card: vm.Decision{Kind: "adapter", Revision: "adapter:claude:1", Title: "The adapter needs Node.js"}}
	low := AttentionItem{Card: vm.Decision{Kind: "limit-low", Revision: "low", Title: "A limit is low"}, Offer: true}
	step := AttentionItem{Card: vm.Decision{Kind: "manual", Revision: "order-1", Title: "order-1 is built"}, Offer: true}
	h.show(adapter)
	h.show(adapter, low)
	if got := h.current().Card.Kind; got != "adapter" {
		t.Fatalf("a card that can wait as long took the place of the adapter's: %q", got)
	}
	h.show(adapter, low, step)
	if got := h.current().Card.Kind; got != "manual" {
		t.Fatalf("the finished order waits behind %q", got)
	}
	h.show(adapter, low, step)
	if got := h.current().Card.Kind; got != "manual" {
		t.Fatalf("the finished order did not stay in front: %q", got)
	}
	h.selectItem(0)
	h.show(adapter, low, step)
	if got := h.current().Card.Kind; got != "adapter" {
		t.Fatalf("paging back to the adapter's card did not hold: %q", got)
	}
}
