package hostlog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

var decisionNow = DecisionFacts{Generation: 3, Revision: "7", Tree: "tree-a"}

// decisionAsked is a question that decisionNow fits.
func decisionAsked(kind DecisionKind, id string) DecisionQuestion {
	q := DecisionQuestion{
		ID:              id,
		DecisionBinding: DecisionBinding{Kind: kind, Owner: "owner-1", Project: testProject, Session: "s", Revision: "7", Digest: "digest-1"},
		Choices:         []string{"allow", "deny"},
		Question:        Payload("Bash: make check"),
	}
	if kind == DecisionProvider {
		q.Generation, q.Turn, q.Call, q.Ask = 3, "turn-1", "call-1", "ask-"+id
	} else {
		q.Tree = "tree-a"
	}
	return q
}

func decisionReply(q DecisionQuestion, choice, surface string) DecisionAnswer {
	return DecisionAnswer{ID: q.ID, DecisionBinding: q.DecisionBinding, Choice: choice, Surface: surface}
}

func decisionsTest(t *testing.T, s *Store) *Decisions {
	t.Helper()
	l, err := s.Decisions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func decisionOpen(t *testing.T, l *Decisions, q DecisionQuestion) Decision {
	t.Helper()
	d, err := l.Open(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func decisionState(t *testing.T, l *Decisions, id string, want DecisionState) Decision {
	t.Helper()
	d, err := l.Get(context.Background(), id)
	if err != nil || d.State != want {
		t.Fatalf("decision %s is %q, want %q (%v)", id, d.State, want, err)
	}
	return d
}

func decisionRecords(t *testing.T, s *Store, session, id string) (kinds []string) {
	t.Helper()
	for _, r := range readAll(t, s, session) {
		if strings.Contains(string(r.Payload), `"id":"`+id+`"`) {
			kinds = append(kinds, r.Kind)
		}
	}
	return kinds
}

// Whoever answers or withdraws at the same moment, one of them wins, the others
// learn why not, and the journal holds one closing record.
func TestDecisionHasOneWinner(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	l := decisionsTest(t, s)
	for round := range 100 {
		q := decisionAsked([]DecisionKind{DecisionProvider, DecisionMarshal}[round%2], fmt.Sprintf("d%d", round))
		decisionOpen(t, l, q)
		calls := []func() (Decision, error){
			func() (Decision, error) { return l.Answer(ctx, decisionReply(q, "allow", "terminal"), decisionNow) },
			func() (Decision, error) { return l.Answer(ctx, decisionReply(q, "deny", "web"), decisionNow) },
		}
		if round%4 >= 2 {
			calls = append(calls, func() (Decision, error) { return l.Withdraw(ctx, q.ID) })
		}
		got, errs := make([]Decision, len(calls)), make([]error, len(calls))
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, call := range calls {
			wg.Go(func() { <-start; got[i], errs[i] = call() })
		}
		close(start)
		wg.Wait()

		final, err := l.Get(ctx, q.ID)
		if err != nil {
			t.Fatal(err)
		}
		winners := 0
		for i, err := range errs {
			switch {
			case err == nil:
				winners++
			case final.State == DecisionAnswered && !errors.Is(err, ErrDecisionAnswered), final.State == DecisionWithdrawn && !errors.Is(err, ErrDecisionWithdrawn):
				t.Fatalf("round %d: the loser was told %v, but it is %s", round, err, final.State)
			}
			if got[i].State != final.State || got[i].Choice != final.Choice || got[i].Surface != final.Surface {
				t.Fatalf("round %d: a caller saw %+v, the journal has %+v", round, got[i], final)
			}
		}
		if winners != 1 {
			t.Fatalf("round %d has %d winners", round, winners)
		}
		if kinds := decisionRecords(t, s, "s", q.ID); fmt.Sprint(kinds) != fmt.Sprint([]string{RecordDecisionOpened, RecordDecisionClosed}) {
			t.Fatalf("round %d: records %v", round, kinds)
		}
	}
}

// Every bound value is compared, and a refused answer changes nothing.
func TestDecisionRefusesAnAnswerThatDoesNotMatch(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	l := decisionsTest(t, s)
	provider, marshal := decisionAsked(DecisionProvider, "p"), decisionAsked(DecisionMarshal, "m")
	decisionOpen(t, l, provider)
	decisionOpen(t, l, marshal)
	head := len(readAll(t, s, "s"))
	for _, c := range []struct {
		name   string
		q      DecisionQuestion
		change func(*DecisionAnswer, *DecisionFacts)
		want   error
	}{
		{"id", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.ID = "other" }, ErrNoDecision},
		{"id of another question", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.ID = "m" }, ErrDecisionForeign},
		{"kind", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Kind = DecisionMarshal }, ErrDecisionForeign},
		{"owner", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Owner = "owner-2" }, ErrDecisionForeign},
		{"project", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Project = "project-2" }, ErrDecisionForeign},
		{"session", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Session = "s2" }, ErrDecisionForeign},
		{"generation", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Generation = 2 }, ErrDecisionForeign},
		{"turn", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Turn = "turn-2" }, ErrDecisionForeign},
		{"call", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Call = "call-2" }, ErrDecisionForeign},
		{"input", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Digest = "digest-2" }, ErrDecisionForeign},
		{"input and revision", marshal, func(a *DecisionAnswer, _ *DecisionFacts) { a.Digest, a.Revision = "digest-2", "8" }, ErrDecisionForeign},
		{"empty binding", marshal, func(a *DecisionAnswer, _ *DecisionFacts) { a.DecisionBinding = DecisionBinding{} }, ErrDecisionForeign},
		{"shown revision", marshal, func(a *DecisionAnswer, _ *DecisionFacts) { a.Revision = "6" }, ErrDecisionStale},
		{"shown tree", marshal, func(a *DecisionAnswer, _ *DecisionFacts) { a.Tree = "tree-0" }, ErrDecisionStale},
		{"changed revision", marshal, func(_ *DecisionAnswer, now *DecisionFacts) { now.Revision = "8" }, ErrDecisionStale},
		{"changed tree", marshal, func(_ *DecisionAnswer, now *DecisionFacts) { now.Tree = "tree-b" }, ErrDecisionStale},
		{"unknown tree", marshal, func(_ *DecisionAnswer, now *DecisionFacts) { now.Tree = "" }, ErrDecisionStale},
		{"changed revision of a request", provider, func(_ *DecisionAnswer, now *DecisionFacts) { now.Revision = "8" }, ErrDecisionStale},
		{"newer process", provider, func(_ *DecisionAnswer, now *DecisionFacts) { now.Generation = 4 }, ErrDecisionEnded},
		{"no process", provider, func(_ *DecisionAnswer, now *DecisionFacts) { now.Generation = 0 }, ErrDecisionEnded},
		{"no choice", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Choice = "" }, ErrDecisionChoice},
		{"other choice", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Choice = "always" }, ErrDecisionChoice},
		{"long message", provider, func(a *DecisionAnswer, _ *DecisionFacts) { a.Message = make(Payload, maxDecisionText+1) }, ErrInvalid},
	} {
		a, now := decisionReply(c.q, "allow", "web"), decisionNow
		c.change(&a, &now)
		d, err := l.Answer(ctx, a, now)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if c.want == ErrDecisionForeign && d.ID != "" {
			t.Errorf("%s: a foreign answer was shown the question", c.name)
		}
	}
	decisionState(t, l, "p", DecisionOpen)
	decisionState(t, l, "m", DecisionOpen)
	if n := len(readAll(t, s, "s")); n != head {
		t.Errorf("refused answers left %d records", n-head)
	}

	// A provider request that names no tree does not depend on the files.
	now := decisionNow
	now.Tree = "tree-b"
	if _, err := l.Answer(ctx, decisionReply(provider, "allow", "web"), now); err != nil {
		t.Error(err)
	}
	if _, err := l.Answer(ctx, decisionReply(marshal, "deny", "terminal"), decisionNow); err != nil {
		t.Error(err)
	}
	if _, err := l.Answer(ctx, decisionReply(marshal, "deny", "terminal"), decisionNow); !errors.Is(err, ErrDecisionAnswered) || !strings.Contains(err.Error(), "terminal") {
		t.Errorf("the same answer again: %v", err)
	}
}

