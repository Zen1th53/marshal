package work

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/check"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

const (
	buildOrder = "The project built before this connection and does not build with it. Files that are not named in the requests use what you changed. Leave what they call as it was, and add the use of the branch so that no other file has to change. If that cannot be done, say so at the end.\n"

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
	switch {
	case c.Failed != "":
		return "The branch is not connected: " + c.Failed
	case c.Same:
		return "The project has this connection already, so nothing had to be changed for it."
	case c.Built == CheckPassed:
		return "The project still builds with this connection."
	}
	return c.Why
}

// builds compiles the project as it is with the connection. What was broken before is not the
// connection's doing. It holds back no merge: the user sees it and decides.
func (h *Head) builds(ctx context.Context, j *job, k kept, before, after string) *Connected {
	c := &Connected{Built: CheckNotRun, Why: notBuilt}
	if changed, _, code := h.workers.Git(ctx, k.Top, "diff-tree", "-r", "-z", "--no-renames", "--name-status", before, after); code == 0 && changed == "" {
		c.Same, c.Why = true, ""
		return c
	}
	code, output, read := h.compile(ctx, k, j.id+"-build", after)
	if code == 0 && len(read) == 0 {
		return c
	}
	switch {
	case code == 0:
		touched, err := h.touched(ctx, k, after)
		if err != nil {
			c.Why = notCompared
			return c
		}
		if left := check.Unread(touched, read); len(left) > 0 {
			c.Why = fmt.Sprintf(partlyBuilt, strings.Join(left, " and "), strings.Join(read, " and "))
			return c
		}
		c.Built, c.Why = CheckPassed, ""
		return c
	case !check.Started(code, output):
		c.Why = neverStarted
		return c
	}
	switch code, was, _ := h.compile(ctx, k, j.id+"-before", before); {
	case code == 0:
		c.Built, c.Output = CheckFailed, output
		c.Why = "The project does not build with this connection: " + firstError(output)
	case check.Started(code, was):
		c.Why = brokenBefore
	default:
		c.Why = neverStarted
	}
	return c
}

// touched are the files that the work and its connection change together.
func (h *Head) touched(ctx context.Context, k kept, after string) (files []string, err error) {
	out, _, code := h.workers.Git(ctx, k.Top, "diff-tree", "-r", "-z", "--no-renames", "--name-only", k.JoinBase, after)
	if code != 0 {
		return nil, errors.New("Git could not compare the connection.")
	}
	return strings.Split(out, "\x00"), nil
}

// compile runs the compilers on a fresh copy of a commit. read has the languages that they read.
func (h *Head) compile(ctx context.Context, k kept, id, commit string) (code int, output string, read []string) {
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
		return -1, "", nil
	}
	from := []string{filepath.Join(k.Top, filepath.FromSlash(k.Sub))}
	if k.Path != "" { // a worker may have needed something new
		from = append([]string{k.folder().In(k.Sub)}, from...)
	}
	check.Borrow(f.Work, from...)
	command, read := check.Build(f.Work)
	if command == "" {
		return 0, "", nil
	}
	running, cancel := context.WithTimeout(ctx, 5*minute)
	defer cancel()
	out := &printed{tell: func(string) {}}
	h.awake.Works(id, true)
	defer h.awake.Works(id, false)
	code = h.runTests(running, f.Work, command, out)
	if running.Err() != nil {
		code = -1
	}
	return code, strings.TrimSpace(strings.ReplaceAll(out.end(), f.Work+string(filepath.Separator), "")), read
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
