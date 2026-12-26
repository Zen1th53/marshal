package rework

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Git runs git in a folder: what it printed, what it complained about, and its
// exit code, or -1 when it did not run.
type Git func(ctx context.Context, dir string, args ...string) (out, says string, code int)

// Told is what the next worker learns of the work it goes on with.
type Told struct {
	Merged   bool     // the work is in the project already
	CutOff   bool     // the worker before it did not come to its end
	Report   string   // what that worker wrote at its end
	Note     string   // what the user wants
	Findings []string // what a reviewer or the tests found
	Met      bool     // the user's branch was brought in
	Conflict []string // the files with conflicts from that
	Own      bool     // the user's branch is in this work, now or since an earlier worker
	Missing  []string // what an earlier worker took out of it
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
	case t.CutOff:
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
	if t.CutOff {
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
	if t.Own {
		say("What stands in the user's branch is the user's own word and newer than the task, so it counts more than the task. Every line that came from there stays as it is, also where the task asks for something else at the same place; put the work of the task beside it. Only words of the user in this message about that very place count more. Where both cannot stand, keep the user's lines and leave that part of the task out. Say at the end in plain words which lines of the user you changed or took out, and what of the task is not done because of the user's lines.")
	}
	if len(t.Missing) > 0 {
		say("These lines are in the user's branch and are missing in this folder or were rewritten here. Put them back as they were, unless the user's words above say otherwise:\n- %s", strings.Join(t.Missing, "\n- "))
	}
}

// Meet begins the merge of a commit into the branch that is open in folder, and
// leaves it open. conflict has the files that both sides changed in the same places.
func Meet(ctx context.Context, git Git, folder, commit string) (conflict []string, err error) {
	_, says, code := git(ctx, folder, "merge", "--no-commit", "--no-ff", "--no-stat", "--quiet", commit)
	out, _, listed := git(ctx, folder, "diff", "--name-only", "--diff-filter=U", "-z")
	if listed == 0 && strings.Trim(out, "\x00") != "" {
		return strings.Split(strings.Trim(out, "\x00"), "\x00"), nil
	}
	if code != 0 {
		line, _, _ := strings.Cut(strings.TrimSpace(says), "\n")
		return nil, errors.New("Your branch could not be brought into the worker's folder: " + strings.TrimPrefix(line, "fatal: "))
	}
	return nil, nil
}

// Close commits a merge that is still open, also when its result is the same as
// before: the commit is what says that the two sides have met.
func Close(ctx context.Context, git Git, folder string) error {
	if _, _, code := git(ctx, folder, "rev-parse", "--verify", "--quiet", "MERGE_HEAD"); code != 0 {
		return nil
	}
	for _, args := range [][]string{{"add", "--all"}, {"commit", "--quiet", "--no-verify", "--no-gpg-sign", "-m", "Bring in the user's branch"}} {
		if _, _, code := git(ctx, folder, args...); code != 0 {
			return errors.New("The merge in the worker's folder could not be committed.")
		}
	}
	return nil
}

// Marked are those of the files that still have conflict marks in a commit.
func Marked(ctx context.Context, git Git, top, commit string, files []string) []string {
	if len(files) == 0 {
		return nil
	}
	args := []string{"grep", "-l", "-z", "-e", "^<<<<<<< ", "-e", "^>>>>>>> ", commit, "--"}
	for _, f := range files {
		args = append(args, ":(top,literal)"+f)
	}
	out, _, code := git(ctx, top, args...)
	if code != 0 { // 1: none has any
		return nil
	}
	var marked []string
	for _, entry := range strings.Split(strings.Trim(out, "\x00"), "\x00") {
		marked = append(marked, strings.TrimPrefix(entry, commit+":"))
	}
	return marked
}
