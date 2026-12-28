package work

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/work/alive"
	"github.com/Zen1th53/marshal/internal/work/caches"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/language"
	"github.com/Zen1th53/marshal/internal/work/leftover"
	"github.com/Zen1th53/marshal/internal/work/ownership"
	"github.com/Zen1th53/marshal/internal/work/rework"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

const runKind = "work-run"

// kept is what the store has of a run.
type kept struct {
	joinFindings    TreeFindings
	joinUnclear     string
	WorkerUnclear   string
	WorkerBreaks    TreeFindings // findings already shown before choosing a connection
	FoundWith       string       // the commit of the user's branch that a merge was checked with when it found Run.Breaks; empty when the work has them by itself
	PriorFiles      []string     // paths named in earlier orders for this unmerged work
	TaskFiles       []string     // exact file list given to this worker
	PendingTree     *TreeChange  `json:",omitempty"` // combined result for the map after delivery
	JoinLock        string       // held by the Marshal preparing this connection
	JoinBase        string       // destination used for the detached connection
	JoinJob, Joined string       // choice generation and detached commit
	ConnectBranch   *bool        // nil while a connection is undecided
	BuiltOn         string       // the commit of the user's branch that Run.Builds is about
	JoinBuiltOn     string       // as BuiltOn for the connection, when it is not JoinBase
	Scope           TreeHead
	Owner           string // first run of the reservation, empty until admitted
	Run
	Top  string // the user's repository
	Sub  string // the project's folder in it
	Path string // the worker's folder
	Lock string // the file that the Marshal it runs in holds

	Choice     EngineChoice // as it was ordered; Run has the engine's name for the screen
	Terms      Terms        // as it was ordered
	Solve      []string     // files that had conflicts, which must have no marks when they are merged
	ReviewLock string       // as Lock, for the review that runs

	ComparisonFailed                bool
	ReviewID, ReviewTip, ReviewJoin string
	MergeChat                       bool
	MergeConversation               string // conversation waiting for a click in Tasks
	ReviewConversation              string // tool conversation for a merge after review
	PendingInto, PendingSource      string
	Checkout                        deliver.Checkout
	LocalBranch                     string // where an interrupted delivery was saving local files
	Refused                         bool   // its merge was refused once

	AskFindings, AskSolve bool // how it was sent back, for when it was stopped before it began

	Language language.Language // of the user's order
	Caches   bool              // its folder has caches that are to go
	Key      string            // names its session for the engine
	AfterRun string            // as it was ordered

	// When the words of the order were written, when this worker was ordered, and when the
	// review was that is kept in Run. Zero: not known.
	Said, Began, ReviewSaid time.Time `json:",omitzero"`

	Reviewed    ReviewOrder // the last review as it was ordered
	ReviewAgain bool        // it was cut off by the end of Marshal
	ReviewTries int         // how often it has gone on by itself

	// The user's branch as it was brought into this work, and the commit where the two
	// had parted; both empty when it never was.
	Met, Since string

	// The version whose conflict this work was to solve, and what of it is not here any more.
	Earlier, EarlierBase string `json:",omitempty"`
	Undone               string `json:",omitempty"`
	// The files of the connection that the version before this one had.
	Unjoined []string `json:",omitempty"`
}

func (k *kept) accepted(into string) {
	k.dropMergeWords()
	if k.PendingSource != "" {
		k.Commit = k.PendingSource
	}
	k.State, k.Into, k.Conflict, k.InTheWay = RunAccepted, into, nil, nil
	k.clearPending()
}

func (k *kept) clearPending() {
	k.PendingInto, k.PendingSource = "", ""
	k.Checkout = deliver.Checkout{}
	k.PendingTree = nil
}

