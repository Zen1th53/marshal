package work

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/deliver"
	"github.com/Zen1th53/marshal/internal/work/ownership"
	"github.com/Zen1th53/marshal/internal/work/prepare"
)

// TreeHead is one existing head returned by lookup. Head and Folder are
// canonical slash paths relative to the tree and project respectively.
// A dot names the root. Reference carries the complete pinned selection.
type TreeHead struct {
	Head, Folder      string
	Revision          int
	Digest, Reference string
}

// root reports whether the work is in the root of the tree itself. Its folder can have any name.
func (t TreeHead) root() bool { return t.Head == "." || t.Folder == "." }

// TreeBreak describes one violation and how the worker can repair it.
type TreeBreak struct {
	File      string
	Line      int
	Rule, Fix string
}

func (b TreeBreak) String() string {
	return fmt.Sprintf("%s, line %d %s", b.File, b.Line, b.Rule)
}

// TreeFindings is the complete set of rule breaks from CheckTree.
type TreeFindings []TreeBreak

func (f TreeFindings) Error() string {
	var lines []string
	for _, b := range f {
		lines = append(lines, b.String()+" "+b.Fix)
	}
	return strings.Join(lines, "\n")
}

func (j *job) repairOrder(findings TreeFindings) string {
	j.step("repair", "Sent back to be fixed: "+findings[0].String(), ActivityDone)
	return "Fix these tree violations in your work.\n" + findings.Error()
}

// TreeChange compares two immutable snapshots in Repository. At delivery
// Base is the current target and Result is the proposed combined commit.
type TreeChange struct {
	Scope                         TreeHead
	Repository, Sub, Base, Result string
	Joining                       bool
	// BeforeJoin is the combined commit before shared edits. Check the
	// worker boundary up to this commit and approved edits after it.
	BeforeJoin   string
	OrderedFiles []string // project paths, with a trailing slash for named folders
}

var placeChanged = errors.New("This place changed. Choose it again.")

func (h *Head) tree() (bool, string, error) {
	if h.needs.Tree == nil {
		return false, "", nil
	}
	return h.needs.Tree()
}

func (h *Head) resolve(ctx context.Context, t Task) (TreeHead, error) {
	if h.needs.Resolve == nil || h.needs.OpenWorker == nil || h.needs.CheckTree == nil {
		return TreeHead{}, errors.New("Marshal cannot start a checked worker in this project yet.")
	}
	b, err := h.needs.Resolve(ctx, t)
	if err != nil {
		return TreeHead{}, err
	}
	if !ownership.Valid(b.Head) || !ownership.Valid(b.Folder) || b.Revision < 1 || b.Digest == "" || b.Reference == "" ||
		t.Head != "" && b.Head != t.Head || t.Reference != "" && b.Reference != t.Reference {
		return TreeHead{}, placeChanged
	}
	return b, nil
}

func (h *Head) workerInstruction(b TreeHead, files []string) string {
	card := path.Join(b.Folder, "node.json")
	scope := ""
	if describe := h.needs.BranchProtocol; describe != nil {
		scope = describe(b.Folder, card, files)
	} else {
		scope = fmt.Sprintf("Your branch starts at %s. Folder: %s. Card: %s. Ordered files: %s.", b.Head, b.Folder, card, strings.Join(files, ", "))
	}
	in := "in your folder"
	if b.root() {
		in = "directly " + in
	}
	return scope + " A file that is " + in + " is yours: edit it yourself instead of asking for it, because nobody else does." + "\n" + h.ownCheck() + " Request only connections still needed after your edits. A new request takes the place of all earlier ones for the same file, so name everything that is still to be done there. Report each needed connection edit on a separate line beginning with Join: followed by the exact project-relative file path, a space and the change. Enclose paths containing spaces or root files without an extension in backticks. If no connection is needed, write Join: none needed."
}

// ownCheck asks a worker for the tree check only where one can say something.
func (h *Head) ownCheck() string {
	if h.canCheckTree() {
		return "Run the tree check and report what you could not verify."
	}
	return "Marshal checks the tree after you finish, so run no tree check yourself. In your report, name anything else that you could not verify."
}

func (h *Head) canCheckTree() bool { return h.needs.CanCheckTree != nil && h.needs.CanCheckTree() }

// refusedAnyhow stands for a refusal whose own words may not be told.
func (h *Head) refusedAnyhow() string {
	if h.canCheckTree() {
		return "The check refused the work. Run the tree check and repair what it finds."
	}
	return "The check refused the work. Go through your changes by the tree rules and repair what breaks them."
}

// asksAnew takes the requests of a later report. What it asks of a file counts instead of what was
// asked of that file before.
func asksAnew(before []string, report string) []string {
	var files []string
	for _, request := range joins(nil, report) {
		files = append(files, connect.File(request))
	}
	return joins(slices.DeleteFunc(slices.Clone(before), func(request string) bool { return slices.Contains(files, connect.File(request)) }), report)
}

