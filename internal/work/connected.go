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

func (c Connected) words() string {
	switch {
	case c.Failed != "":
		return "The branch is not connected: " + c.Failed
	case c.Built == CheckFailed:
		return c.Why
	case c.Same:
		return "The project has this connection already, so nothing had to be changed for it."
	}
	return ""
}

// Told is what a window shows of a connected result before an Accept: whether the project still
// builds, and what the engine that connected it wrote. Run.Why says already when it does not build.
func (c *Connected) Told() string {
	if c == nil || c.Failed != "" {
		return ""
	}
	told := c.Why
	switch c.Built {
	case CheckPassed:
		told = "The project still builds with this connection."
	case CheckFailed:
		told = "The compiler does not take the project with this connection:\n" + c.Output
	}
	if c.Said != "" {
		told += "\nThe engine that connected it says:\n" + c.Said
	}
	return strings.TrimSpace(told)
}

// builds compiles the project as it is with the connection. What was broken before is not the
// connection's doing. It holds back no merge: the user sees it and decides.
func (h *Head) builds(ctx context.Context, j *job, k kept, before, after string) *Connected {
	c := &Connected{Built: CheckNotRun, Why: notBuilt}
	if changed, _, code := h.workers.Git(ctx, k.Top, "diff-tree", "-r", "-z", "--no-renames", "--name-status", before, after); code == 0 && changed == "" {
		c.Same = true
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