// reconcile needs only the destination. Cleanup may have removed the source ref.
func (h *Head) reconcile(k kept) (kept, error) {
	unlock, lockErr := h.lockRecords()
	if lockErr != nil {
		return k, lockErr
	}
	defer unlock()
	h.records.Lock()
	defer h.records.Unlock()
	now, err := h.load(k.ID)
	if err != nil {
		return k, err
	}
	if now.PendingSource == "" {
		return now, nil
	}
	ctx := context.Background()
	git := deliver.Git(h.workers.Git)
	tip, err := deliver.Tip(ctx, git, now.Top, now.PendingInto)
	if err != nil {
		return now, err
	}
	_, _, code := git(ctx, now.Top, "merge-base", "--is-ancestor", now.PendingSource, tip)
	switch code {
	case 0:
		h.finishPending(ctx, &now)
		if err := h.save(now); err != nil {
			return k, err
		}
		return now, nil
	case 1:
		if c := now.Checkout; c.Folder != "" {
			if tip != c.Base {
				now.clearPending()
				now.Why = strings.TrimSpace(now.Why + " The destination changed after an interrupted merge. Check the branch and staged files.")
				if err := h.save(now); err != nil {
					return k, err
				}
				return now, nil
			}
			if !deliver.Has(ctx, git, now.Top, c.Base, c.Result) || !deliver.Has(ctx, git, now.Top, now.PendingSource, c.Result) {
				return now, errors.New("Git could not verify the saved merge result.")
			}
			done, err := c.Finish(ctx, git, now.PendingInto)
			if errors.Is(err, deliver.LeftFiles) {
				now.Why = strings.TrimSpace(now.Why + " " + err.Error())
			} else if err != nil {
				return now, err
			}
			if done {
				h.finishPending(ctx, &now)
			} else {
				now.clearPending()
			}
			if err := h.save(now); err != nil {
				return k, err
			}
		}
		return now, nil
	default:
		return now, errors.New("Git could not verify the interrupted merge.")
	}
}

// everyRun reads the runs as they are kept, with Newer. A run whose Marshal was cut off
// is ended here: what its worker made is put into its branch.
func (h *Head) everyRun() ([]kept, error) {
	records, err := h.needs.Store.List(runKind)
	if err != nil {
		return nil, errors.New("The list of runs could not be read.")
	}
	var all []kept
	for _, r := range records {
		var k kept
		if !decodeRun(r, r.Key, &k) {
			return nil, errors.New("A saved run is damaged. The list of runs could not be verified.")
		}
		if k.PendingSource != "" {
			k, err = h.reconcile(k)
			if err != nil {
				k.Why = err.Error() + " Check the destination branch before continuing."
			}
		}
		if h.lost(k) {
			k = h.settleLost(k)
		}
		if k.JoinJob != "" && k.Joined == "" && h.lostJoin(k) {
			_, err = h.clearUnfinishedJoin(&k)
			if err != nil {
				return nil, err
			}
		}
		if k.Reviewing && h.lostReview(k) {
			k = h.settleReview(k)
		}
		if k.State == RunStopped && k.Commit != "" && k.Files == 0 {
			k.Empty = true // one of an earlier version does not say so
		}
		all = append(all, k)
	}
	later := newer(all)
	for i := range all {
		all[i].Newer = later[all[i].ID]
	}
	return all, nil
}

