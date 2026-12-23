package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/plan"
)

// ManualTaskEdit is the owner's change to one Manual task's contract. The
// worker's brief and the hand-in's scope gate both read the task itself, so
// what the worker is told and what is checked stay the same record.
type ManualTaskEdit struct {
	// AddFiles widen and RemoveFiles narrow the files the task may change.
	AddFiles, RemoveFiles []string
	// Criteria, when set, replace the acceptance criteria; AddCriteria add to them.
	Criteria, AddCriteria []string
	// Instructions, when set, replace the instructions; Note is added to them.
	Instructions, Note string
	// Title, when set, is the task's new title, set explicitly by the planner.
	// Instructions, Note and send-back reasons never change it.
	Title string
	// RemoveDependsOn are tasks this one no longer waits for (a dropped one).
	RemoveDependsOn []string
	// DependsOn, when SetDependsOn, replaces the tasks this one waits for:
	// empty means it waits for none.
	DependsOn    []string
	SetDependsOn bool
	// Check, when set, replaces the task's checks with this one command. It
	// proves every criterion of the task.
	Check string
}

func (e ManualTaskEdit) empty() bool {
	return len(e.AddFiles)+len(e.RemoveFiles)+len(e.Criteria)+len(e.AddCriteria)+len(e.RemoveDependsOn) == 0 && !e.SetDependsOn &&
		strings.TrimSpace(e.Instructions) == "" && strings.TrimSpace(e.Note) == "" && strings.TrimSpace(e.Check) == "" && strings.TrimSpace(e.Title) == ""
}

// ManualEditTask applies the owner's edit to a task of a Manual run that is
// not merged, dropped or being built. The next build gets the new contract.
func (r *Runtime) ManualEditTask(ctx context.Context, s *MarshalService, runID, taskID string, edit ManualTaskEdit) (string, error) {
	actor, err := r.requireManualPlanningOwner(ctx)
	if err != nil {
		return "", err
	}
	if s.runtime != r {
		return "", model.ErrUnauthorized
	}
	if edit.empty() {
		return "", errors.New("say what to change: files to add or remove, criteria, instructions, a note, the check or the tasks it waits for")
	}
	writer := s.runWriter(runID)
	if err := lockManualOwnerOrder(ctx, writer); err != nil {
		return "", err
	}
	defer writer.mu.Unlock()
	noteDeferredOwnerStarted(ctx)
	return s.applyOwnerTaskEdit(ctx, runID, taskID, edit, actor)
}

type ownerTaskEditKey struct{}

// ownerTaskEditEvent identifies an owner edit whose task keeps its progress
// and whose Activity entry describes the edit to its contract.
func ownerTaskEditEvent(ctx context.Context, run marshal.Run) *events.Event {
	if !standaloneManualRun(run) {
		return nil
	}
	event, _ := ctx.Value(ownerTaskEditKey{}).(*events.Event)
	return event
}

