package marshal

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/work"
)

// What the conversation branch asks about the lead and its adviser, answered by the work branch
// and the journal.

// lookLongest is how long Marshal compares the folder for a look. The steps of the lead are
// told without it too.
const lookLongest = 30 * time.Second

// outcomeOf is what was done in a turn that still runs: what changed in the folder since it
// began, and the work that was ordered in it.
func (r *root) outcomeOf(id, turn string) conversation.Outcome {
	began := r.beganAt(id, turn)
	if began.IsZero() {
		return conversation.Outcome{Unseen: true}
	}
	out := conversation.Outcome{Unseen: true, Orders: r.ordersSince(id, began)}
	r.marks.Lock() // the mark of this turn can still be on its way
	defer r.marks.Unlock()
	ctx, end := context.WithTimeout(r.life, lookLongest)
	defer end()
	all, err := r.ownSources(ctx, id)
	at := slices.IndexFunc(all, func(s work.Source) bool { return s.Kind == "since" })
	if err != nil || at < 0 || all[at].At.Before(began) { // another turn's mark says nothing
		return out
	}
	if all[at].Empty {
		out.Unseen = false
		return out
	}
	diff, err := r.work.Changes(ctx, all[at])
	if err != nil {
		return out
	}
	if out.Unseen = false; len(diff.Files) == 0 {
		return out
	}
	out.Look, out.Changes = true, wordsOf(diff)
	return out
}

// beganAt is when a turn began, zero when it is not there. Its ID can be older: a message that
// waited has had it since it was written.
func (r *root) beganAt(id, turn string) time.Time {
	c, _ := r.conversation.Open(id)
	at := slices.IndexFunc(c.Turns, func(t conversation.Turn) bool { return t.ID == turn })
	if at < 0 {
		return time.Time{}
	}
	return c.Turns[at].Facts.Sent
}

// ordersSince are the title and the task of each run that this conversation has started since then.
func (r *root) ordersSince(id string, began time.Time) (orders []string) {
	runs, _ := r.work.SavedRuns()
	for _, k := range slices.Backward(runs) {
		if k.Conversation != id || k.Started.Before(began) {
			continue
		}
		if order := strings.TrimSpace(r.withoutForgotten(k.Task.Title + ": " + k.Task.Do)); order != "" {
			orders = append(orders, order)
		}
	}
	return orders
}

// wordsOf are changes as text: first every file, then the lines.
func wordsOf(d work.Diff) string {
	var files, lines strings.Builder
	for _, f := range d.Files {
		fmt.Fprintf(&files, "%s: %s, +%d -%d\n", f.Path, f.Change, f.Added, f.Removed)
		if f.Binary || len(f.Lines) == 0 {
			continue
		}
		fmt.Fprintf(&lines, "\n%s\n", f.Path)
		for _, l := range f.Lines {
			if sign := map[string]string{"added": "+ ", "removed": "- "}[l.Kind]; sign != "" {
				lines.WriteString(sign + l.Text + "\n")
			}
		}
	}
	return strings.TrimSpace(files.String() + lines.String())
}

// advised notes one exchange of the lead and its adviser, without its words: the last lines of
// the journal go into a report about a problem.
func (r *root) advised(e conversation.Exchange) error {
	what := map[conversation.ExchangeKind]string{
		conversation.ExchangeGuidance: "The adviser's guidance", conversation.ExchangeToAdviser: "The lead's part of the discussion",
		conversation.ExchangeAnswer: "The adviser's answer", conversation.ExchangeLook: "The adviser's look at the result",
		conversation.ExchangeRepair: "The lead's repair", conversation.ExchangeSecondLook: "The adviser's second look",
		conversation.ExchangeDirect: "The adviser's reply",
	}[e.Kind]
	became := map[conversation.ExchangeResult]string{
		conversation.ExchangeGuided: "it gave advice", conversation.ExchangeNothing: "it had nothing to add", conversation.ExchangeAnswered: "it answered",
		conversation.ExchangeAgreed: "it agreed", conversation.ExchangeObjected: "it objected", conversation.ExchangeNoVerdict: "it gave no verdict",
		conversation.ExchangeNotReached: "it was not reached", conversation.ExchangeStopped: "it was stopped",
		conversation.ExchangeAsked: "it asked the adviser", conversation.ExchangeWentOn: "it went on",
	}[e.Result]
	r.note("turn", fmt.Sprintf("%s (%s/%d): %s.", what, e.Turn, e.Number, became))
	return nil
}

// alone says that a message goes to the plan of the first tree, which the lead makes without its
// adviser. The want itself stays for plansTree. The conversation branch is locked meanwhile, so
// the folder is looked at only for a message that is wanted.
func (r *root) alone(m conversation.Message) bool {
	r.branches.mu.Lock()
	wanted := slices.ContainsFunc(r.branches.wants, func(w planWant) bool { return w.is(m.Conversation, m.Text) })
	r.branches.mu.Unlock()
	if !wanted || r.mapped == nil {
		return false
	}
	state, err := r.mapped.Tree()
	return err == nil && !state.Held
}
