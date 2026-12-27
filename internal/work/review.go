package work

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/plain"
	"github.com/Zen1th53/marshal/internal/work/review"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

// Review lets a new engine session look at the work of a run. It gets the task
// and the diff and nothing of what the worker said. When the stream ends with
// Finished and was not stopped, the findings are in the run's Review; otherwise
// the run's ReviewWhy says why there is none.
func (h *Head) Review(ctx context.Context, o ReviewOrder) <-chan Event {
	j, err := h.newReview(ctx, o, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

func (h *Head) newReview(ctx context.Context, o ReviewOrder, chat bool) (*job, error) {
	return h.reviewRun(ctx, o, chat, 0)
}

// ResumeReviews starts the reviews of workers' work again that were cut off because
// Marshal was closed or killed, and says how many. An order to merge after such a
// review has ended; the user decides anew. Call it once after Connect, when the engines can be used. Each goes on by itself
// only once; a review that the user stopped stays stopped, and so does one of work that
// has been decided since. No window has its stream, so its Job has Chat set.
func (h *Head) ResumeReviews() (n int) {
	runs, _ := h.SavedRuns() // it also ends the reviews that were cut off
	for _, r := range runs {
		if !waitsForWord(r) || r.Reviewing {
			continue
		}
		var o ReviewOrder
		tries, mine := 0, false
		if h.change(r.ID, func(k *kept) {
			mine = k.ReviewAgain && !k.Reviewing
			k.ReviewAgain = false // so that no other Marshal takes it too
			k.endMergeOrder()
			o, tries = k.Reviewed, k.ReviewTries+1
			o.Terms.conversation = k.ReviewConversation
		}) != nil || !mine {
			continue
		}
		if _, err := h.reviewRun(context.Background(), o, true, tries); err != nil {
			_ = h.change(r.ID, func(k *kept) { k.ReviewAgain = true }) // Marshal is closing; the next start tries it
			continue
		}
		n++
	}
	return n
}

// reviewRun starts a review. tries is how often it has gone on by itself.
func (h *Head) reviewRun(ctx context.Context, o ReviewOrder, chat bool, tries int) (*job, error) {
	k, err := h.ended(o.Run)
	if err != nil {
		return nil, err
	}
	return h.begin(ctx, about{what: "review", run: k.ID, title: k.Task.Title, chat: chat, terms: o.Terms.in(o.Mode)}, func(ctx context.Context, j *job) Event {
		lock, err := h.hold()
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		unlock, err := h.lockWork()
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		started := false
		h.folders.Lock()
		err = h.change(k.ID, func(k *kept) {
			if k.Reviewing {
				return
			}
			started = true
			k.ReviewID = j.id
			k.ReviewConversation = o.Terms.conversation
			k.Reviewing, k.ReviewWhy, k.ReviewLock = true, "", lock
			k.Reviewed, k.ReviewAgain, k.ReviewTries = o, false, tries
			k.Reviewed.Run = k.ID
		})
		h.folders.Unlock()
		unlock()
		if err == nil && !started {
			return Event{Kind: Failed, Text: "This work is already being reviewed."}
		}
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		tip, err := deliver.Tip(context.WithoutCancel(ctx), deliver.Git(h.workers.Git), k.Top, k.Branch)
		var r *Review
		var last Event
		if err != nil {
			last = Event{Kind: Failed, Text: err.Error()}
		} else {
			reviewTip := tip
			if k.Joined != "" && tip == k.Commit {
				if k.JoinBase != "" {
					k.Base = k.JoinBase
				}
				reviewTip = k.Joined
			}
			r, last = h.review(ctx, j, k, o.Engine, reviewTip)
		}
		reviewJoin, closed := k.Joined, false
		err = h.change(k.ID, func(k *kept) {
			if k.ReviewID != j.id {
				return
			}
			k.Reviewing = false
			switch {
			case r != nil:
				k.Review, k.ReviewTip, k.ReviewJoin = r, tip, reviewJoin
				k.ReviewSaid = j.began.UTC().Round(0)
				k.checkReview()
			case last.Stopped:
				k.ReviewWhy = cmp.Or(j.why(), "The review was stopped.")
				if closed = j.why() != ""; closed { // only the end of Marshal gives a review a why
					k.ReviewAgain = tries == 0
					k.endMergeOrder()
				}
			default:
				k.ReviewWhy = last.Text
			}
		})
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		if o.Merge && !closed {
			j.then = func() { h.mergeAfter(k.ID, r, j.chat, approval{j.id, tip}) }
		}
		last.Review = r
		return last
	})
}

func (h *Head) review(ctx context.Context, j *job, k kept, choice EngineChoice, tip string) (*Review, Event) {
	spoken := k.Language
	if spoken == (language.Language{}) && !k.Brought { // a run of an earlier version
		spoken = h.languageOf(k.Task)
	}
	told, left, _ := h.forEngine(k)
	task, where := told.Task, "Git branch "+k.Branch
	if left {
		spoken.First, where = "", "the work" // the name of the branch has words of the order
		j.step("forgotten", reviewNotTold, ActivityDone)
	}
	if k.Scope.Folder != "" {
		task.Do += "\nReview " + where + " in this detached copy. Read the branch card in " + k.Scope.Folder + ". Files explicitly named in the order are in scope."
		files := k.orderedFiles()
		if left { // some of them can be other words of the order
			changed, _ := deliver.Names(ctx, deliver.Git(h.workers.Git), k.Top, k.Base, tip)
			files = slices.DeleteFunc(files, func(f string) bool {
				return !slices.Contains(k.TaskFiles, f) && !slices.Contains(changed, k.Sub+f)
			})
		}
		if len(files) > 0 {
			task.Do += "\nOrdered files: " + strings.Join(files, ", ")
		}
	}
	if tip == k.Joined && tip != "" {
		files, err := deliver.Names(ctx, deliver.Git(h.workers.Git), k.Top, tip+"^", tip)
		if err != nil {
			return nil, Event{Kind: Failed, Text: err.Error()}
		}
		task.Do += "\nMarshal made an authorized connection in the final commit. It changed " + strings.Join(files, ", ") +
			". Marshal made these edits to integrate the branch. Do not flag their location as a worker boundary violation. Check their behavior and imports, and enforce the worker boundary on earlier edits."
	}
	if len(k.Dropped) > 0 {
		task.Do += "\n(Beside the task: this work also takes out or rewrites these lines, which are in the user's branch. Say whether something of the user's is lost by that.\n- " + strings.Join(droppedLines(k.Dropped), "\n- ") + ")"
	}
	return h.look(ctx, j, k.Top, k.Sub, k.Base, tip, task, spoken, choice)
}

// look lets a new session look at what is between two commits. The review is nil
// when it did not come to its end.
func (h *Head) look(ctx context.Context, j *job, top, sub, from, to string, t Task, spoken language.Language, choice EngineChoice) (*Review, Event) {
	whole := context.WithoutCancel(ctx)
	fail := func(err error) (*Review, Event) { return nil, Event{Kind: Failed, Text: err.Error()} }
	choice, err := h.chosenFor(j, Reviewer, choice)
	if err != nil {
		return fail(err)
	}
	paths, err := deliver.Names(whole, deliver.Git(h.workers.Git), top, from, to)
	if err != nil {
		return fail(err)
	}
	if len(paths) == 0 {
		return nil, Event{Kind: Failed, Text: "Nothing was changed here, so there is nothing to review."}
	}
	// A patch that is too long to read is left to the reviewer, who can ask git.
	patch, err := deliver.Patch(whole, deliver.Git(h.workers.Git), top, from, to)
	if err != nil {
		patch = strings.Repeat(" ", review.TooLong+1)
	}

	// A folder of its own: whatever the reviewer does there reaches no branch.
	h.folders.Lock()
	folder, err := h.workers.Show(whole, workers.Place{Top: top, Sub: sub}, j.id, to)
	h.folders.Unlock()
	if err != nil {
		return fail(err)
	}
	defer func() {
		h.folders.Lock()
		defer h.folders.Unlock()
		h.workers.Drop(whole, top, folder.Path)
	}()

	j.named = h.named(folder.Path, sub)
	spoken = h.replyLanguage(spoken)
	text := review.Brief(spoken.Ask(), t.Title, t.Do, t.Done, patch, paths, "git diff "+from+" "+to)
	answer, last := h.converse(ctx, j, Reviewer, folder.Work, choice, spoken, Message{Text: text})
	if last.Kind == Failed || last.Stopped {
		return nil, last
	}
	if strings.TrimSpace(answer) == "" {
		return nil, Event{Kind: Failed, Text: "The reviewer ended without an answer."}
	}
	return h.found(answer, choice, last, j.named), last
}

// found reads a reviewer's answer.
func (h *Head) found(answer string, choice EngineChoice, last Event, named []plain.Folder) *Review {
	r := &Review{EngineID: choice.Engine, Engine: cmp.Or(last.Facts.Engine, choice.Engine), Model: cmp.Or(last.Facts.Model, choice.Model), At: time.Now()}
	r.Findings = findings(review.Read(answer), named)
	return r
}

// findings are what a reviewer found, without marks and without paths of its folder. Of
// nil it is nil.
func findings(all []review.Finding, named []plain.Folder) []Finding {
	if all == nil {
		return nil
	}
	list := make([]Finding, 0, len(all))
	for _, f := range all {
		list = append(list, Finding{Place: plain.Text(f.Place, named), Wrong: plain.Text(f.Wrong, named), Serious: f.Serious})
	}
	return list
}
