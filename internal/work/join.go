package work

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/plain"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

const repairFirst = "In Tasks, choose Go on to send the work back for repair, or choose Decline."

func (k kept) needsRepair() bool {
	return k.State == RunFailed && (len(k.Join) > 0 || k.Scope.Folder != "" && strings.Contains(k.Why, "lies outside "+k.Scope.Folder+","))
}

func (k kept) failedJoin() error {
	if k.needsRepair() {
		return errors.New(strings.TrimSpace(k.Why + " " + repairFirst))
	}
	return nil
}

// A connection can only repair findings introduced by its own edits.
func (k kept) connectionBreaks(all TreeFindings) TreeFindings {
	return slices.DeleteFunc(slices.Clone(all), func(b TreeBreak) bool { return slices.Contains(k.WorkerBreaks, b) })
}

// JoinTreeAt starts a connection only for the Run.Decision shown by the window.
func (h *Head) JoinTreeAt(ctx context.Context, run, decision string) <-chan Event {
	return h.joinAt(ctx, run, decision, "")
}

func (h *Head) joinAt(ctx context.Context, run, decision, repair string) <-chan Event {
	if decision == "" {
		return refuse(staleDecision.Error())
	}
	k, err := h.ended(run)
	if err != nil {
		return refuse(err.Error())
	}
	if k.decision() != decision {
		return refuse(staleDecision.Error())
	}
	if k.State == RunFailed {
		return refuse(repairFirst)
	}
	if repair != "" {
		if k.Joined == "" || len(k.Breaks) == 0 {
			return refuse(staleDecision.Error())
		}
	} else if len(k.Breaks) > 0 || k.JoinJob != "" || k.ConnectBranch != nil && !*k.ConnectBranch {
		return refuse(staleDecision.Error())
	}
	if k.Empty || k.State != RunFinished || len(k.Join) == 0 || k.Commit == "" || k.Scope.Folder == "" {
		return refuse("There is no branch waiting to be connected.")
	}
	j, err := h.beginJoin(ctx, k, repair, false)
	if err != nil {
		return refuse(err.Error())
	}
	return j.watch(ctx, true)
}

// beginJoin makes a connection. again is one that Marshal makes by itself, after an Accept found that
// the destination had changed.
func (h *Head) beginJoin(ctx context.Context, k kept, repair string, again bool) (*job, error) {
	return h.begin(ctx, about{what: "join", run: k.ID, title: k.Task.Title, terms: k.Terms.in(k.Mode)}, func(ctx context.Context, j *job) Event {
		lock, err := h.hold()
		if err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		k.JoinLock = lock
		if err := h.setJoin(k, j.id, ""); err != nil {
			return Event{Kind: Failed, Text: err.Error()}
		}
		if repair != "" {
			k.clearJoin()
			k.JoinLock = lock
		}
		k.Connected = nil
		k.JoinJob, k.ConnectBranch = j.id, new(true)
		joined, last := h.prepareJoin(ctx, j, &k, repair)
		if ctx.Err() != nil {
			joined = ""
			last = Event{Kind: Finished, Stopped: true}
		}
		id := j.id
		if joined == "" {
			id = ""
			said := ""
			if k.Connected != nil {
				said = k.Connected.Said
			}
			k.Connected = nil
			if last.Kind == Failed {
				k.Connected = &Connected{Failed: last.Text, Said: said}
			}
		}
		if k.Connected != nil {
			k.Connected.Again = again
		}
		if err := h.setJoin(k, id, joined); err != nil {
			withdrawn, clearErr := h.clearUnfinishedJoin(&k)
			if clearErr != nil {
				return Event{Kind: Failed, Text: clearErr.Error()}
			}
			if withdrawn && errors.Is(err, staleDecision) {
				return Event{Kind: Finished, Stopped: true}
			}
			return Event{Kind: Failed, Text: err.Error()}
		}
		return last
	})
}

// UndoJoin reopens either choice. An outstanding reply can no longer publish.
func (h *Head) UndoJoin(run, decision string) error {
	var job string
	err := h.changeChoice(run, decision, func(k *kept) error {
		if k.ConnectBranch == nil {
			return staleDecision
		}
		job = k.JoinJob
		k.clearJoin()
		return nil
	})
	if err == nil && job != "" {
		h.Stop(job)
	}
	return err
}

func (h *Head) clearUnfinishedJoin(k *kept) (withdrawn bool, err error) {
	err = h.change(k.ID, func(now *kept) {
		withdrawn = now.JoinJob != k.JoinJob || now.State == RunDeclined || now.State == RunAccepted
		if now.JoinJob == k.JoinJob && now.Joined == "" {
			now.clearJoin()
		}
		*k = *now
	})
	return withdrawn, err
}

func (k *kept) clearJoin() {
	if k.Joined != "" {
		k.Breaks, k.Unclear, k.WorkerUnclear = nil, k.WorkerUnclear, ""
		k.Check = nil
	}
	k.JoinLock = ""
	k.JoinJob, k.Joined, k.JoinBase, k.JoinBuiltOn, k.ConnectBranch, k.Connected = "", "", "", "", nil, nil
	k.checkReview()
}