// applyOwnerTaskEdit changes the task in the run and in its approved plan
// together, as one amendment the owner's order approves, so the brief, the
// launch's plan check and the hand-in's scope gate read the same contract.
// The caller holds the run's writer lock.
func (s *MarshalService) applyOwnerTaskEdit(ctx context.Context, runID, taskID string, edit ManualTaskEdit, actor string) (string, error) {
	run, rev, err := s.load(ctx, runID)
	if err != nil {
		return "", err
	}
	if run.Settings.EffectiveWorkMode() != marshal.WorkModeManual {
		return "", ErrManualStageRequiresOwner
	}
	if !standaloneManualRun(run) {
		// Where Manual safeguards are required (the governed edition, a run
		// bound to an approval process) the owner's order is not an
		// approval: a contract change goes through the amend gate.
		return "", errors.New(EditNeedsAmendedPlan)
	}
	if err := unfinishedMarshalOperation(run); err != nil {
		return "", err
	}
	i := taskIndex(run, taskID)
	if i < 0 {
		return "", fmt.Errorf("there is no task %q in this run", taskID)
	}
	next := run.Tasks[i]
	next.Files, next.Criteria, next.Checks, next.DependsOn = slices.Clone(next.Files), slices.Clone(next.Criteria), slices.Clone(next.Checks), slices.Clone(next.DependsOn)
	t := &next
	switch t.State {
	case marshal.Merged, marshal.Cancelled:
		return "", fmt.Errorf("task %s is %s; its contract can no longer change", taskID, t.State)
	case marshal.Dispatched:
		return "", manualTaskBuilding(taskID, "change it")
	}
	var changed []string
	for _, f := range edit.AddFiles {
		f = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(f), "./"), "/")
		if !marshal.ValidScopePath(f) {
			return "", fmt.Errorf("%q is not a project-relative file path", f)
		}
		if !slices.Contains(t.Files, f) {
			t.Files = append(t.Files, f)
			changed = append(changed, "+"+f)
		}
	}
	for _, f := range edit.RemoveFiles {
		f = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(f), "./"), "/")
		if j := slices.Index(t.Files, f); j >= 0 {
			t.Files = slices.Delete(t.Files, j, j+1)
			changed = append(changed, "-"+f)
		}
	}
	var added []string
	for _, c := range changed {
		if f, ok := strings.CutPrefix(c, "+"); ok {
			added = append(added, f)
		}
	}
	if len(added) > 0 {
		// The planner's instructions may still say "touch no other file":
		// the owner's widening is told as overriding them, so the brief
		// never contradicts the scope the hand-in is checked against.
		t.Instructions = strings.TrimSpace(t.Instructions + "\n\nOwner's change (overrides any earlier instruction not to touch these files): you may also change " + strings.Join(added, ", ") + ".")
	}
	if len(t.Files) == 0 && !t.OpenScope {
		return "", errors.New("a task needs at least one file it may change")
	}
	criteria := slices.Clone(t.Criteria)
	if edit.Criteria != nil {
		criteria = nil
		for _, c := range edit.Criteria {
			if c = strings.TrimSpace(c); c != "" {
				criteria = append(criteria, c)
			}
		}
	}
	for _, c := range edit.AddCriteria {
		if c = strings.TrimSpace(c); c != "" && !slices.Contains(criteria, c) {
			criteria = append(criteria, c)
		}
	}
	if !slices.Equal(criteria, t.Criteria) {
		t.Criteria = criteria
		changed = append(changed, "criteria")
		// A check proves only criteria the task still has; one left with
		// none proves them all.
		for k := range t.Checks {
			c := &t.Checks[k]
			kept := slices.DeleteFunc(slices.Clone(c.Criteria), func(x string) bool { return !slices.Contains(criteria, x) })
			if len(kept) == 0 {
				kept = slices.Clone(criteria)
			}
			c.Criteria = kept
		}
	}
	if text := strings.TrimSpace(edit.Instructions); text != "" && text != strings.TrimSpace(t.Instructions) {
		t.Instructions = text
		changed = append(changed, "instructions")
	}
	if note := strings.TrimSpace(edit.Note); note != "" {
		t.Instructions = strings.TrimSpace(t.Instructions + "\n\nOwner's note (overrides anything above that contradicts it): " + note)
		changed = append(changed, "note")
	}
	// Only a title the planner sets explicitly renames the task: owner notes,
	// instruction edits and send-back reasons never do.
	if newTitle := ownerEditTitle(edit.Title); newTitle != "" && newTitle != t.Title {
		t.Title = newTitle
		changed = append(changed, "title")
	}
	for _, dep := range edit.RemoveDependsOn {
		if k := slices.Index(t.DependsOn, dep); k >= 0 {
			t.DependsOn = slices.Delete(t.DependsOn, k, k+1)
			changed = append(changed, "no longer waits for "+dep)
		}
	}
	if edit.SetDependsOn {
		var deps []string
		for _, dep := range edit.DependsOn {
			dep = strings.TrimSpace(dep)
			if dep == "" || slices.Contains(deps, dep) {
				continue
			}
			if dep == taskID {
				return "", fmt.Errorf("task %s cannot wait for itself", taskID)
			}
			if taskIndex(run, dep) < 0 {
				return "", fmt.Errorf("there is no task %q in this run", dep)
			}
			deps = append(deps, dep)
		}
		if !slices.Equal(deps, t.DependsOn) {
			t.DependsOn = deps
			if len(deps) == 0 {
				changed = append(changed, "waits for no task")
			} else {
				changed = append(changed, "waits for "+strings.Join(deps, ", "))
			}
		}
	}
	checkChanged := false
	ownerCheck := ""
	if command := strings.TrimSpace(edit.Check); command != "" {
		if err := orderText(command, 1000); err != nil {
			return "", fmt.Errorf("the check %w", err)
		}
		// An order given without a check carries a criterion that says so
		// and the check "true": a real check replaces both.
		proved := slices.DeleteFunc(slices.Clone(t.Criteria), func(c string) bool { return c == manualOrderNoCheck })
		if len(proved) == 0 {
			proved = []string{"the check passes: " + command}
		}
		// The owner's command replaces the task's checks, whole. Marshal's
		// own build gate is separate and is not added to them.
		wanted := []marshal.Check{{Command: command, Criteria: slices.Clone(proved)}}
		ownerCheck = command
		if !slices.EqualFunc(t.Checks, wanted, func(a, b marshal.Check) bool {
			return a.Command == b.Command && a.MarshalWritten == b.MarshalWritten && slices.Equal(a.Criteria, b.Criteria)
		}) || !slices.Equal(t.Criteria, proved) {
			t.Criteria = proved
			t.Checks = wanted
			changed = append(changed, "check")
			checkChanged = true
		}
	}
	if len(changed) == 0 {
		if state, _ := t.CheckStatus(); ownerCheck != "" && state == marshal.OwnerCheckNotRun &&
			s.beginOwnerCheck(ctx, runID, taskID, ownerCheck) {
			return "Marshal is running the check on " + taskID + "'s existing result.", nil
		}
		return taskID + " already has that contract; nothing changed.", nil
	}
	p, err := s.Store.GetPlan(ctx, run.PlanID, run.PlanVersion)
	if err != nil {
		return "", err
	}
	j := slices.IndexFunc(p.Tasks, func(pt plan.Task) bool { return pt.ID == taskID })
	if j < 0 {
		return "", fmt.Errorf("task %s is not in its plan", taskID)
	}
	combined := MarshalDraft{Plan: p, Tasks: slices.Clone(run.Tasks), Pack: run.Pack}
	combined.Tasks[i] = next
	combined.Plan.Tasks = slices.Clone(p.Tasks)
	pt := combined.Plan.Tasks[j]
	pt.Paths, pt.Criteria, pt.Instructions, pt.DependsOn = slices.Clone(t.Files), slices.Clone(t.Criteria), t.Instructions, slices.Clone(t.DependsOn)
	pt.Title = t.Title
	combined.Plan.Tasks[j] = pt
	combined.Plan.Checks = maps.Clone(p.Checks)
	if checkChanged {
		if combined.Plan.Checks == nil {
			combined.Plan.Checks = make(map[string][]string)
		}
		commands := make([]string, 0, len(t.Checks))
		for _, c := range t.Checks {
			commands = append(commands, c.Command)
		}
		combined.Plan.Checks[taskID] = commands
	}
	combined.Plan.State = plan.StateReady
	if combined.Plan.Graph, err = plan.BuildGraph(combined.Plan.Tasks); err != nil {
		return "", err
	}
	approved := run.State != marshal.Drafting
	event, err := s.decisionEvent(runID, taskID, events.EventTypeMarshalPlanAmended, map[string]any{
		"major": false, "actor": actor, "edited_by": "owner", "task": taskID, "changed": changed,
		"files": t.Files, "criteria": t.Criteria, "via": manualVia(ctx),
	})
	if err != nil {
		return "", err
	}
	ctx = context.WithValue(ctx, ownerTaskEditKey{}, &event)
	trial := &ownerEditTrial{}
	if _, err := s.applyAmendDraftBound(context.WithValue(ctx, ownerEditTrialKey{}, trial), runID, "owner changed task "+taskID, combined, run.PlanVersion, true, rev); err != nil {
		if word := checkFirstWord(ownerCheck); checkChanged && checkWordNotOnPath(word) && strings.Contains(err.Error(), planCheckNoCommand) {
			// The first word is what the shell did not find: name it.
			return "", fmt.Errorf("'%s' is not a command, so the check of %s was not changed. Give the check as a shell command", word, taskID)
		}
		return "", err
	}
	if approved {
		// The owner's order is the approval of his own change.
		if err := s.approveManualDraft(ctx, runID, actor); err != nil {
			return "", err
		}
	}
	started, stopped := false, false
	if checkChanged {
		switch t.State {
		case marshal.HandedIn, marshal.Accepted:
			if trial.stopped {
				_, stopped = s.setOwnerCheck(ctx, runID, taskID, ownerCheck, marshal.OwnerCheckNotRun, marshal.CheckStoppedByOwner)
			} else {
				started = s.beginOwnerCheck(ctx, runID, taskID, ownerCheck)
			}
		}
	}
	if checkChanged && len(changed) == 1 {
		// Only the check changed: the hand-in, its acceptance and its review
		// stay, and no replacement task is made.
		reply := fmt.Sprintf("%s is now checked with: %s", taskID, ownerCheck)
		switch t.State {
		case marshal.HandedIn, marshal.Accepted:
			if started {
				return reply + "\nIts hand-in is kept as it is. Marshal is running this check on its result now and shows the outcome before the merge (/marshal merge " + taskID + "); the merge and the next build run it again.", nil
			}
			if stopped {
				return reply + "\nIts hand-in is kept as it is. You stopped the check, so there is no result of it; the merge and the next build run it (/marshal merge " + taskID + ").", nil
			}
			return reply + "\nIts hand-in is kept as it is. The merge and the next build run this check (/marshal merge " + taskID + ").", nil
		}
		return reply + "\nThe next build of it runs this check.", nil
	}
	reply := fmt.Sprintf("%s now may change: %s.", taskID, strings.Join(t.Files, ", "))
	if t.OpenScope {
		reply = taskID + " may change any project file."
	}
	if len(t.Criteria) > 0 {
		reply += " Its acceptance criteria: " + strings.Join(t.Criteria, "; ") + "."
	}
	if edit.SetDependsOn {
		if len(t.DependsOn) == 0 {
			reply += " It waits for no other task."
		} else {
			reply += " It waits for " + strings.Join(t.DependsOn, ", ") + "."
		}
	}
	tail := " The next build of it gets this contract"
	switch t.State {
	case marshal.HandedIn, marshal.Accepted:
		tail += ": to apply it, return it (/marshal return " + taskID + " <reason>) or build it again"
	}
	reply += tail + "."
	if checkChanged {
		reply += "\nIts check: " + ownerCheck
	}
	return reply, nil
}

