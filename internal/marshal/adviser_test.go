package marshal

import (
	"context"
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
	"github.com/Zen1th53/marshal/internal/work"
)

func TestAnswerWithoutWhatWentToTheAdviser(t *testing.T) {
	asked := conversation.Part{Exchange: &conversation.Exchange{Number: 2, From: conversation.SeatLead, Result: conversation.ExchangeAsked}}
	went := conversation.Part{Exchange: &conversation.Exchange{Number: 4, From: conversation.SeatLead, Result: conversation.ExchangeWentOn}}
	turn := conversation.Turn{State: conversation.TurnFinished, Reply: []conversation.Part{asked, {Text: "I doubt it."}, went, {Text: "It costs 5."}}}
	if got := answerOf(turn); got != "It costs 5." {
		t.Errorf("the memory gets %q", got)
	}
	if got := answerOf(conversation.Turn{State: conversation.TurnFinished, Reply: []conversation.Part{{Text: "Yes."}}}); got != "Yes." {
		t.Errorf("without a discussion: %q", got)
	}
}

// A message for the plan of a tree goes to the lead alone, and is still wanted after the look.
func TestThePlanGoesToTheLeadAlone(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	r.expectPlan("here", "Build a shop")
	for _, c := range []struct {
		id, text string
		want     bool
	}{{"here", "Build a shop", true}, {"here", "Thanks", false}, {"there", "Build a shop", false}, {"here", "Build a shop", true}} {
		if got := r.alone(conversation.Message{Conversation: c.id, Text: c.text}); got != c.want {
			t.Errorf("%s %q: %v", c.id, c.text, got)
		}
	}
}

func TestExchangesAreInTheJournalWithoutTheirWords(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	if err := r.advised(conversation.Exchange{Number: 3, Turn: "turn-1", Kind: conversation.ExchangeLook, Result: conversation.ExchangeObjected, Text: "a secret plan"}); err != nil {
		t.Fatal(err)
	}
	lines := journalOf(t, r)
	if !strings.Contains(lines, "The adviser's look at the result (turn-1/3): it objected.") || strings.Contains(lines, "secret") {
		t.Fatalf("%s", lines)
	}
}

// The adviser is told what a command of the lead changed, and only since this message.
func TestTheAdviserLooksAtTheFolder(t *testing.T) {
	folder := t.TempDir()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	alone(t)
	d := &duo{playedEngine: &playedEngine{Head: engines.New()}}
	w := &writer{duo: d}
	r := beginWith(t, w, folder, t.TempDir())
	defer r.close()
	repository(t, git, folder)
	w.writes = func() {
		soonTrue(t, "the folder is marked", func() bool {
			all, _ := r.conversation.Conversations()
			if len(all) == 0 {
				return false
			}
			of, err := r.ownSources(t.Context(), all[0].ID)
			return err == nil && of[0].Kind == "since"
		})
		if err := os.WriteFile(filepath.Join(folder, "price.txt"), []byte("5 cents\n"), 0o600); err != nil {
			t.Error(err)
		}
	}
	second := &conversation.Voice{Engine: "codex", Model: "gpt"}
	id := ""
	for e := range r.conversation.Take(t.Context(), conversation.Message{Text: "Write the price", Engine: "claude", Second: second}) {
		id = e.Conversation
	}
	if text := d.last(t, "codex").text; d.count("codex") != 2 || !strings.Contains(text, "price.txt: added, +1 -0") || !strings.Contains(text, "+ 5 cents") {
		t.Fatalf("%d messages to the adviser, the last:\n%s", d.count("codex"), text)
	}
	for range r.conversation.Take(t.Context(), conversation.Message{Conversation: id, Text: "Thanks"}) {
	}
	if d.count("codex") != 3 {
		t.Fatalf("it looked at the change of another message:\n%s", d.last(t, "codex").text)
	}
}

// writer is a lead that writes a file with a command when it gets its first message.
type writer struct {
	*duo
	writes func()
}

func (w *writer) Send(ctx context.Context, to engines.Session, m engines.Message) <-chan engines.Event {
	if w.of(to).order.Engine == "claude" && w.writes != nil {
		w.writes()
		w.writes = nil
	}
	return w.duo.Send(ctx, to, m)
}

func TestOnlyTheOrdersOfThisTurn(t *testing.T) {
	r, _ := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	began := time.Now()
	body, err := json.Marshal(work.Run{ID: "1", Conversation: "here", Task: work.Task{Title: "Test it", Do: "Write a test"}, State: work.RunAccepted, Started: began.Add(time.Millisecond)})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.opened.Put(project.Record{Kind: "work-run", Key: "1", Bytes: body, Time: began}); err != nil {
		t.Fatal(err)
	}
	if got := r.ordersSince("here", began); len(got) != 1 || got[0] != "Test it: Write a test" {
		t.Fatalf("%q", got)
	}
	if a, b := r.ordersSince("there", began), r.ordersSince("here", began.Add(time.Second)); a != nil || b != nil {
		t.Fatalf("%q %q", a, b)
	}
}

func journalOf(t *testing.T, r *root) string {
	t.Helper()
	all, err := r.opened.LastLines(50)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range all {
		out = append(out, l.Text)
	}
	return strings.Join(out, "\n")
}