func joins(requests []string, report string) []string {
	for line := range strings.SplitSeq(report, "\n") {
		request, ok := strings.CutPrefix(strings.TrimSpace(line), "Join:")
		if !ok {
			continue
		}
		request = strings.TrimSpace(request)
		switch strings.ToLower(strings.Trim(request, " .\t\x60")) {
		case "none", "none needed", "n/a", "no changes needed":
			requests = nil
		default:
			if connect.File(request) != "" && !slices.Contains(requests, request) {
				requests = append(requests, request)
			}
		}
	}
	return requests
}

func (h *Head) projectLock() (func(), error) {
	unlock, err := ownership.Lock(h.needs.Folder)
	if err != nil {
		return nil, errors.New("Marshal could not reserve the project for this work.")
	}
	return unlock, nil
}

// The run list is the reservation book. A waiting run has no reservation.
// Read it under the project lock so a second Marshal sees each admission.
// reservation returns the owner to save, or an empty string to wait.
func (h *Head) reservation(k kept) (string, error) {
	all, err := h.everyRun()
	if err != nil {
		return "", err
	}
	// A replacement continues the same reservation. Earlier versions can
	// still be pending, but no two workers can use it at once.
	if k.Owner == "" {
		k.Owner = k.ID
	}
	if k.From != "" && k.State == Running {
		for _, r := range all {
			if r.ID == k.From && r.Owner != "" && r.State != RunAccepted && r.Scope == k.Scope {
				k.Owner = r.Owner
				break
			}
		}
	}
	for _, r := range all {
		if r.Owner == "" || r.ID == k.ID || r.State == RunAccepted || r.State == RunDeclined {
			continue
		}
		if r.State != Running && (r.Branch == "" || r.Empty || r.Owner == k.Owner) {
			continue
		}
		if ownership.Overlap(k.Scope.Folder, r.Scope.Folder) {
			return "", nil
		}
	}
	return k.Owner, nil
}

func (k kept) orderedFiles() []string {
	files := connect.OrderedFiles(k.Scope.Folder, strings.Join([]string{k.Task.Title, k.Task.Do, k.Task.Done, k.Note}, "\n"))
	for _, file := range slices.Concat(k.TaskFiles, k.PriorFiles) {
		if !slices.Contains(files, file) {
			files = append(files, file)
		}
	}
	return files
}

func (h *Head) checkedTree(ctx context.Context, k *kept, base, result string, joining bool) (string, error) {
	if k.Scope.Folder == "" {
		return result, nil
	}
	c := TreeChange{OrderedFiles: k.orderedFiles(), Scope: k.Scope, Repository: k.Top, Sub: k.Sub, Base: base, Result: result, Joining: joining}
	if joining && len(k.Join) > 0 && k.State != RunStopped {
		if err := k.failedJoin(); err != nil {
			return "", err
		}
		if k.ConnectBranch == nil {
			return "", notYet(connectFirst)
		}
		if *k.ConnectBranch {
			if k.Joined == "" {
				return "", errors.New("The connection is not ready. Connect the branch again or keep it separate.")
			}
			joined, err := h.applyJoin(ctx, *k, result)
			if err != nil {
				return "", err
			}
			c.BeforeJoin, c.Result = result, joined
		}
	}
	if joining && base != "" && c.Result != "" {
		c.Result = deliver.NameBranches(ctx, deliver.Git(h.workers.Git), putFiles, k.Top, base, c.Result, prepare.CommitTitle)
	}
	if h.needs.CheckTree == nil || base == "" || c.Result == "" {
		return "", errors.New("Marshal could not check the changes against the project tree.")
	}
	unclear, err := h.needs.CheckTree(ctx, c)
	var findings TreeFindings
	if errors.As(err, &findings) && len(findings) > 0 {
		err = nil
	}
	if err != nil {
		return "", err
	}
	changed := !slices.Equal(k.Breaks, findings) || unclear != k.Unclear
	shown := k.Breaks
	k.Breaks = findings
	if joining {
		k.PendingTree = &c
	}
	if unclear != "" && unclear != k.Unclear {
		k.Unclear = unclear
		a := about{what: "build", run: k.ID, title: k.Task.Title}
		if joining {
			a.what = "merge"
		}
		h.happened(a, unclear)
	}
	k.Unclear = unclear
	if joining && changed {
		return "", k.foundNow(shown, base)
	}
	return c.Result, nil
}

// foundAtMerge refuses an Accept because the check of the merge found something else than the card
// said. The work itself is the same. with is the commit of the user's branch, when it has moved.
type foundAtMerge struct{ text, with string }

func (f *foundAtMerge) Error() string { return f.text }
func (f *foundAtMerge) Unwrap() error { return ErrNotYet }

