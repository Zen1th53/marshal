package work

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/check"
	"github.com/Zen1th53/marshal/internal/work/connect"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

const (
	buildOrder = "The project built before this connection and does not build with it. Files that are not named in the requests use what was changed. Where a request asks for other inputs of a function, or the work had already given it other inputs before you began, keep them, and change the calls of it in the files that the compiler names below and nothing else in those files. Where neither is so, leave what these files call as it was, and add the use of the branch so that no other file has to change. If neither can be done, say so at the end.\n"

	workOrder = "The project does not build with the work in this copy, because the work changed what other files call. That change stays. Bring these calls along, and change nothing else in their files:\n"

	notBuilt     = "Marshal did not check whether the project still builds, because it knows no command for that here."
	partlyBuilt  = "Marshal did not check whether the %s code still builds, because it knows no command for that here. Only the %s code was compiled, and it still builds."
	notCompared  = "Marshal could not read which files this connection changes, so it does not say whether the project still builds."
	neverStarted = "Marshal could not check whether the project still builds: the command for that did not start or took too long."
	brokenBefore = "The project did not build before this connection either, so Marshal cannot tell whether the connection broke something."
)

// words is for the card. A result that was not compiled must not look like one that was. into is the
// branch of the user that the work goes to.
func (c Connected) words(into string) string {
	if c.Again {
		made := "made the connection again"
		if c.Failed != "" {
			made = "tried to make the connection again"
		}
		c.Again = false
		return strings.TrimSpace("Your branch " + into + " changed after this branch was connected, so Marshal " + made + ". Your Accept has merged nothing yet. " + c.words(into))
	}
	if left := c.Left; len(left) > 0 {
		c.Left = nil
		if len(left) > 3 {
			left = append(slices.Clone(left[:3]), "more")
		}
		return strings.TrimSpace(c.words(into) + " Left out, because a tool made it and it is no part of the project: " + strings.Join(left, ", ") + ".")
	}
	if also := c.Also; len(also) > 0 && c.Failed == "" {
		c.Also = nil
		return strings.TrimSpace(c.words(into) + " Besides what was asked for, the connection changes " + connect.List(also) + ", which would not build otherwise.")
	}
	if allowed := c.Allowed; len(allowed) > 0 && c.Failed == "" {
		c.Allowed = nil
		return strings.TrimSpace(c.words(into) + " As you allowed, it also changes " + connect.List(allowed) + ".")
	}
	switch {
	case c.Failed != "":
		return "The branch is not connected: " + c.Failed
	case c.Same && c.Built == CheckFailed:
		return "The project has this connection already, so nothing had to be changed for it. " + c.Why
	case c.Same:
		return "The project has this connection already, so nothing had to be changed for it."
	case c.Built == CheckPassed:
		return "The project still builds with this connection."
	}
	return c.Why
}

// builds compiles the project as it is with the connection. What was broken in the user's branch
// before is not the work's doing. It holds back no merge: the user sees it and decides.
func (h *Head) builds(ctx context.Context, j *job, k kept, main func() compiled, before, after string) *Connected {
	c := &Connected{Built: CheckNotRun, Why: notBuilt}
	changed, _, code := h.workers.Git(ctx, k.Top, "diff-tree", "-r", "-z", "--no-renames", "--name-status", before, after)
	c.Same = code == 0 && changed == ""
	c.Built, c.Why, c.Output = h.outcome(ctx, k, main, h.compile(ctx, k, j.id+"-build", after), after, "connection")
	return c
}

// outcome says whether the user's branch still builds with a commit that was compiled. with is the
// word for what it adds.
func (h *Head) outcome(ctx context.Context, k kept, main func() compiled, now compiled, after, with string) (state CheckState, why, output string) {
	switch {
	case now.code == 0 && len(now.read) == 0:
		return CheckNotRun, notBuilt, ""
	case now.code == 0:
		touched, err := h.touched(ctx, k, after)
		if err != nil {
			return CheckNotRun, notCompared, ""
		}
		if left := check.Unread(touched, now.read); len(left) > 0 {
			return CheckNotRun, fmt.Sprintf(partlyBuilt, strings.Join(left, " and "), strings.Join(now.read, " and ")), ""
		}
		return CheckPassed, "", ""
	case !check.Started(now.code, now.output):
		return CheckNotRun, neverStarted, ""
	}
	switch was := main(); {
	case was.code == 0:
		return CheckFailed, "The project does not build with this " + with + ": " + strings.TrimSuffix(firstError(now.output), ".") + ".", now.output
	case check.Started(was.code, was.output):
		return CheckNotRun, strings.Replace(brokenBefore, "connection", with, -1), ""
	}
	return CheckNotRun, neverStarted, ""
}

// touched are the files that the work and its connection change together.
func (h *Head) touched(ctx context.Context, k kept, after string) (files []string, err error) {
	out, _, code := h.workers.Git(ctx, k.Top, "diff-tree", "-r", "-z", "--no-renames", "--name-only", k.JoinBase, after)
	if code != 0 {
		return nil, errors.New("Git could not compare the connection.")
	}
	return strings.Split(out, "\x00"), nil
}

// compile runs the compilers on a fresh copy of a commit.
func (h *Head) compile(ctx context.Context, k kept, id, commit string) compiled {
	whole := context.WithoutCancel(ctx)
	h.folders.Lock()
	f, err := h.workers.Show(whole, workers.Place{Top: k.Top, Sub: k.Sub}, id, commit)
	h.folders.Unlock()
	defer func() {
		h.folders.Lock()
		defer h.folders.Unlock()
		if f.Path != "" {
			h.workers.Drop(whole, k.Top, f.Path)
		}
	}()
	if err != nil {
		return compiled{code: -1}
	}
	from := []string{filepath.Join(k.Top, filepath.FromSlash(k.Sub))}
	if k.Path != "" { // a worker may have needed something new
		from = append([]string{k.folder().In(k.Sub)}, from...)
	}
	check.Borrow(f.Work, from...)
	command, read := check.Build(f.Work)
	if command == "" {
		return compiled{}
	}
	running, cancel := context.WithTimeout(ctx, 5*minute)
	defer cancel()
	out := &printed{tell: func(string) {}}
	h.awake.Works(id, true)
	defer h.awake.Works(id, false)
	code := h.runTests(running, f.Work, command, out)
	if running.Err() != nil {
		code = -1
	}
	return compiled{code, strings.TrimSpace(strings.ReplaceAll(out.end(), f.Work+string(filepath.Separator), "")), read}
}

// firstError is the first line of a compiler that names a place.
func firstError(output string) string {
	for line := range strings.Lines(output) {
		line = strings.TrimPrefix(strings.TrimSpace(line), "vet: ")
		if line != "" && !strings.HasPrefix(line, "#") {
			return strings.TrimPrefix(line, "./")
		}
	}
	return "the compiler gave no reason."
}
