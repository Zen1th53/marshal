package work

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/git"
	"github.com/Zen1th53/marshal/internal/work/rework"
)

// FixAgain sends the displayed tree findings and optional words for one more turn.
func (h *Head) FixAgain(ctx context.Context, run, decision, note string) <-chan Event {
	if decision == "" {
		return refuse(staleDecision.Error())
	}
	if k, err := h.ended(run); err == nil && k.Joined != "" && len(k.Breaks) > 0 {
		if findings := k.connectionBreaks(k.Breaks); len(findings) > 0 {
			return h.joinAt(ctx, run, decision, "Fix these findings in the connection:\n"+findings.Error()+"\n"+note)
		}
	}
	return h.Rework(ctx, ReworkOrder{Run: run, decision: decision, Note: note, Same: true})
}

// Rework lets a new worker go on with the work of a run that has ended: with the
// user's words, with what a review found, after a stop, with another engine, or to
// solve the conflicts of a refused merge. It is a run of its own with a branch of
// its own, so the earlier state stays; Run.From and Run.Next join the two. Its
// Diff shows the whole work. When it is merged, the earlier runs are too.
func (h *Head) Rework(ctx context.Context, o ReworkOrder) <-chan Event {
	j, err := h.newRework(ctx, o, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

func (h *Head) newRework(ctx context.Context, o ReworkOrder, chat bool) (*job, error) {
	return h.retry(ctx, o, chat, map[string]bool{})
}

func (h *Head) retry(ctx context.Context, o ReworkOrder, chat bool, seen map[string]bool) (*job, error) {
	if seen[o.Run] {
		return nil, errors.New("The saved work refers back to itself and cannot be resumed.")
	}
	seen[o.Run] = true
	k, err := h.load(o.Run)
	if err == nil && (k.Branch != "" || k.State == Running) {
		k, err = h.ended(o.Run)
	}
	if err != nil {
		return nil, err
	}
	if o.decision != "" {
		if k.FoundWith != "" && len(k.Breaks) > 0 && k.Joined == "" {
			o.Solve = true // the worker cannot put right what it does not see
		}
		if k.decision() != o.decision || len(k.Breaks) == 0 || k.State == RunAccepted || k.State == RunDeclined || k.PendingSource != "" {
			return nil, staleDecision
		}
		k.Decision = o.decision
	}
	if o.Engine.Engine == "" {
		model, effort := o.Engine.Model, o.Engine.Effort
		if o.Engine = k.Choice; model != "" {
			o.Engine.Model, o.Engine.Effort = model, ""
		}
		if effort != "" {
			o.Engine.Effort = effort
		}
	}
	if o.Account == "" && o.Engine.Engine == k.Choice.Engine {
		o.Account = k.Account
	}
	if !o.Terms.Exact && o.Engine.Engine == k.Choice.Engine {
		o.Terms.Exact, o.Terms.Mode = k.Terms.Exact, cmp.Or(k.Mode, k.Terms.Mode) // it stays as it was
	}
	o.Terms = o.Terms.in(o.Mode)
	o.Terms.conversation = cmp.Or(k.Conversation, o.Terms.conversation)
	if k.Branch == "" && k.From != "" {
		// It was to go on with earlier work and never began, so that is still to do.
		o.Mode = o.Terms.Mode // not that of the run before
		told, _, _ := h.forEngine(k)
		o.Run, o.Note = k.From, cmp.Or(strings.TrimSpace(o.Note), told.Note)
		o.Findings, o.Solve = o.Findings || k.AskFindings, o.Solve || k.AskSolve
		return h.retry(ctx, o, chat, seen)
	}
	order := BuildOrder{Origin: k.Origin, Task: k.Task, Engine: o.Engine, NotBefore: o.NotBefore, Then: o.Then, Talk: o.Talk, Terms: o.Terms, said: k.Said, same: o.Same, account: o.Account}
	if k.Said.IsZero() { // not known, and surely not now
		order.said = time.Unix(0, 0).UTC()
	}
	if k.State == RunStopped {
		order.AfterRun = k.AfterRun // else what it waited for will not come any more
	}
	if k.Branch == "" { // it never started, so there is nothing to go on from
		return h.newBuild(ctx, order, chat)
	}
	note := strings.TrimSpace(o.Note)
	merged := k.State == RunAccepted
	words, _, _ := h.forEngine(k)
	told := rework.Told{Merged: merged, CutOff: !merged && (k.State == RunStopped || k.State == RunFailed), Report: words.Report, Note: note}
	if k.needsRepair() {
		told.Refusal = cmp.Or(words.Why, h.refusedAnyhow())
	}
	if !merged && len(k.Breaks) > 0 {
		told.Findings = []string{k.Breaks.Error()}
	}
	if o.Findings {
		told.Findings = append(told.Findings, found(words.Run)...)
		if len(told.Findings) == 0 && note == "" {
			return nil, errors.New("Neither a review nor the tests have found anything wrong with this work.")
		}
	}
	if marked, check := rework.Marked(ctx, git.Run, k.Top, "refs/heads/"+k.Branch, k.Solve); check != nil && !merged {
		return nil, check
	} else if len(marked) > 0 && !merged {
		told.Findings = append(told.Findings, marksLeft(marked))
	}
	if merged && note == "" && len(told.Findings) == 0 {
		return nil, errors.New("This work is already in your branch " + k.Into + ". Write what is still wanted, and a worker goes on from there.")
	}
	return h.newWorker(ctx, order, &k, told, o.Solve, chat)
}

// found is what was found wrong with a run, one line for each.
func found(r Run) []string {
	var all []string
	if r.Review != nil {
		for _, f := range r.Review.Findings {
			line := f.Wrong
			if f.Place != "" {
				line = f.Place + ": " + line
			}
			if f.Serious != "" {
				line += " (" + f.Serious + ")"
			}
			all = append(all, line)
		}
	}
	if c := r.Check; c != nil && c.State == CheckFailed {
		output := c.Output
		if len(output) > 4000 {
			output = "…" + strings.ToValidUTF8(output[len(output)-4000:], "")
		}
		all = append(all, "The tests fail. The command was: "+c.Command+"\nIt printed at the end:\n"+output)
	}
	return all
}

// follow does what was ordered to come after a worker that finished.
func (h *Head) follow(run, tip string, then Then, chat bool) {
	if !then.Review {
		h.mergeAfter(run, &Review{}, chat, approval{tip: tip})
		return
	}
	h.followed(run, "A review follows by itself.")
	j, err := h.newReview(context.Background(), ReviewOrder{Run: run, Engine: then.Reviewer, Merge: then.Merge, Terms: then.Terms}, chat)
	if err != nil {
		h.followed(run, "The review did not start: "+err.Error())
		return
	}
	<-j.done
	if !then.Merge {
		h.followed(run, "")
	}
}

// mergeAfter reports whether the work is ready for the user to accept.
func (h *Head) mergeAfter(run string, r *Review, chat bool, approved approval) {
	switch {
	case r == nil:
		h.followed(run, "It was not merged, because the review did not come to its end.")
	case len(r.Findings) > 0:
		h.followed(run, fmt.Sprintf("It was not merged, because the review found something (%d).", len(r.Findings)))
	default:
		k, err := h.ended(run)
		if err == nil {
			err = approved.check(k)
		}
		if err == nil {
			err = k.failedJoin()
		}
		conversation := k.Conversation
		if approved.review != "" {
			conversation = k.ReviewConversation
		}
		if err != nil {
			h.followed(run, err.Error())
			h.happened(about{what: "merge", run: run, title: k.Task.Title, chat: chat, terms: Terms{conversation: conversation}}, "failed: "+err.Error())
			return
		}
		_ = h.requestMerge(k.Run, conversation, chat)
	}
}

const acceptInTasks = "Choose Accept in Tasks to merge this work."

// mergeOrderEnded is told with work whose review the end of Marshal cut off.
const mergeOrderEnded = "Marshal was closed during the review, so your earlier order to merge no longer counts. Nothing is merged until you choose Accept in Tasks."

// endMergeOrder ends an order to merge after a review that was cut off. The review can
// run again, but only a new click merges the work.
func (k *kept) endMergeOrder() {
	if k.Reviewed.Merge {
		k.Reviewed.Merge = false
		k.Follow = mergeOrderEnded
	}
}

// dropMergeWords takes away what is said of a merge once the user has decided.
func (k *kept) dropMergeWords() {
	if k.Follow == acceptInTasks || k.Follow == mergeOrderEnded {
		k.Follow = ""
	}
}

func (h *Head) requestMerge(r Run, conversation string, chat bool) error {
	return h.updateRun(r.ID, func(k *kept) error {
		if k.State != r.State || k.Commit != r.Commit {
			return staleDecision
		}
		k.MergeChat = chat
		k.MergeConversation = conversation
		k.Follow = acceptInTasks
		return nil
	})
}

type approval struct{ review, tip string }

func (a approval) check(k kept) error {
	switch {
	case k.State == RunDeclined || k.Newer != "" || k.Reviewing || k.ReviewID != a.review:
		return errors.New("The work changed. Check the latest version in Tasks.")
	case k.ComparisonFailed || k.Met != "" && a.tip != k.Commit:
		return errors.New(incomplete)
	case len(k.Dropped) > 0:
		return errors.New("This work would remove lines from your branch. Review the changes before accepting it.")
	case a.tip == "":
		return errors.New("Git could not verify the work to merge.")
	}
	return nil
}

func (h *Head) followed(run, sentence string) {
	_ = h.change(run, func(k *kept) { k.Follow = sentence }) // else only the sentence is missing
}
