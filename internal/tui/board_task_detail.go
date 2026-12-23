package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// The task card (Enter on a task row of the Run page) used to show only the
// state, the worker, the files and why it waits, while the Marshal chat told
// the owner the instructions and criteria were "on the Board" (dogfood D3).
// The card now carries the whole task: what the worker was told, what it is
// judged against, where its work is, and the last review in the reviewer's
// own words. The answer overlay scrolls it and Esc closes it.

// taskDetailHeadings are the section headings of a task card; the overlay
// shows them dimmed.
var taskDetailHeadings = []string{"Instructions", "Acceptance criteria", "Check", "Hand-in claims", "Rework asked for", "Where the work is", "Last step", "Last review", "Retained worker evidence"}

// taskDetail is what the card shows beyond the Board row.
type taskDetail struct {
	task        marshal.Task
	dropTarget  string
	attempt     *marshal.ManualAttempt
	review      *marshal.Review
	worktree    string
	startEffort string
	claims      string
	evidence    string
	figures     string
	diff        bool
}

// lines are the card's extra lines, section by section.
func (d taskDetail) lines(now time.Time) []string {
	t := d.task
	var out []string
	if d.dropTarget != "" {
		out = append(out, "D drop task · keeps its branch")
	}
	section := func(head string, body ...string) {
		var keep []string
		for _, b := range body {
			if strings.TrimSpace(b) != "" {
				keep = append(keep, b)
			}
		}
		if len(keep) == 0 {
			return
		}
		out = append(out, "", head)
		out = append(out, keep...)
	}
	if t.WorkerSelection != nil {
		model := firstSet(t.WorkerSelection.SelectedModel, t.WorkerSelection.RequestedModel)
		if model != "" {
			out = append(out, "model: "+model)
		}
	}
	if d.figures != "" {
		out = append(out, d.figures)
	}
	if d.startEffort != "" {
		out = append(out, "Worker start effort: "+d.startEffort)
	}
	if marshal.ManualSafeguardsOptional {
		// Marshal's own compile gate, as its own line: read from the gate's
		// record of a build it really ran on this result, never from a
		// worker's or the owner's check. No line when nothing was compiled
		// (a project that is not Go) or the gate has no record.
		if line := t.BuildGateLine(); line != "" {
			out = append(out, line)
		}
	}
	if line := t.CheckLine(); line != "" {
		// How the task's check ended on its result: Marshal ran it at hand-in.
		out = append(out, "Marshal: "+line)
	}
	section("Instructions", strings.Split(strings.TrimSpace(t.Instructions), "\n")...)
	section("Acceptance criteria", bulletLines(t.Criteria)...)
	var checks []string
	for _, c := range t.Checks {
		if cmd := strings.TrimSpace(c.Command); cmd != "" {
			checks = append(checks, "$ "+cmd)
		}
	}
	// The task's checks are judged together: a plain hint shows only when a
	// Marshal-written check is there and none runs code. It is display only
	// and an owner's check never gets one.
	if h := app.MarshalChecksHint(t.Checks); h != "" {
		checks = append(checks, h)
	}
	section("Check", checks...)
	section("Hand-in claims", d.claims)
	section("Rework asked for", bulletLines(t.OwnerReworkRequirements)...)
	var where []string
	if t.Branch != "" {
		where = append(where, "branch: "+branchWords(t.Branch))
	}
	if d.worktree != "" {
		where = append(where, "worktree: "+d.worktree)
	}
	if t.ResultCommit != "" {
		where = append(where, "hand-in commit: "+shortCommit(t.ResultCommit))
	}
	if d.diff {
		where = append(where, "diff: /diff "+t.PlanTaskID)
	}
	section("Where the work is", where...)
	if a := d.attempt; a != nil {
		at, word := a.Started, "started"
		if !a.Finished.IsZero() {
			at, word = a.Finished, "ended"
		}
		line := a.Stage + " " + word + " " + at.Local().Format("15:04") + " (" + ago(now.Sub(at)) + ")"
		if a.Outcome != "" {
			line += " · " + a.Outcome
		}
		timing := []string{line}
		if marshal.ManualSafeguardsOptional && a.Stage == "merge" {
			if !a.Started.IsZero() && !a.Finished.IsZero() {
				timing = append(timing, "started "+a.Started.Local().Format("Jan 2 15:04:05"))
			}
			if !a.Deadline.IsZero() {
				timing = append(timing, "deadline "+a.Deadline.Local().Format("Jan 2 15:04:05"))
			}
		}
		section("Last step", timing...)
	}
	if t.EscalationReason != "" {
		out = append(out, "", "why it stopped: "+t.EscalationReason)
	}
	if r := d.review; r != nil && !(marshal.ManualSafeguardsOptional && t.DoesNotCompile() != "") {
		// A hand-in that does not compile shows no review verdict, as the list shows none.
		head := strings.TrimSpace(string(r.Verdict))
		if r.Reviewer != "" {
			head += " · by " + r.Reviewer
		}
		body := []string{head}
		body = append(body, bulletLines(r.Reasons)...)
		if ind := r.Independent; ind != nil {
			body = append(body, "independent review: "+string(ind.Verdict))
			body = append(body, bulletLines(ind.Reasons)...)
		}
		section("Last review", body...)
	}
	section("Retained worker evidence", d.evidence)
	return out
}