// decision includes the review and replacement the user saw, but not transient
// progress or the local file list, which travels separately with the click.
func (k kept) decision() string {
	data, _ := json.Marshal([]any{k.ID, k.State, k.Branch, k.Commit, k.Into, k.Newer, k.Next, k.ReviewID, k.Reviewing, k.ReviewTip, k.ReviewJoin, k.ConnectBranch, k.JoinJob, k.Joined, k.Scope, k.PendingSource, k.LocalBranch, k.Check, k.WorkerBreaks, k.Breaks, k.Unclear, k.Join, k.unbuilt()})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// Runs returns every run, the newest first. To know what of the user stands in the way of
// a merge it asks git, which takes a moment, so read SavedRuns where that does not matter.
func (h *Head) Runs() ([]Run, error) { return h.runs(true) }

// SavedRuns is Runs without a look into the user's folder. InTheWay is then what the last
// Accept was refused for, and Why does not tell of changes that no click settles.
func (h *Head) SavedRuns() ([]Run, error) { return h.runs(false) }

func (h *Head) runs(look bool) ([]Run, error) {
	all, err := h.everyRun()
	if err != nil {
		return nil, err
	}
	for i := range all {
		if l := all[i].Limit; l != nil && !l.Until.IsZero() && l.Until.Before(time.Now()) {
			all[i].Why = limitOver // its own sentence names an hour that is past
		}
	}
	if look {
		h.ownInWay(all)
	}
	runs := []Run{}
	for _, k := range all {
		if k.LocalBranch != "" {
			k.Why = strings.TrimSpace(k.Why + " Marshal started saving your local changes. Check the files, staging and branch " + k.LocalBranch + " before continuing.")
		}
		k.Decision = k.decision()
		if refusal := k.failedJoin(); refusal != nil {
			k.Join = nil
			k.clearJoin()
			k.Why = refusal.Error()
		}
		k.CanUndoJoin = k.ConnectBranch != nil && k.State != RunAccepted && k.State != RunDeclined
		k.connecting = k.CanUndoJoin && k.JoinJob != "" && k.Joined == ""
		h.live(&k.Run)
		if len(k.Join) > 0 && k.ConnectBranch == nil && k.State == RunFinished && k.Newer == "" && !k.Empty && len(k.Breaks) == 0 {
			k.Connection = &Connection{Question: "Connect the branch?", Connect: "Connect the branch", Separate: "Keep separate"}
		}
		k.Why = strings.TrimSpace(k.whyUnbuilt() + " " + k.waitsToConnect())
		if c := k.Connected; c != nil && k.State == RunFinished && k.Newer == "" && !k.connecting {
			k.Why = strings.TrimSpace(k.Why + " " + c.words(k.Into))
		}
		k.Ordered = k.Choice
		if k.Newer == "" && (k.State == RunFinished || k.State == RunStopped || k.State == RunFailed) {
			if k.ComparisonFailed {
				k.Why = strings.TrimSpace(k.Why + " " + incomplete)
			}
			k.Why = strings.TrimSpace(k.Why + " " + droppedWords(k.Dropped, k.Into))
			k.Why = strings.TrimSpace(k.Why + " " + k.Undone + " " + k.unjoinedWords())
			if k.State != RunFailed { // that has a reason of its own, mostly the same one
				k.Why = strings.TrimSpace(k.Why + " " + triedWords(all, k.ID))
			}
		}
		if k.State == RunDeclined {
			k.Why = strings.TrimSpace(k.Why + " " + k.Folder)
		}
		k.Wants = wanted(all, k)
		if len(k.Breaks) > 0 && k.Wants == WantsWord {
			k.Repair = &RepairChoice{Accept: "Accept", Fix: "Fix again", Decline: "Decline"}
		}
		k.Reopens = k.State != Running && k.State != RunAccepted && k.reopens()
		k.said, k.began, k.reviewSaid = k.Said, k.Began, k.ReviewSaid
		runs = append(runs, k.Run)
	}
	sort.SliceStable(runs, func(a, b int) bool { return runs[a].Started.After(runs[b].Started) })
	return runs, nil
}

const limitOver = "A usage limit was reached while this worker was at it. It should be free again by now."

// triedWords says why the last worker that was to go on with a run did not come to its
// end, or that the user has declined its work. It is empty when there was none, or when the
// user has stopped it.
func triedWords(all []kept, run string) string {
	var last kept
	for _, k := range all {
		if k.From == run && k.Started.After(last.Started) {
			last = k
		}
	}
	switch {
	case last.State == RunDeclined && last.Branch != "":
		return "The version after it was declined, so this one counts again."
	case last.Why == "" || last.Why == stoppedBefore || last.Why == saidNo:
	case last.State == RunFailed:
		return "The last try to go on with it failed: " + last.Why
	case last.State == RunStopped:
		return "The last try to go on with it was cut off: " + last.Why
	}
	return ""
}

// Watch streams a run from its start on, also while others watch it. When ctx
// ends only the watching ends. ok is false for a run of an earlier start of
// Marshal; its Report tells what the worker wrote.
func (h *Head) Watch(ctx context.Context, run string) (events <-chan Event, ok bool) {
	j := h.job(run)
	if j == nil {
		return nil, false
	}
	return j.watch(ctx, false), true
}

// live fills in what is known of a run only while it runs here.
func (h *Head) live(r *Run) {
	j := h.job(r.ID)
	if j == nil || r.State != Running {
		return
	}
	r.Mode = cmp.Or(h.modeOf(j), r.Mode)
	j.mu.Lock()
	defer j.mu.Unlock()
	r.Waits, r.Silent, r.Still, r.Talk, r.Paused = j.waits, j.silent, j.still, j.talk, j.paused
	r.Asks = j.terms.ask && !j.agreed
	if j.paused {
		r.Waits = pausedWords
	}
	if len(j.asked) > 0 {
		q := j.asked[0]
		r.Question = &q
	}
}

func (h *Head) lostJoin(k kept) bool {
	h.mu.Lock()
	mine := k.JoinLock == h.lock
	h.mu.Unlock()
	if !mine {
		return !alive.Held(k.JoinLock)
	}
	j := h.job(k.JoinJob)
	if j == nil {
		return true
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.ended
}

// lostReview reports whether a run is saved as being reviewed and nobody does it.
func (h *Head) lostReview(k kept) bool {
	h.mu.Lock()
	mine := k.ReviewLock == h.lock
	h.mu.Unlock()
	if !mine {
		return !alive.Held(k.ReviewLock)
	}
	for _, j := range h.running() {
		if j.what == "review" && j.run == k.ID && (k.ReviewID == "" || k.ReviewID == j.id) {
			return false
		}
	}
	return true
}

func (h *Head) settleReview(k kept) kept {
	settled := false
	err := h.change(k.ID, func(now *kept) {
		if now.Reviewing && now.ReviewLock == k.ReviewLock && h.lostReview(*now) {
			now.Reviewing, now.ReviewWhy = false, "Marshal was closed while the review was running."
			now.ReviewAgain = now.ReviewTries == 0
			now.endMergeOrder()
			settled = true
		}
		k = *now
	})
	if settled && err == nil {
		h.happened(about{what: "review", run: k.ID, title: k.Task.Title, chat: true}, closedWords)
	}
	return k
}

func (h *Head) load(id string) (kept, error) {
	var k kept
	r, found, err := h.needs.Store.Load(runKind, id)
	if err != nil || (found && !decodeRun(r, id, &k)) {
		return kept{}, errors.New("This run could not be read.")
	}
	if !found {
		return k, errors.New("This run is not there any more.")
	}
	return k, nil
}

func (h *Head) save(k kept) error {
	data, err := json.Marshal(k)
	if err == nil {
		err = h.put(Record{Kind: runKind, Key: k.ID, Time: k.Started, Data: data})
	}
	if err != nil {
		return errors.New("The run could not be saved.")
	}
	return nil
}

func decodeRun(r Record, id string, k *kept) bool {
	if json.Unmarshal(r.Data, k) != nil || id == "" || k.ID != id || k.From == id {
		return false
	}
	if (k.PendingInto == "") != (k.PendingSource == "") {
		return false
	}
	if k.Checkout.Folder != "" && (k.PendingSource == "" || k.Checkout.Base == "" || k.Checkout.Result == "") {
		return false
	}
	switch k.State {
	case Running, RunFinished, RunStopped, RunFailed, RunAccepted, RunDeclined:
		return true
	}
	return false
}

// Run updates can occur inside a delivery or during a read of the list.
// Use a separate lock so neither operation needs to retake the project lock.
func (h *Head) lockRecords() (func(), error) {
	if h.needs.Folder == "" {
		return func() {}, nil
	}
	project := filepath.Clean(h.needs.Folder)
	if real, err := filepath.EvalSymlinks(project); err == nil {
		project = real
	}
	path := filepath.Join(h.needs.WorkersFolder, "records", fmt.Sprintf("%x", sha256.Sum256([]byte(project))))
	if os.MkdirAll(path, 0700) == nil {
		if unlock, err := ownership.Lock(path); err == nil {
			return unlock, nil
		}
	}
	return nil, errors.New("Marshal could not lock the saved runs for an update.")
}

// change reads a run, changes it and saves it, as one step.
func (h *Head) change(id string, how func(*kept)) error {
	return h.updateRun(id, func(k *kept) error {
		how(k)
		return nil
	})
}

func (h *Head) updateRun(id string, how func(*kept) error) error {
	unlock, lockErr := h.lockRecords()
	if lockErr != nil {
		return lockErr
	}
	defer unlock()
	h.records.Lock()
	defer h.records.Unlock()
	k, err := h.load(id)
	if err != nil {
		return err
	}
	if err := how(&k); err != nil {
		return err
	}
	return h.save(k)
}

// ended loads a run that a reviewer or the user can look at.
func (h *Head) ended(id string) (kept, error) {
	k, err := h.load(id)
	if err == nil && k.PendingSource != "" {
		k, err = h.reconcile(k)
	}
	if err == nil && h.lost(k) {
		k = h.settleLost(k)
	}
	if err == nil && k.State == Running {
		if k.Why != "" && h.lost(k) {
			err = errors.New(k.Why)
		} else {
			err = errors.New("This worker is still running.")
		}
	}
	if err == nil && k.Branch == "" {
		err = errors.New("This worker never started, so there is no work to look at.")
	}
	return k, err
}

// lost reports whether a run is saved as running and no Marshal runs it.
func (h *Head) lost(k kept) bool {
	if k.State != Running {
		return false
	}
	h.mu.Lock()
	mine := k.Lock == h.lock
	h.mu.Unlock()
	if mine {
		if j := h.job(k.ID); j != nil {
			j.mu.Lock()
			defer j.mu.Unlock()
			return j.ended
		}
		return true
	}
	return !alive.Held(k.Lock)
}

// hold takes the lock that tells other Marshals that the runs of this one live.
func (h *Head) hold() (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lock == "" {
		path := filepath.Join(h.needs.WorkersFolder, "alive", newID())
		release, err := alive.Hold(path)
		if err != nil {
			return "", errors.New("A worker cannot start, because Marshal cannot write to " + h.needs.WorkersFolder + ".")
		}
		h.lock, h.release = path, release
	}
	return h.lock, nil
}

// settleLost ends a run whose Marshal is gone, and tells of its end, which nobody else
// could.
func (h *Head) settleLost(k kept) kept {
	k, settled := h.settle(k)
	if settled {
		a := about{what: "build", run: k.ID, title: k.Task.Title, chat: true}
		h.note(k.ID, a, closedWords)
		h.tell(a, closedWords)
	}
	return k
}

func (h *Head) settle(k kept) (_ kept, settled bool) {
	unlock, lockErr := h.lockRecords()
	if lockErr != nil {
		k.Why = lockErr.Error()
		return k, false
	}
	defer unlock()
	h.records.Lock()
	defer h.records.Unlock()
	now, err := h.load(k.ID)
	if err != nil {
		k.Why = err.Error()
		return k, false
	}
	if !h.lost(now) {
		return now, false // it ended in between
	}
	if j := h.job(now.ID); j != nil {
		j.mu.Lock()
		final := j.final
		j.mu.Unlock()
		if final != nil {
			if h.save(*final) != nil {
				now.Why = "The worker ended, but its result could not be saved."
				return now, false
			}
			j.mu.Lock()
			j.final = nil
			j.mu.Unlock()
			return *final, false
		}
	}
	k = now
	k.State, k.Ended, k.Closed = RunStopped, time.Now(), true
	k.Why = "Marshal was closed while this worker was running."
	if k.Path != "" && !h.workers.Owns(context.Background(), k.folder()) {
		if !leftover.There(k.Path) || k.From != "" && h.previousFolder(k) {
			k.Path = ""
		} else {
			k.Why += " Git could not verify the worker branch in " + k.Path + ". The folder was left in place."
		}
		if _, err := deliver.Tip(context.Background(), deliver.Git(h.workers.Git), k.Top, k.Branch); err != nil {
			k.Branch = ""
		}
	} else if k.Path != "" {
		if k.From != "" {
			if old, err := h.load(k.From); err == nil && old.Path == k.Path {
				old.Path = ""
				_ = h.save(old)
			}
		}
		if k.AskSolve {
			paths, err := rework.Unmerged(context.Background(), rework.Git(h.workers.Git), k.Path)
			if err != nil {
				now.Why = err.Error()
				return now, false
			}
			if len(paths) > 0 {
				now.Solve = append(now.Solve, paths...)
				sort.Strings(now.Solve)
				now.Solve = slices.Compact(now.Solve)
				if err := h.save(now); err != nil {
					now.Why = err.Error()
					return now, false
				}
				k.Solve = now.Solve
			}
		}
		if k.Caches {
			caches.Drop(k.folder().In(k.Sub))
		}
		if err := h.workers.Settle(context.Background(), k.folder(), k.Task.Title); err != nil {
			k.Why += " " + settleError(context.Background(), k.Path, err).Error()
		}
		_ = h.unsign(context.Background(), k) // when it fails, Accept tries it again and says so
		h.measure(context.Background(), &k)
		if k.Owner != "" {
			if _, err := h.checkedTree(context.Background(), &k, k.Base, k.Commit, false); err != nil {
				k.Why += " " + err.Error()
			}
		}
		k.Dropped, k.ComparisonFailed = h.missing(context.Background(), k)
	}
	if err := h.save(k); err != nil {
		now.Why = err.Error()
		return now, false
	}
	return k, true
}

func (h *Head) previousFolder(k kept) bool {
	old, err := h.load(k.From)
	return err == nil && old.Path == k.Path
}

func (k kept) folder() workers.Folder { return workers.Folder{Path: k.Path, Branch: k.Branch} }