// Questions wait for ever. Only the owner answers them.
func TestDecisionIsNeverMadeByTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := openTest(t, testPath(t), Options{})
		defer closeTest(t, s)
		l := decisionsTest(t, s)
		provider, marshal := decisionAsked(DecisionProvider, "p"), decisionAsked(DecisionMarshal, "m")
		asked := decisionOpen(t, l, provider)
		decisionOpen(t, l, marshal)

		time.Sleep(10 * 365 * 24 * time.Hour)
		synctest.Wait()
		if pending, err := l.Pending(context.Background(), ""); err != nil || len(pending) != 2 {
			t.Fatalf("after ten years %d questions are open (%v)", len(pending), err)
		}
		// A caller that gives up is not an answer either.
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		time.Sleep(2 * time.Second)
		if _, err := l.Answer(ctx, decisionReply(provider, "allow", "web"), decisionNow); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("answer after the deadline: %v", err)
		}
		decisionState(t, l, "p", DecisionOpen)

		d, err := l.Answer(context.Background(), decisionReply(provider, "allow", "web"), decisionNow)
		if err != nil || d.ClosedAt.Sub(asked.OpenedAt) < 10*365*24*time.Hour {
			t.Fatalf("a late answer: %v, %v", d.ClosedAt.Sub(asked.OpenedAt), err)
		}
	})
}