// ownerEditTitle is the title an owner's words give a task: their first
// line, in one line, at most 120 characters.
func ownerEditTitle(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.Join(strings.Fields(line), " ")
	if r := []rune(line); len(r) > 120 {
		line = string(r[:117]) + "..."
	}
	return line
}

func manualVia(ctx context.Context) string {
	if IsMarshalChatOrder(ctx) {
		return MarshalChatOrderVia
	}
	return "owner command"
}

// manualReasonFiles lists the project files an owner's return reason names
// that the task may not change yet: a path with a folder or an extension
// that is in the project, or whose folder is. "You may edit x_test.go"
// widens the scope by the very file it allows. Never added: a reserved or
// excluded path (CI, agent instructions, policy, .git/, .marshal/), a path
// outside the project, and a file named after a negation in the same
// sentence ("do not touch ci.yml", "leave go.mod alone", "without changing
// x.go"). The owner is told which files were added.
func manualReasonFiles(root string, t marshal.Task, reason string) []string {
	if t.OpenScope {
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	inside := func(p string) bool {
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil {
			return false
		}
		rel, err := filepath.Rel(realRoot, resolved)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
	}
	var out []string
	for _, line := range strings.Split(reason, "\n") {
		negated := false
		for _, word := range strings.Fields(line) {
			lower := strings.ToLower(strings.Trim(word, "`'\"()[]{}<>*,;:!?."))
			switch lower {
			case "but", "however", "instead", "rather":
				// A new clause: "do not touch a.go, but edit b.go".
				negated = false
			case "not", "never", "without", "leave", "avoid", "except", "no":
				negated = true
			}
			if strings.HasSuffix(lower, "n't") || strings.HasSuffix(lower, "n’t") || lower == "dont" {
				negated = true
			}
			end := strings.TrimRight(word, "`'\")]}>*")
			clauseEnds := strings.HasSuffix(end, ".") || strings.HasSuffix(end, ";") || strings.HasSuffix(end, "!") || strings.HasSuffix(end, "?")
			f := strings.TrimLeft(word, "`'\"([{<*")
			f = strings.TrimRight(f, "`'\")]}>,;:!?*./")
			f = strings.TrimPrefix(f, "./")
			if candidate := manualReasonFile(root, t, f, out); candidate != "" && !negated && inside(filepath.Join(root, filepath.FromSlash(manualExistingPart(root, candidate)))) {
				out = append(out, candidate)
			}
			if clauseEnds {
				negated = false
			}
		}
	}
	return out
}

// manualReasonFile returns f when it is a project-relative file path a
// reason may add to the task, or "".
func manualReasonFile(root string, t marshal.Task, f string, seen []string) string {
	if f == "" || strings.Contains(f, "://") || !marshal.ValidScopePath(f) || slices.Contains(seen, f) || marshal.InScope(t, f) {
		return ""
	}
	if marshal.ReservedPath(f) || marshal.OpenScopeExcluded(f) {
		return ""
	}
	for _, part := range strings.Split(strings.ToLower(f), "/") {
		if part == ".git" || part == ".marshal" || part == ".." {
			return ""
		}
	}
	ext := filepath.Ext(f)
	if !strings.Contains(f, "/") && (len(ext) < 2 || len(ext) > 8) {
		return ""
	}
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f))); err == nil {
		return f
	}
	if dir := filepath.Dir(filepath.FromSlash(f)); ext != "" && dir != "." {
		if info, err := os.Stat(filepath.Join(root, dir)); err == nil && info.IsDir() {
			return f
		}
	}
	return ""
}

// manualExistingPart is the part of a reason file that exists: the file, or
// for a new file its folder.
func manualExistingPart(root, f string) string {
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f))); err == nil {
		return f
	}
	return filepath.ToSlash(filepath.Dir(filepath.FromSlash(f)))
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	return c
}
