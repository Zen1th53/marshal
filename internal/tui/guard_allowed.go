package tui

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// guardPermitted is what the owner allowed the Marshal to do to the project's
// files. guardState.mu guards it, except due.
type guardPermitted struct {
	// open are the allowed calls that a look at the files has not settled yet.
	open []*guardCall
	// files are the full, real paths that an allowed call named or changed. Undo
	// never touches them. A later change that nobody allowed is still shown.
	files map[string]bool
	// due asks for a look at the files now.
	due atomic.Bool
}

// guardCall is one allowed call. A call that names no file, such as a command,
// owns what changes while it runs.
type guardCall struct {
	files []string
	over  bool
}

// now are the open calls as they are, for a look that begins.
func (p *guardPermitted) now() []guardCallNow {
	calls := make([]guardCallNow, len(p.open))
	for i, c := range p.open {
		calls[i] = guardCallNow{c, c.over}
	}
	return calls
}

// guardCallNow is a call as it was when a look began: only one that was over by
// then has nothing more to show in the next look.
type guardCallNow struct {
	*guardCall
	wasOver bool
}

// settle forgets the calls that are over.
func (p *guardPermitted) settle(calls []*guardCall) {
	p.open = slices.DeleteFunc(p.open, func(c *guardCall) bool { return c.over && slices.Contains(calls, c) })
}

// guardAllows notes a call that the owner allowed, before the Marshal's program
// hears of it.
func (w *Workspace) guardAllows(ask chattransport.PermissionAsk) (over func()) {
	if fileReadTools[strings.ToLower(strings.TrimSpace(ask.ToolName))] {
		return nil
	}
	files := guardAskedFiles(w.providerRoot(), ask)
	g, call := &w.guard, &guardCall{files: files}
	g.mu.Lock()
	g.allowed.open = append(g.allowed.open, call)
	g.allowed.keep(files...)
	g.mu.Unlock()
	return func() {
		g.mu.Lock()
		call.over = true
		g.mu.Unlock()
		g.allowed.due.Store(true)
	}
}

func (p *guardPermitted) keep(files ...string) {
	if p.files == nil {
		p.files = map[string]bool{}
	}
	for _, f := range files {
		p.files[f] = true
	}
}

// takeAllowed moves what the allowed calls changed into the baseline and out of
// the alert. The caller holds the lock; g.last is the look before snap.
func (g *guardState) takeAllowed(calls []guardCallNow, snap guardSnapshot) {
	if len(calls) == 0 {
		return
	}
	top := realGuardFile(snap.top)
	mine := func(p string) bool {
		full := filepath.Join(top, filepath.FromSlash(p))
		return slices.ContainsFunc(calls, func(c guardCallNow) bool {
			if c.files != nil {
				return slices.Contains(c.files, full)
			}
			before, was := g.last.files[p]
			return g.baseOK && (!was || before != snap.files[p])
		})
	}
	var taken []string
	for p := range snap.files {
		if mine(p) {
			taken = append(taken, p)
			g.allowed.keep(filepath.Join(top, filepath.FromSlash(p)))
		}
	}
	if g.baseOK && len(taken) > 0 {
		g.base.files = maps.Clone(g.base.files)
		if g.base.files == nil {
			g.base.files = map[string]guardEntry{}
		}
		for _, p := range taken {
			g.base.files[p] = snap.files[p]
		}
	}
	if a := g.alert; a != nil && len(taken) > 0 {
		a.paths = slices.DeleteFunc(slices.Clone(a.paths), func(p string) bool { return slices.Contains(taken, p) })
		if len(a.paths) == 0 {
			g.alert, g.armed = nil, false
		}
	}
	var over []*guardCall
	for _, c := range calls {
		if c.wasOver {
			over = append(over, c.guardCall)
		}
	}
	g.allowed.settle(over)
}

// untouchable are the paths of an alert that undo leaves alone: those that were
// changed before it, and those the owner allowed. now is the present look; a
// file that an allowed command is changing at this moment belongs to it too.
func (g *guardState) untouchable(a *guardAlert, now guardSnapshot) map[string]bool {
	keep := maps.Clone(a.wasDirty)
	if keep == nil {
		keep = map[string]bool{}
	}
	if len(g.allowed.files) == 0 && len(g.allowed.open) == 0 {
		return keep
	}
	allowed := g.allowedOf(a.paths, now.top)
	running := slices.ContainsFunc(g.allowed.open, func(c *guardCall) bool { return c.files == nil })
	for _, p := range a.paths {
		if allowed[p] || running && g.last.files[p] != now.files[p] {
			keep[p] = true
		}
	}
	return keep
}

// allowedOf are those of paths, relative to top, that the owner allowed in this
// session. g.mu is held.
func (g *guardState) allowedOf(paths []string, top string) map[string]bool {
	allowed := map[string]bool{}
	if len(g.allowed.files) == 0 {
		return allowed
	}
	top = realGuardFile(top)
	for _, p := range paths {
		if g.allowed.files[filepath.Join(top, filepath.FromSlash(p))] {
			allowed[p] = true
		}
	}
	return allowed
}

// guardAllowedNote is the Activity line for files that changed again after the
// owner allowed them. There is no undo to offer: it would take the allowed work
// too.
func guardAllowedNote(paths []string, prefix string) string {
	return "Files that you allowed changed again outside a run: " + guardShown(paths, prefix, 4) + " — undo leaves them. [K] keep"
}

func guardAllowedMarshalText(paths []string, prefix string) string {
	return marshalNotePrefix + "Files that the person had allowed changed again outside a run: " + guardShown(paths, prefix, 6) + ". The guard card shows it to the person. Do not open a second question about these files and do not undo them. If you changed them yourself, say so."
}

// guardAskedFiles are the files that a call says it writes, as full real paths,
// nil when it does not say which files it touches.
func guardAskedFiles(root string, ask chattransport.PermissionAsk) (files []string) {
	if !fileWriteTools[strings.ToLower(strings.TrimSpace(ask.ToolName))] {
		return nil
	}
	var targets []string
	if target, ok := askTargetPath(ask); ok {
		targets = append(targets, target)
	}
	var patch struct {
		Changes []struct {
			Path string `json:"path"`
			Kind struct {
				Move string `json:"move_path"`
			} `json:"kind"`
		} `json:"changes"`
	}
	if json.Unmarshal(ask.Input, &patch) == nil {
		for _, c := range patch.Changes {
			targets = append(targets, c.Path, c.Kind.Move)
		}
	}
	for _, target := range targets {
		if target == "" {
			continue
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(root, target)
		}
		target = filepath.Clean(target)
		// Writing through a link changes the file behind it; replacing the link
		// changes the link.
		for _, file := range []string{realGuardFile(target), filepath.Join(realGuardFile(filepath.Dir(target)), filepath.Base(target))} {
			if !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	return files
}

// realGuardFile is path with its links resolved, as far as it exists.
func realGuardFile(path string) string {
	rest := ""
	for dir := path; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if dir == filepath.Dir(dir) {
			return path
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}