// A provider request dies with its host. Marshal's questions and all answers
// are still there, and are held against the state of the work again.
func TestDecisionAfterARestart(t *testing.T) {
	ctx := context.Background()
	path := testPath(t)
	s := openTest(t, path, Options{})
	l := decisionsTest(t, s)
	provider, marshal, answered := decisionAsked(DecisionProvider, "p"), decisionAsked(DecisionMarshal, "m"), decisionAsked(DecisionMarshal, "a")
	for _, q := range []DecisionQuestion{provider, marshal, answered} {
		decisionOpen(t, l, q)
	}
	reply := decisionReply(answered, "allow", "web")
	reply.Message = Payload("go on")
	if _, err := l.Answer(ctx, reply, decisionNow); err != nil {
		t.Fatal(err)
	}
	closeTest(t, s)

	s = openTest(t, path, Options{})
	l = decisionsTest(t, s)
	if d := decisionState(t, l, "p", DecisionEnded); d.ClosedSeq != 0 {
		t.Errorf("the end has record %d before anybody wrote it", d.ClosedSeq)
	}
	if _, err := l.Answer(ctx, decisionReply(provider, "allow", "web"), decisionNow); !errors.Is(err, ErrDecisionEnded) {
		t.Errorf("answer to a dead process: %v", err)
	}
	if _, err := l.Withdraw(ctx, "p"); !errors.Is(err, ErrDecisionEnded) {
		t.Errorf("withdraw from a dead process: %v", err)
	}
	if pending, err := l.Pending(ctx, "s"); err != nil || len(pending) != 1 || !pending[0].same(&marshal) {
		t.Errorf("open questions %+v (%v)", pending, err)
	}
	for range 2 { // the second time there is nothing left to end
		if _, err := l.EndRequests(ctx, "s", 0); err != nil {
			t.Fatal(err)
		}
	}
	if kinds := decisionRecords(t, s, "s", "p"); len(kinds) != 2 {
		t.Errorf("records of the dead request: %v", kinds)
	}
	decisionState(t, l, "p", DecisionEnded)

	if d, err := l.Check(ctx, "a", decisionNow); err != nil || d.Choice != "allow" || d.Surface != "web" || string(d.Message) != "go on" {
		t.Errorf("saved answer %+v (%v)", d, err)
	}
	changed := decisionNow
	changed.Tree = "tree-b"
	if _, err := l.Check(ctx, "a", changed); !errors.Is(err, ErrDecisionStale) {
		t.Errorf("a saved answer for other files: %v", err)
	}
	if _, err := l.Check(ctx, "m", decisionNow); !errors.Is(err, ErrDecisionOpen) {
		t.Errorf("an open question passes the check: %v", err)
	}
	if _, err := l.Check(ctx, "p", decisionNow); !errors.Is(err, ErrDecisionEnded) {
		t.Errorf("a dead request passes the check: %v", err)
	}
	if _, err := l.Answer(ctx, decisionReply(marshal, "deny", "terminal"), decisionNow); err != nil {
		t.Errorf("Marshal's question after a restart: %v", err)
	}
}

func TestDecisionEndsWithItsProcessOnly(t *testing.T) {
	ctx := context.Background()
	l := decisionsTest(t, openTest(t, testPath(t), Options{}))
	older, newer, elsewhere := decisionAsked(DecisionProvider, "older"), decisionAsked(DecisionProvider, "newer"), decisionAsked(DecisionProvider, "elsewhere")
	older.Generation, elsewhere.Session = 2, "s2"
	for _, q := range []DecisionQuestion{older, newer, elsewhere, decisionAsked(DecisionMarshal, "m")} {
		decisionOpen(t, l, q)
	}
	ended, err := l.EndRequests(ctx, "s", 2)
	if err != nil || len(ended) != 1 || ended[0].ID != "older" || ended[0].State != DecisionEnded || ended[0].ClosedSeq == 0 {
		t.Fatalf("ended %+v (%v)", ended, err)
	}
	for _, id := range []string{"newer", "elsewhere", "m"} {
		decisionState(t, l, id, DecisionOpen)
	}
	if pending, err := l.Pending(ctx, ""); err != nil || len(pending) != 3 {
		t.Fatalf("%d open questions (%v)", len(pending), err)
	}
}