func latestEvidenceName(identifier string) string { return identifier + "-latest.txt" }

// retainedTaskEvidencePath names the saved capture relative to the project
// root. Both task views use the identity the native worker uses to save it.
func retainedTaskEvidencePath(root, runID, taskID string) string {
	if root == "" || taskID == "" {
		return ""
	}
	id := taskEvidenceIdentifier(runID, taskID)
	if !validEvidenceIdentifier(id) {
		return ""
	}
	rel := filepath.Join(statepath.DirName, "evidence", latestEvidenceName(id))
	path := filepath.Join(root, rel)
	if statepath.CheckPath(root, path) != nil {
		return ""
	}
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return ""
	}
	return filepath.ToSlash(rel)
}

// branchWords is a branch as the card shows it: the run id inside it in its
// short form. Display only: the stored branch is whole.
func branchWords(branch string) string {
	parts := strings.Split(branch, "/")
	for i, p := range parts {
		if _, ok := runIDDigits(p); ok {
			parts[i] = shortRunID(p)
		}
	}
	return strings.Join(parts, "/")
}

// cardWithoutBackticks is the card's prose without the Markdown backticks a
// worker or the Marshal wrote around a name; a check command ("$ ...") keeps
// its text, and a line of nothing but a code fence leaves.
func cardWithoutBackticks(text string) string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "$ ") || !strings.Contains(line, "`") {
			out = append(out, line)
			continue
		}
		stripped := strings.ReplaceAll(line, "`", "")
		if strings.TrimSpace(stripped) == "" || strings.Trim(strings.TrimSpace(line), "`") == "" {
			continue
		}
		out = append(out, stripped)
	}
	return strings.Join(out, "\n")
}

func bulletLines(items []string) []string {
	var out []string
	for _, s := range items {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, "- "+strings.Join(strings.Fields(s), " "))
		}
	}
	return out
}

func ago(d time.Duration) string {
	if d < time.Minute {
		return "just now"
	}
	return strings.TrimSuffix(d.Truncate(time.Minute).String(), "0s") + " ago"
}

// taskDetailFor gathers the card's extra facts for task id of the open run;
// ok is false when the run has no such task.
func (w *Workspace) taskDetailFor(id string, rowAttempts []marshal.ManualAttempt) (taskDetail, bool) {
	p := w.marshalPanel()
	if p == nil {
		return taskDetail{}, false
	}
	i := slices.IndexFunc(p.run.Tasks, func(t marshal.Task) bool { return t.PlanTaskID == id })
	if i < 0 {
		return taskDetail{}, false
	}
	d := taskDetail{task: p.run.Tasks[i], evidence: retainedTaskEvidencePath(w.workDir, p.RunID, id)}
	if p.run.State != marshal.Closed && p.run.Operation == nil && marshal.OwnerDropAllowed(p.run, d.task) &&
		(!p.run.StandaloneManual() || d.task.State != marshal.Dispatched) {
		d.dropTarget = p.RunID + "/" + id
	}
	if n := len(rowAttempts); n > 0 {
		a := rowAttempts[n-1]
		// Manual attempts arrive newest first. Keep the merge timing in
		// this card when the merge is the task's latest step.
		if latest := rowAttempts[0]; marshal.ManualSafeguardsOptional && latest.Stage == "merge" {
			a = latest
		}
		d.attempt = &a
	}
	m := w.marshalSession()
	m.mu.Lock()
	service := m.service
	m.mu.Unlock()
	if service != nil && service.Store != nil && d.task.ResultCommit != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		attempt := app.MarshalReviewAttempt(d.task)
		if handIn, err := service.Store.GetMarshalHandIn(ctx, p.RunID, id, attempt); err == nil {
			d.startEffort = app.MarshalHandInStartEffort(handIn.Value, p.RunID, id)
		}
		if h, _, ok := latestAttempt(ctx, service, p.RunID, d.task); ok && h.ResultCommit == d.task.ResultCommit {
			d.claims = w.webSecret(handInClaimsRefusal(h))
			d.figures, d.diff = w.taskFigures(ctx, h, p.RunID, id).Line(), h.Diff != ""
		}
		if r, err := service.Store.GetMarshalReview(ctx, p.RunID, id, attempt); err == nil {
			review := r.Value
			d.review = &review
		}
		cancel()
	}
	if d.task.Branch != "" && w.workDir != "" {
		d.worktree = worktreeOfBranch(w.workDir, d.task.Branch)
	}
	return d, true
}

func handInClaimsRefusal(h marshal.HandIn) string {
	for _, limit := range h.Limits {
		if limit.Kind == marshal.HandInClaimsLimitKind && limit.Limited {
			return limit.Action
		}
	}
	return ""
}

// worktreeOfBranch is the checkout that has branch checked out, "" for none.
func worktreeOfBranch(root, branch string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "worktree", "list", "--porcelain")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	path := ""
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			path = p
		}
		if b, ok := strings.CutPrefix(line, "branch "); ok && strings.TrimPrefix(b, "refs/heads/") == strings.TrimPrefix(branch, "refs/heads/") {
			return path
		}
	}
	return ""
}