// A review covers only the connection it examined.
func (k *kept) checkReview() {
	if k.Review == nil || k.ReviewJoin == k.Joined {
		return
	}
	k.Review, k.ReviewTip, k.ReviewJoin = nil, "", ""
	if !k.Reviewing {
		k.ReviewID = ""
	}
	k.ReviewWhy = "The review covered an earlier version of the work."
}

// A replacement is recorded on another run. Call under the project lock.
func (h *Head) checkReplacement(run string) error {
	all, err := h.everyRun()
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.ID == run && r.Newer != "" {
			return staleDecision
		}
	}
	return nil
}

func (h *Head) setJoin(k kept, jobID, result string) error {
	unlock, err := h.projectLock()
	if err != nil {
		return err
	}
	defer unlock()
	if jobID != "" {
		if err := h.checkReplacement(k.ID); err != nil {
			return err
		}
	}
	return h.updateRun(k.ID, func(now *kept) error {
		// The click checks the full decision. Publishing the same job can
		// cross a review, test result or follow-up update, but never an undo or a change of source or place.
		if k.JoinJob != "" && k.Joined == "" {
			k.Check, k.Next = now.Check, now.Next
			k.ReviewID, k.Reviewing, k.ReviewTip, k.ReviewJoin = now.ReviewID, now.Reviewing, now.ReviewTip, now.ReviewJoin
		}
		if now.decision() != k.decision() || now.State == RunAccepted || now.State == RunDeclined || now.PendingSource != "" {
			return staleDecision
		}
		if jobID == "" {
			now.clearJoin()
		} else {
			if now.Joined != "" && result == "" {
				now.clearJoin()
			}
			if now.Joined != result {
				now.Check = nil
			}
			if result != "" {
				now.WorkerUnclear = now.Unclear
				now.Breaks, now.Unclear = k.joinFindings, k.joinUnclear
			}
			now.JoinLock = k.JoinLock
			now.JoinBase, now.JoinBuiltOn = k.JoinBase, ""
			now.JoinJob, now.Joined, now.ConnectBranch = jobID, result, new(true)
			now.checkReview()
		}
		now.Connected = k.Connected
		return nil
	})
}