func (k kept) foundNow(shown TreeFindings, base string) *foundAtMerge {
	why, with := "The work was checked once more", ""
	if base != k.Base {
		why, with = "Your branch "+k.Into+" has changed since this work was made", base
	}
	fresh := slices.DeleteFunc(slices.Clone(k.Breaks), func(b TreeBreak) bool { return slices.Contains(shown, b) })
	text := "Nothing was merged yet. " + why
	switch {
	case len(fresh) > 0:
		text += ", and together they break a rule of the tree: " + fresh[0].String()
		if with == "" {
			text = "Nothing was merged yet. " + why + ", and it breaks a rule of the tree: " + fresh[0].String()
		}
		if len(fresh) > 1 {
			text += fmt.Sprintf(" The same goes for %d more.", len(fresh)-1)
		}
		text += " Choose Fix again to have that put right, or Accept once more to merge it as it is."
	case k.Unclear != "":
		text += ". The check now says: " + k.Unclear + " Look at it, and choose Accept again to merge it."
	default:
		text += ", and the check does not find any more what the card said. Choose Accept again to merge it."
	}
	return &foundAtMerge{text, with}
}

// connectFirst answers an Accept of work that waits to be connected.
const connectFirst = "Nothing was merged yet. Choose whether to connect the branch before merging. Press Connect the branch or Keep separate, then Accept."

// waitsToConnect puts the findings back on the card while it asks whether to connect the branch.
func (k kept) waitsToConnect() string {
	if k.Connection == nil || len(k.WorkerBreaks) == 0 {
		return ""
	}
	return connectFirst + " The work still has what the check found:\n" + k.WorkerBreaks.Error()
}

// Connection gives the window the question and labels for the run's Join lines.
type Connection struct {
	Question, Connect, Separate string
}

// changeChoice checks replacements under the project lock and the displayed
// version under the record lock, so a concurrent review cannot slip through.
func (h *Head) changeChoice(run, decision string, change func(*kept) error) error {
	if decision == "" {
		return staleDecision
	}
	unlock, err := h.projectLock()
	if err != nil {
		return err
	}
	defer unlock()
	return h.saveChoice(run, decision, change)
}

// saveChoice runs with the project locked, including during place lookup.
func (h *Head) saveChoice(run, decision string, change func(*kept) error) error {
	if err := h.checkReplacement(run); err != nil {
		return err
	}
	return h.updateRun(run, func(k *kept) error {
		if k.decision() != decision || k.State == Running || k.Branch == "" || k.State == RunAccepted || k.State == RunDeclined || k.PendingSource != "" {
			return staleDecision
		}
		return change(k)
	})
}

// AnswerJoin records a choice. Use JoinTreeAt for Connect so the
// window receives the job stream. A recorded yes alone cannot be merged.
func (h *Head) AnswerJoin(run, decision string, connect bool) error {
	return h.changeChoice(run, decision, func(k *kept) error {
		if k.State == RunFailed {
			return errors.New(repairFirst)
		}
		if len(k.Breaks) > 0 || k.Empty || k.State != RunFinished || len(k.Join) == 0 || k.ConnectBranch != nil {
			return errors.New("There is no connection waiting for a choice.")
		}
		k.ConnectBranch = &connect
		if !connect {
			k.Connected = nil
			k.Breaks, k.WorkerBreaks = k.WorkerBreaks, nil
		}
		return nil
	})
}

// ChoosePlace replaces a stale reference without moving a worker's reservation.
// It returns the saved decision for the next click.
func (h *Head) ChoosePlace(ctx context.Context, run, decision, reference string) (string, error) {
	unlock, err := h.projectLock()
	if err != nil {
		return "", err
	}
	defer unlock()
	k, err := h.ended(run)
	if err != nil {
		return "", err
	}
	if decision == "" || k.decision() != decision {
		return "", staleDecision
	}
	if reference == "" || k.State == RunAccepted || k.State == RunDeclined || k.Scope.Folder == "" {
		return "", placeChanged
	}
	task := k.Task
	task.Reference = reference
	scope, err := h.resolve(ctx, task)
	if err != nil {
		return "", err
	}
	if scope.Head != k.Scope.Head || scope.Folder != k.Scope.Folder {
		return "", placeChanged
	}
	var next string
	err = h.saveChoice(run, decision, func(now *kept) error {
		now.Task.Reference, now.Scope = reference, scope
		next = now.decision()
		return nil
	})
	if err != nil {
		return "", err
	}
	return next, nil
}

// lockWork also covers ordinary repositories. Store-only callers have no
// project folder, so their in-memory records use the head's mutexes.
func (h *Head) lockWork() (func(), error) {
	if h.needs.Folder == "" {
		return func() {}, nil
	}
	return h.projectLock()
}