// Asking again after a lost reply finds the question, whatever became of it.
func TestDecisionIsAskedOnce(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	l := decisionsTest(t, s)
	q := decisionAsked(DecisionMarshal, "m")
	first := decisionOpen(t, l, q)
	if again := decisionOpen(t, l, q); again.Seq != first.Seq || !again.OpenedAt.Equal(first.OpenedAt) {
		t.Errorf("asked again as record %d, first %d", again.Seq, first.Seq)
	}
	if _, err := l.Answer(ctx, decisionReply(q, "deny", ""), decisionNow); err != nil {
		t.Fatal(err)
	}
	if again := decisionOpen(t, l, q); again.State != DecisionAnswered || again.Choice != "deny" {
		t.Errorf("an answered question came back as %+v", again)
	}
	for name, change := range map[string]func(*DecisionQuestion){
		"digest":   func(q *DecisionQuestion) { q.Digest = "digest-2" },
		"tree":     func(q *DecisionQuestion) { q.Tree = "tree-b" },
		"choices":  func(q *DecisionQuestion) { q.Choices = []string{"allow"} },
		"question": func(q *DecisionQuestion) { q.Question = Payload("other") },
	} {
		other := q
		change(&other)
		if _, err := l.Open(ctx, other); !errors.Is(err, ErrDecisionConflict) {
			t.Errorf("same id with another %s: %v", name, err)
		}
	}
	if kinds := decisionRecords(t, s, "s", "m"); len(kinds) != 2 {
		t.Errorf("records %v", kinds)
	}
}

func TestDecisionRefusesAnIncompleteQuestion(t *testing.T) {
	l := decisionsTest(t, openTest(t, testPath(t), Options{}))
	const odd = "käll 1"
	for name, c := range map[string]struct {
		kind   DecisionKind
		change func(*DecisionQuestion)
	}{
		"no id":                {DecisionMarshal, func(q *DecisionQuestion) { q.ID = "" }},
		"no owner":             {DecisionMarshal, func(q *DecisionQuestion) { q.Owner = "" }},
		"no session":           {DecisionMarshal, func(q *DecisionQuestion) { q.Session = "" }},
		"no digest":            {DecisionProvider, func(q *DecisionQuestion) { q.Digest = "" }},
		"no revision":          {DecisionMarshal, func(q *DecisionQuestion) { q.Revision = "" }},
		"no tree":              {DecisionMarshal, func(q *DecisionQuestion) { q.Tree = "" }},
		"no question":          {DecisionMarshal, func(q *DecisionQuestion) { q.Question = nil }},
		"long question":        {DecisionMarshal, func(q *DecisionQuestion) { q.Question = make(Payload, maxDecisionText+1) }},
		"no choices":           {DecisionMarshal, func(q *DecisionQuestion) { q.Choices = nil }},
		"empty choice":         {DecisionMarshal, func(q *DecisionQuestion) { q.Choices = []string{""} }},
		"double choice":        {DecisionMarshal, func(q *DecisionQuestion) { q.Choices = []string{"a", "a"} }},
		"other project":        {DecisionMarshal, func(q *DecisionQuestion) { q.Project = "project-2" }},
		"kind":                 {DecisionMarshal, func(q *DecisionQuestion) { q.Kind = "timer" }},
		"Marshal with process": {DecisionMarshal, func(q *DecisionQuestion) { q.Generation = 1 }},
		"no process":           {DecisionProvider, func(q *DecisionQuestion) { q.Generation = 0 }},
		"no ask":               {DecisionProvider, func(q *DecisionQuestion) { q.Ask = "" }},
		"odd call":             {DecisionProvider, func(q *DecisionQuestion) { q.Call = odd }},
		"long call":            {DecisionProvider, func(q *DecisionQuestion) { q.Call = strings.Repeat("c", maxLink+1) }},
	} {
		q := decisionAsked(c.kind, "q")
		c.change(&q)
		if _, err := l.Open(context.Background(), q); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), odd) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if pending, err := l.Pending(context.Background(), ""); err != nil || len(pending) != 0 {
		t.Errorf("refused questions are open: %v (%v)", pending, err)
	}
}