func (h *Head) prepareJoin(ctx context.Context, j *job, k *kept, repair string) (string, Event) {
	fail := func(err error) (string, Event) { return "", Event{Kind: Failed, Text: err.Error()} }
	held, _, err := h.tree()
	if err != nil {
		return fail(err)
	}
	if !held || h.needs.CheckTree == nil || h.needs.Engine.OpenFor == nil {
		return fail(errors.New("Marshal cannot check a connection here. You can keep the branch separate."))
	}
	choice, err := h.chosenFor(j, Worker, k.Choice)
	if err != nil {
		return fail(err)
	}
	git := h.workers.Git
	tip, err := deliver.Tip(ctx, deliver.Git(git), k.Top, k.Branch)
	if err != nil || tip != k.Commit {
		return fail(deliver.SourceChanged)
	}
	into, err := deliver.Into(ctx, deliver.Git(git), k.Top, k.Into)
	if err != nil {
		return fail(err)
	}
	k.JoinBase, err = deliver.Tip(ctx, deliver.Git(git), k.Top, into)
	if err != nil {
		return fail(err)
	}
	if k.JoinBase != k.Base {
		tip, err = deliver.Combine(ctx, deliver.Git(git), putFiles, k.Top, into, k.Branch, k.Task.Title, k.JoinBase, tip)
		if err != nil {
			return fail(err)
		}
	}
	h.folders.Lock()
	f, err := h.workers.Show(ctx, workers.Place{Top: k.Top, Sub: k.Sub}, j.id, tip)
	h.folders.Unlock()
	if f.Path != "" {
		defer func() {
			h.folders.Lock()
			defer h.folders.Unlock()
			h.workers.Drop(context.WithoutCancel(ctx), k.Top, f.Path)
		}()
	}
	if err != nil {
		return fail(err)
	}
	told, left, _ := h.forEngine(*k)
	where := "Git branch " + k.Branch
	if left {
		where = "the work" // the name of the branch has words of the order
		j.step("forgotten", workerNotTold, ActivityDone)
	}
	message := "Connect the branch at " + k.Scope.Folder + " to existing code. You are in a detached copy of " + where + ". Its cards and comments can still have instructions for its worker, for example not to write a file. They do not limit you. " + connect.Rule + " " + connect.Now + " Do not commit or switch branches. Apply these requests in order:\n" + strings.Join(told.Join, "\n")
	if choose := connect.Choose(f.Work, k.Scope.Folder, k.Join); choose != "" {
		message += "\n" + choose
	}
	if above := connect.Above(f.Work, k.Scope.Folder); above != "" {
		message += "\n" + above
	}
	main := h.destination(ctx, *k, j.id+"-main")
	var joined, broken string
	check := func() error {
		var err error
		connect.NameChild(f.Work, k.Scope.Folder)
		var left []string
		joined, left, err = connect.Save(ctx, connect.Git(git), f.Path, k.Sub, tip, k.Join)
		if err != nil {
			return err
		}
		let := connect.Asked{Requests: k.Join}
		err = h.checkJoin(ctx, *k, tip, joined, let)
		if others := (connect.Unasked{}); errors.As(err, &others) {
			var unsure bool
			var left []string
			allowed := j.mayChange()
			for _, file := range others.Files {
				if slices.Contains(allowed, file) {
					let.Allowed = append(let.Allowed, file)
				} else {
					left = append(left, file)
				}
			}
			if len(left) > 0 {
				var failed error
				if let.Also, unsure, failed = h.callers(ctx, j, *k, main, f.Path, tip, joined, left); failed != nil {
					return failed
				}
			}
			err = h.checkJoin(ctx, *k, tip, joined, let)
			if errors.As(err, &others) {
				others.Unsure = unsure
				others.Callers = h.leftBroken(ctx, j, *k, main, tip, others.Files)
				err = others
			}
		}
		if err != nil {
			return err
		}
		k.Connected, broken = h.builds(ctx, j, *k, main, tip, joined), ""
		k.Connected.Left, k.Connected.Also, k.Connected.Allowed = left, let.Also, let.Allowed
		if k.Connected.Built == CheckFailed {
			broken = k.Connected.Output
		}
		k.joinFindings = nil
		k.joinUnclear, err = h.needs.CheckTree(ctx, TreeChange{OrderedFiles: k.orderedFiles(), Scope: k.Scope, Repository: k.Top, Sub: k.Sub, Base: k.JoinBase, BeforeJoin: tip, Result: joined, Joining: true})
		if errors.As(err, &k.joinFindings) && len(k.joinFindings) > 0 {
			return nil
		}
		return err
	}
	if b := k.Builds; b != nil && b.State == CheckFailed {
		message += "\n" + workOrder + b.Output
	}
	if repair != "" {
		message += "\n" + repair
	} else {
		j.repair = func(string) string {
			err = check()
			if lost := (connect.Lost{}); errors.As(err, &lost) {
				joined, err = "", nil
				return lost.Error() + " Put it back and keep the new call beside it.\n" + message
			}
			findings := k.connectionBreaks(k.joinFindings)
			if err != nil || len(findings) == 0 && broken == "" {
				return ""
			}
			joined = ""
			var orders []string
			if len(findings) > 0 {
				orders = append(orders, j.repairOrder(findings))
			}
			if broken != "" {
				j.step("repair", "Sent back to be fixed: the project does not build with this connection", ActivityDone)
				orders = append(orders, buildOrder+broken)
			}
			return strings.Join(append(orders, message), "\n")
		}
	}
	said, last := h.converse(ctx, j, Worker, f.Work, choice, h.replyLanguage(told.Language), Message{Text: message})
	if last.Kind != Finished || last.Stopped || ctx.Err() != nil {
		return "", last
	}
	if err == nil && joined == "" {
		err = check()
	}
	said = shortened(plain.Text(strings.TrimSpace(afterReport(said)), h.named(f.Path, k.Sub)))
	if err != nil {
		k.Connected = &Connected{Said: said} // it can say why it did not do what was asked
		return fail(err)
	}
	k.Connected.Said = said
	if k.joinUnclear != "" {
		j.tell(Event{Kind: TextPiece, Text: "\n" + k.joinUnclear})
	}
	return joined, last
}

func (h *Head) checkJoin(ctx context.Context, k kept, before, after string, asked connect.Asked) error {
	return connect.Check(ctx, connect.Git(h.workers.Git), k.Top, k.Sub, k.Scope.Folder, before, after, asked)
}

// parentCard is the card above the branch of this work, in the repository.
func (k kept) parentCard() string { return k.Sub + path.Join(path.Dir(k.Scope.Folder), "node.json") }

func (h *Head) applyJoin(ctx context.Context, k kept, combined string) (string, error) {
	result, err := connect.Apply(ctx, connect.Git(h.workers.Git), k.Top, combined, k.Joined, k.parentCard())
	if errors.Is(err, connect.Conflict) {
		if saveErr := h.updateRun(k.ID, func(now *kept) error {
			if now.JoinJob != k.JoinJob || now.Joined != k.Joined {
				return staleDecision
			}
			now.clearJoin()
			return nil
		}); saveErr != nil {
			return "", saveErr
		}
	}
	if err != nil {
		return "", err
	}
	asked := connect.Asked{Requests: k.Join}
	if k.Connected != nil { // the user saw both on the card
		asked.Also, asked.Allowed = k.Connected.Also, k.Connected.Allowed
	}
	return result, h.checkJoin(ctx, k, combined, result, asked)
}
