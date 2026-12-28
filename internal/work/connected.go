package work

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/Zen1th53/marshal/internal/work/check"
	"github.com/Zen1th53/marshal/internal/work/workers"
)

const (
	buildOrder = "The project built before this connection and does not build with it. Files that are not named in the requests use what you changed. Leave what they call as it was, and add the use of the branch so that no other file has to change. If that cannot be done, say so at the end.\n"

	notBuilt     = "Marshal did not check whether the project still builds, because it knows no command for that here."
	neverStarted = "Marshal could not check whether the project still builds: the command for that did not start or took too long."
	brokenBefore = "The project did not build before this connection either, so Marshal cannot tell whether the connection broke something."
)

// words is one sentence for the card. A result that was not compiled must not look like one that was.
func (c Connected) words() string {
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
	code, output, known := h.compile(ctx, k, j.id+"-build", after)
	if !known {
		return c
	}
	switch {
	case code == 0:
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

// compile runs the compiler on a fresh copy of a commit.
func (h *Head) compile(ctx context.Context, k kept, id, commit string) (code int, output string, known bool) {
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
		return -1, "", true
	}
	from := []string{filepath.Join(k.Top, filepath.FromSlash(k.Sub))}
	if k.Path != "" { // a worker may have needed something new
		from = append([]string{k.folder().In(k.Sub)}, from...)
	}
	check.Borrow(f.Work, from...)
	command := check.Build(f.Work)
	if command == "" {
		return 0, "", false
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
	return code, strings.TrimSpace(strings.ReplaceAll(out.end(), f.Work+string(filepath.Separator), "")), true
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