// Cutting a session's history keeps what the owner still has to decide, and
// lets go of what is closed.
func TestDecisionSurvivesACut(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, testPath(t), Options{})
	l := decisionsTest(t, s)
	open, closed := decisionAsked(DecisionMarshal, "open"), decisionAsked(DecisionMarshal, "closed")
	decisionOpen(t, l, open)
	decisionOpen(t, l, closed)
	d, err := l.Answer(ctx, decisionReply(closed, "allow", "web"), decisionNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Cut(ctx, "s", d.ClosedSeq, Payload("summary")); err != nil {
		t.Fatal(err)
	}
	decisionOpen(t, l, decisionAsked(DecisionMarshal, "next"))
	if _, err := l.Check(ctx, "closed", decisionNow); !errors.Is(err, ErrNoDecision) {
		t.Errorf("a closed decision outlived its history: %v", err)
	}
	if _, err := l.Answer(ctx, decisionReply(closed, "allow", "web"), decisionNow); !errors.Is(err, ErrNoDecision) {
		t.Errorf("an answer to it: %v", err)
	}
	if d, err := l.Answer(ctx, decisionReply(open, "deny", "web"), decisionNow); err != nil || d.Choice != "deny" {
		t.Errorf("the open one: %+v (%v)", d, err)
	}
}

// A host that dies at any step of a change leaves the change whole or absent,
// with its record.
func TestDecisionIsWholeAfterAKillAtEveryStep(t *testing.T) {
	ctx := context.Background()
	path := testPath(t)
	var copies []string
	watching := false
	s := openTest(t, path, Options{step: func(string) {
		if watching {
			copies = append(copies, copyJournal(t, path))
		}
	}})
	l := decisionsTest(t, s)
	provider, marshal := decisionAsked(DecisionProvider, "p"), decisionAsked(DecisionMarshal, "m")
	watching = true
	decisionOpen(t, l, provider)
	decisionOpen(t, l, marshal)
	if _, err := l.Answer(ctx, decisionReply(marshal, "allow", "web"), decisionNow); err != nil {
		t.Fatal(err)
	}
	if _, err := l.EndRequests(ctx, "s", 3); err != nil {
		t.Fatal(err)
	}
	watching = false
	seen := map[string]bool{}
	for i, copied := range copies {
		after := openTest(t, copied, Options{HostEpoch: s.HostEpoch()})
		l := decisionsTest(t, after)
		state := ""
		for _, id := range []string{"p", "m"} {
			d, err := l.Get(ctx, id)
			want := 2
			switch {
			case errors.Is(err, ErrNoDecision):
				want = 0
			case err != nil:
				t.Fatal(err)
			case d.State == DecisionOpen:
				want = 1
			}
			if kinds := decisionRecords(t, after, "s", id); len(kinds) != want {
				t.Fatalf("copy %d: decision %s is %q with the records %v", i, id, d.State, kinds)
			}
			state += id + ":" + string(d.State) + " "
		}
		seen[state] = true
		closeTest(t, after)
	}
	if len(seen) != 5 {
		t.Errorf("the copies show %d different states, want 5: %v", len(seen), seen)
	}
}

func TestDecisionAnswerIsNotTakenWhenItCannotBeSaved(t *testing.T) {
	ctx := context.Background()
	path := testPath(t)
	s := openTest(t, path, Options{})
	q := decisionAsked(DecisionMarshal, "m")
	decisionOpen(t, decisionsTest(t, s), q)
	closeTest(t, s)

	full := openTest(t, path, Options{MaxBytes: 1})
	l := decisionsTest(t, full)
	a := decisionReply(q, "allow", "web")
	a.Message = make(Payload, maxDecisionText)
	if d, err := l.Answer(ctx, a, decisionNow); !errors.Is(err, ErrFull) || d.State != DecisionOpen {
		t.Fatalf("%q, %v", d.State, err)
	}
	decisionState(t, l, "m", DecisionOpen)
}

func TestDecisionPrintsNoContent(t *testing.T) {
	const canary = "canary-value"
	s := openTest(t, testPath(t), Options{})
	l := decisionsTest(t, s)
	q := decisionAsked(DecisionMarshal, "m")
	q.Question = Payload("about " + canary)
	decisionOpen(t, l, q)
	a := decisionReply(q, "allow", "web")
	a.Message = Payload("because " + canary)
	d, err := l.Answer(context.Background(), a, decisionNow)
	if err != nil || !strings.Contains(string(d.Question), canary) || !strings.Contains(string(d.Message), canary) {
		t.Fatalf("the content is not returned: %v", err)
	}
	if text := fmt.Sprintf("%v %+v %#v", d, d, a); strings.Contains(text, canary) {
		t.Error("a printed decision shows its content")
	}
	for _, r := range readAll(t, s, "s") {
		if strings.Contains(string(r.Payload), canary) {
			t.Error("a journal record repeats the content")
		}
	}
}
