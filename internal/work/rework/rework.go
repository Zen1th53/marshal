package rework

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// Told is what the next worker learns of the work it goes on with.
type Told struct {
	Refusal  string
	Merged   bool     // the work is in the project already
	CutOff   bool     // the worker before it did not come to its end
	Report   string   // what that worker wrote at its end
	Note     string   // what the user wants
	Findings []string // what a reviewer or the tests found
	Met      bool     // the user's branch was brought in
	Conflict []string // the files with conflicts from that
	Own      bool     // the user's branch is in this work, now or since an earlier worker
	Accepted bool     // with it came work of others that the user had ordered and accepted
	Mine     []string // then the lines that the user wrote there themselves
	Missing  []string // what an earlier worker took out of it
	Joined   []string // the files that connected the earlier version; those edits are not in this folder
}

// mostReport is how much of the earlier report is passed on, in bytes.
const mostReport = 8000

// Brief is what is added to a worker's task.
func Brief(t Told) string {
	var b strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&b, "\n\n"+format, args...) }
	switch {
	case t.Merged:
		say("Somebody worked on this task before you. That work is already part of the project. Look at what is there first, then do what is still wanted.")
	case t.CutOff && t.Refusal == "":
		say("Somebody worked on this task before you and was cut off. What was done until then is in this folder and in the last commits of this branch. Look at it first, keep what is good, and bring the task to its end.")
	default:
		say("Somebody worked on this task before you. That work is in this folder and in the last commits of this branch. Look at it first and go on from it; do not start again from nothing.")
	}
	if t.Report != "" {
		report := t.Report
		if len(report) > mostReport {
			report = strings.ToValidUTF8(report[:mostReport], "") + "…"
		}
		say("What the worker before you wrote at the end:\n%s", report)
	}
	still(t, say)
	return b.String()
}

// Again is what a worker is told whose own session is opened again.
func Again(t Told) string {
	var b strings.Builder
	say := func(format string, args ...any) { fmt.Fprintf(&b, "\n\n"+format, args...) }
	b.WriteString("Your session is open again, in the same folder. It is on a new Git branch now, which has everything you made until now; stay on it. What you left in no commit was committed for you.")
	if t.CutOff && t.Refusal == "" {
		say("You were cut off before. Look at how the folder stands.")
	}
	still(t, say)
	if t.Note == "" {
		say("Go on where you were and bring your task to its end.")
	}
	return b.String()
}

// still says what is wanted now.
func still(t Told, say func(format string, args ...any)) {
	if t.Refusal != "" {
		say("The previous work failed. Fix the problem in your branch. Replace any earlier connection requests with new Join: lines only for edits still needed. The reason was:\n%s", t.Refusal)
	}
	if t.Note != "" {
		say("What the user wants now; this counts more than everything above:\n%s", t.Note)
	}
	if len(t.Findings) > 0 {
		say("What was found wrong with the work. Put each of these right, or say at the end why it is no fault:\n- %s", strings.Join(t.Findings, "\n- "))
	}
	if len(t.Conflict) > 0 {
		say("The user's branch has moved on, and a merge of it into this branch has been begun in this folder. Both sides changed the same places in these files:\n- %s\nSolve every conflict so that both changes keep their meaning, take all conflict marks out, and see that the project still works. Do not abort the merge. You may commit it; otherwise it is committed for you.", strings.Join(t.Conflict, "\n- "))
	} else if t.Met {
		say("The user's branch has moved on, and its new commits have been brought into this folder.")
	}
	switch {
	case t.Own && !t.Accepted:
		say("What stands in the user's branch is %s", ownWord)
	case t.Own:
		say("What came in from the user's branch is other work that the user ordered and accepted. It does not count more than your task, and your task does not count more than it: both orders hold. Where both changed the same place, write one version that does what both ask for, for example one function with the new inputs of the one and the new calculation of the other. Do not put a place back as it was before the task, do not write the task's work as a second version beside it that nothing calls, and bring along what calls it in your own files. If a part of the task really cannot be done together with that work, end with one line for it that begins with %s and names in plain words what of the task is not done.", LeftOut)
		if len(t.Mine) > 0 {
			say("These lines there the user wrote themselves. They are %s\n- %s", ownWord, strings.Join(t.Mine, "\n- "))
		}
	}
	switch {
	case len(t.Missing) == 0:
	case t.Accepted:
		say("These lines are in the user's branch and are missing in this folder or were rewritten here. Put back as they were those that the user wrote themselves, unless the user's words above say otherwise. Of the others see that what they do is still done:\n- %s", strings.Join(t.Missing, "\n- "))
	default:
		say("These lines are in the user's branch and are missing in this folder or were rewritten here. Put them back as they were, unless the user's words above say otherwise:\n- %s", strings.Join(t.Missing, "\n- "))
	}
	if len(t.Joined) > 0 {
		say("The earlier version was connected to the project by edits of these files. They are not in this folder, and somebody makes them again after you, so nothing that you see there says that a new input or function of the task is not wanted:\n- %s", strings.Join(t.Joined, "\n- "))
	}
}

// LeftOut begins the line in which a worker names what of its task it did not do.
const LeftOut = "Left out:"

const ownWord = "the user's own word and newer than the task, so it counts more than the task. Every line that came from there stays as it is, also where the task asks for something else at the same place; put the work of the task beside it. Only words of the user in this message about that very place count more. Where both cannot stand, keep the user's lines and leave that part of the task out. Say at the end in plain words which lines of the user you changed or took out, and what of the task is not done because of the user's lines."

// Unmerged lists unresolved paths before settlement removes conflict stages.
func Unmerged(ctx context.Context, git Git, folder string) ([]string, error) {
	out, _, code := git(ctx, folder, "diff", "--name-only", "--diff-filter=U", "-z")
	if code != 0 {
		return nil, errors.New("Git could not check the worker folder for unresolved conflicts.")
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(out, "\x00"), "\x00"), nil
}

// Meet begins the merge of a commit into the branch that is open in folder, and
// leaves it open. conflict has the files that both sides changed in the same places.
func Meet(ctx context.Context, git Git, folder, commit string) (conflict []string, err error) {
	_, _, code := git(ctx, folder, "merge", "--no-commit", "--no-ff", "--no-stat", "--quiet", commit)
	conflict, err = Unmerged(ctx, git, folder)
	if err != nil || len(conflict) > 0 {
		return conflict, err
	}
	if code != 0 {
		return nil, errors.New("Git could not bring your branch into the worker's folder.")
	}
	return nil, nil
}

// Marked checks every conflicted path. Only grep status 1 means no match.
func Marked(ctx context.Context, git Git, top, commit string, files []string) ([]string, error) {
	failed := errors.New("Git could not check all the files for conflict marks.")
	if commit == "" && len(files) > 0 {
		return nil, failed
	}
	var marked []string
	for some := range slices.Chunk(files, 32) {
		args := []string{"grep", "-l", "-z", "-e", "^<<<<<<< ", "-e", "^>>>>>>> ", commit, "--"}
		for _, f := range some {
			args = append(args, ":(top,literal)"+f)
		}
		out, _, code := git(ctx, top, args...)
		if code == 1 {
			continue
		}
		if code != 0 || out == "" {
			return nil, failed
		}
		for _, entry := range strings.Split(strings.Trim(out, "\x00"), "\x00") {
			marked = append(marked, strings.TrimPrefix(entry, commit+":"))
		}
	}
	return marked, nil
}
