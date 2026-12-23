package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// The plan-only guard. The Marshal plans; workers implement in worktrees
// under .marshal/worktrees once the person accepts the architecture. Its
// only legitimate writes are under the project's .marshal/ directory. Where
// the Marshal's CLI can be started read-only it is (marshal_confine.go), and
// a change is then the person's own; where it cannot, a provider CLI can
// still edit the main tree when a goal reads "Build X". Nothing else writes
// the main tree while no run executes and no other agent window is open, so
// a project file that changes then is shown on the Board as a decision: keep
// it or undo exactly the listed files. When only the protocol stopped the
// Marshal, the Board says the Marshal changed them and recommends undo. The
// Marshal is told once per detection not to implement.
//
// What the owner allowed the Marshal to do on a permission card is his own
// decision already: it raises no card, and undo never touches it
// (guard_allowed.go).
//
// Detection is one git status per guardEvery, only while the Marshal chat
// is open and no run executes; the baseline is retaken whenever watching
// starts, so files already changed before are never reported.
//
// In the default edition's Manual work mode the guard does not watch at
// all: the Marshal chat is the owner's own coding assistant there, and his
// edits, commits and the chat's are his to make (guardLook).

// guardEvery is how often the guard looks at the main working tree.
var guardEvery = time.Minute

// guardEntry is one changed path as git status reports it: its two-letter
// porcelain status and a stamp of the file (size and modification time),
// so a second edit to an already-changed file is still seen.
type guardEntry struct {
	status string
	stamp  string
}

// guardSnapshot is the main working tree's changed paths: top is the
// repository's top directory, prefix the project's directory relative to
// it ("" when they are the same), head the repository's HEAD commit when
// readable, and files the changed paths relative to top in slash form.
type guardSnapshot struct {
	top, prefix, head string
	files             map[string]guardEntry
}

// guardAlert is one detection the person has not decided yet.
type guardAlert struct {
	at time.Time
	// paths are the changed paths relative to the repository's top,
	// sorted.
	paths []string
	// wasDirty is the paths already changed at the baseline: undo would
	// lose what was there before, so it never touches them.
	wasDirty map[string]bool
	// gen is the baseline the alert was found against.
	gen int
	// answered is the owner's answer to the Marshal's question about these
	// files when it chose an undo that has not happened yet; "" otherwise.
	answered string
	// allowed are the listed files that the owner allowed in this session, set
	// on the copy of guardPaint. Undo leaves them.
	allowed map[string]bool
	// byMarshal: nothing but the protocol stopped the Marshal chat writing
	// these files, so it made them; undo is the recommendation.
	byMarshal bool
}

// guardState is the guard's baseline and its pending alert.
type guardState struct {
	mu       sync.Mutex
	base     guardSnapshot
	baseOK   bool
	gen      int
	last     guardSnapshot
	alert    *guardAlert
	armed    bool
	busy     bool
	activity atomic.Bool
	// allowed is what the owner allowed the Marshal to do (guard_allowed.go).
	allowed guardPermitted
	// marshalWrites is what stops the open Marshal chat writing project
	// files, set when it is launched.
	marshalWrites marshalWriteMode
	// confinement is the evaluated launch/reattach confinement boundary;
	// Git detection remains independent of it.
	confinement marshalConfinementDecision
}

// guardSource is a test's seam for the working tree's status; nil runs
// git (readGuardStatus).
type guardSource func(ctx context.Context) (guardSnapshot, error)

// guardRunActive are the run states in which workers or merges may write
// the main tree: the guard does not watch then.
var guardRunActive = []marshal.RunState{marshal.Approved, marshal.Dispatching, marshal.Reviewing, marshal.Merging, marshal.Verifying}

// parseGuardStatus reads `git status --porcelain=v1 -z` output into
// changed paths, leaving out MARSHAL's own state (.marshal/) and anything
// outside the project's directory prefix.
func parseGuardStatus(out []byte, prefix string) map[string]guardEntry {
	files := map[string]guardEntry{}
	entries := strings.Split(string(out), "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 || entry[2] != ' ' {
			continue
		}
		status, path := entry[:2], entry[3:]
		if status[0] == 'R' || status[0] == 'C' {
			// The source path follows; the destination is what changed.
			i++
		}
		if !guardSafePath(path, prefix) {
			continue
		}
		files[path] = guardEntry{status: status}
	}
	return files
}

// guardUntrackedDirs is the untracked (not ignored) folders git status
// collapsed to one "dir/" entry.
func guardUntrackedDirs(out []byte) []string {
	var dirs []string
	entries := strings.Split(string(out), "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 || entry[2] != ' ' {
			continue
		}
		if entry[0] == 'R' || entry[0] == 'C' {
			i++
		}
		if entry[:2] == "??" && strings.HasSuffix(entry, "/") {
			dirs = append(dirs, entry[3:])
		}
	}
	return dirs
}

// guardGeneratedFile recognizes cache outputs by file name. A cache
// directory can also contain user work, including scripts and configuration.
func guardGeneratedFile(path string, mode os.FileMode) bool {
	if !mode.IsRegular() || mode.Perm()&0111 != 0 {
		return false
	}
	if strings.HasSuffix(path, ".pyc") {
		return true
	}
	switch filepath.Base(path) {
	case "nodeids", "lastfailed", "stepwise":
		return strings.HasSuffix(filepath.ToSlash(filepath.Dir(path)), "/.pytest_cache/v/cache") ||
			filepath.ToSlash(filepath.Dir(path)) == ".pytest_cache/v/cache"
	case "CACHEDIR.TAG":
		switch filepath.Base(filepath.Dir(path)) {
		case ".pytest_cache", ".mypy_cache", ".ruff_cache":
			return true
		}
	}
	return false
}

// guardSafePath reports whether path (relative to the repository's top,
// slash form) is a project file the guard may report or undo: clean,
// relative, inside the project's prefix, never in .git or MARSHAL's state.
func guardSafePath(path, prefix string) bool {
	if path == "" || strings.ContainsRune(path, 0) || strings.HasPrefix(path, "/") || filepath.IsAbs(path) || strings.HasSuffix(path, "/") {
		return false
	}
	if filepath.ToSlash(filepath.Clean(filepath.FromSlash(path))) != path {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." || part == "." || part == ".git" {
			return false
		}
	}
	rel := path
	if prefix != "" {
		if !strings.HasPrefix(path, prefix+"/") {
			return false
		}
		rel = strings.TrimPrefix(path, prefix+"/")
	}
	return !statepath.Reserved(path) && !statepath.Reserved(rel)
}

// guardChanged is the paths whose status or stamp differs from the
// baseline: new changes, and further changes to files already changed.
// A path the baseline had that is clean now is not a change to report.
func guardChanged(base, now map[string]guardEntry) []string {
	var out []string
	for p, e := range now {
		if b, ok := base[p]; !ok || b != e {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// guardUndo is what an undo does: remove the untracked new files, restore
// the tracked ones to HEAD, and leave the rest (kept) as they are.
type guardUndo struct {
	remove, restore, kept []string
}

// empty reports whether the undo would change nothing.
func (u guardUndo) empty() bool { return len(u.remove) == 0 && len(u.restore) == 0 }

// planGuardUndo selects what undo may touch: only paths in reported, only
// safe project paths, never one that was already changed at the baseline,
// and only an untracked new file (removed) or a tracked file modified,
// deleted or retyped (restored to HEAD). Anything else is kept.
func planGuardUndo(reported []string, wasDirty map[string]bool, now map[string]guardEntry, prefix string) guardUndo {
	var u guardUndo
	seen := map[string]bool{}
	for _, p := range reported {
		if seen[p] {
			continue
		}
		seen[p] = true
		e, changed := now[p]
		switch {
		case !guardSafePath(p, prefix) || wasDirty[p]:
			u.kept = append(u.kept, p)
		case !changed:
			// Already back as it was: nothing to undo.
		case e.status == "??" || e.status == "!!":
			u.remove = append(u.remove, p)
		case guardRestorable(e.status):
			u.restore = append(u.restore, p)
		default:
			u.kept = append(u.kept, p)
		}
	}
	return u
}

// guardRestorable is a tracked file's status that restoring it from HEAD
// undoes: modified, deleted or type-changed in the index or the tree, never
// added, renamed, copied or in conflict.
func guardRestorable(status string) bool {
	if len(status) != 2 || status == "  " {
		return false
	}
	for _, c := range status {
		if !strings.ContainsRune(" MDT", c) {
			return false
		}
	}
	return true
}

// readGuardStatus is the project's main working tree as git status shows
// it, with each changed file stamped.
func (w *Workspace) readGuardStatus(ctx context.Context) (guardSnapshot, error) {
	return guardStatusAt(ctx, w.providerRoot())
}

func guardStatusAt(ctx context.Context, root string) (guardSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	top, err := hostgit.Root(root)
	if err != nil {
		return guardSnapshot{}, err
	}
	prefix := ""
	if realTop, realRoot, err := guardRealPaths(top, root); err == nil && realRoot != realTop {
		rel, err := filepath.Rel(realTop, realRoot)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return guardSnapshot{}, errors.New("project is outside its repository")
		}
		prefix = filepath.ToSlash(rel)
	}
	cmd, err := hostgit.Command(ctx, top, "status", "--porcelain=v1", "--ignored=matching", "--ignore-submodules=all", "-z")
	if err != nil {
		return guardSnapshot{}, err
	}
	out, err := cmd.Output()
	if err != nil {
		return guardSnapshot{}, err
	}
	files := parseGuardStatus(out, prefix)
	// Without --untracked-files=all a new untracked folder is one entry; its
	// files are listed by a second call that honours the ignore rules, so
	// an ignored dependency folder (node_modules, target, .venv) is never
	// walked or stat-ed: it stays one entry and is not reported.
	if dirs := guardUntrackedDirs(out); len(dirs) > 0 {
		args := append([]string{"ls-files", "-z", "--others", "--exclude-standard", "--"}, dirs...)
		if listCmd, listErr := hostgit.Command(ctx, top, args...); listErr == nil {
			if listed, err := listCmd.Output(); err == nil {
				for _, path := range strings.Split(string(listed), "\x00") {
					if guardSafePath(path, prefix) {
						files[path] = guardEntry{status: "??"}
					}
				}
			}
		}
	}
	for p, e := range files {
		e.stamp = "gone"
		if fi, err := os.Lstat(filepath.Join(top, filepath.FromSlash(p))); err == nil {
			if full := filepath.Join(top, filepath.FromSlash(p)); isCodexSessionRule(full) || app.IsAgyGuardFile(full) {
				delete(files, p)
				continue
			}
			if (e.status == "??" || e.status == "!!") && guardGeneratedFile(p, fi.Mode()) {
				delete(files, p)
				continue
			}
			e.stamp = fmt.Sprintf("%d:%d:%s", fi.Size(), fi.ModTime().UnixNano(), fi.Mode())
		}
		files[p] = e
	}
	head := ""
	if headCmd, headErr := hostgit.Command(ctx, top, "rev-parse", "--verify", "HEAD"); headErr == nil {
		if headOut, err := headCmd.Output(); err == nil {
			head = strings.TrimSpace(string(headOut))
		}
	}
	return guardSnapshot{top: top, prefix: prefix, head: head, files: files}, nil
}

func guardRealPaths(top, root string) (string, string, error) {
	realTop, err := filepath.EvalSymlinks(top)
	if err != nil {
		return "", "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	return realTop, realRoot, nil
}

// guardWatching reports whether a main-tree change now can only come from
// the Marshal chat or the person: the Marshal chat is open, no run is
// executing and no other agent window (a worker, a native session) is.
func (w *Workspace) guardWatching() bool {
	if !w.nativeChatActive() {
		return false
	}
	w.mu.RLock()
	p := w.state.Marshal
	w.mu.RUnlock()
	if p != nil && slices.Contains(guardRunActive, p.Board.Run.State) {
		return false
	}
	return len(w.openProviderSessions()) == 0 && len(w.liveWorkers()) == 0
}

// Arm and disarm promptly. Look again on chat activity or repository
// changes, with a slow reconciliation for edits deep in the working tree.
func (w *Workspace) followGuard(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	var last time.Time
	var watching bool
	var previous [5]int64
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		stamp := hostgit.ObservationStamp(w.providerRoot())
		changed := stamp != previous
		previous = stamp
		if changed && !last.IsZero() {
			s := &w.v2m
			s.mu.Lock()
			s.repoAt, s.at = time.Time{}, time.Time{}
			s.mu.Unlock()
			w.requestRepaint()
		}
		on := w.guardWatching()
		if w.guardElsewhere(ctx) {
			w.guardStandDown()
			on = false
		}
		active := w.guard.activity.Swap(false)
		due := w.guard.allowed.due.Swap(false)
		if on != watching || last.IsZero() || on && due || on && (changed || time.Since(last) >= guardEvery || active && time.Since(last) >= 5*time.Second) {
			w.guardTick(ctx, on)
			last, watching = time.Now(), on
		} else if active && on {
			w.guard.activity.Store(true)
		}
	}
}

// guardLook is one guard look. In the default edition's Manual work mode
// it stands down instead: no baseline, no alert, no Activity line, no
// HEAD-moved evidence and no notice to the chat, and an alert left from
// before the switch is dropped so no stale undo/keep decision stays on the
// Board.
func (w *Workspace) guardLook(ctx context.Context) {
	if w.guardElsewhere(ctx) {
		w.guardStandDown()
		w.guardTick(ctx, false)
		return
	}
	w.guardTick(ctx, w.guardWatching())
}

// guardElsewhere reports a window that keeps no guard: in the default edition's
// Manual mode nobody does, and an attached window shows the card of its host. A
// second alert here would ask twice, and the answer would settle only one.
func (w *Workspace) guardElsewhere(ctx context.Context) bool {
	return w.followsHost() || w.manualChatFree(ctx)
}

// guardStandDown drops a pending guard alert and its armed undo.
func (w *Workspace) guardStandDown() {
	g := &w.guard
	g.mu.Lock()
	had := g.alert != nil
	g.alert, g.armed = nil, false
	g.mu.Unlock()
	if had {
		w.requestRepaint()
	}
}

// guardTick is one look: with watching false it only forgets the
// baseline; otherwise it takes the baseline, or compares against it and
// raises or updates the alert.
func (w *Workspace) guardTick(ctx context.Context, watching bool) {
	g := &w.guard
	if !watching {
		g.mu.Lock()
		g.baseOK = false
		g.allowed.settle(slices.Clone(g.allowed.open))
		g.mu.Unlock()
		return
	}
	read := w.guardSource
	if read == nil {
		read = w.readGuardStatus
	}
	g.mu.Lock()
	calls := g.allowed.now()
	g.mu.Unlock()
	snap, err := read(ctx)
	if err != nil || ctx.Err() != nil {
		return
	}
	g.mu.Lock()
	g.takeAllowed(calls, snap)
	g.last = snap
	if !g.baseOK {
		g.base, g.baseOK = snap, true
		g.gen++
		g.mu.Unlock()
		return
	}
	changed := guardChanged(g.base.files, snap.files)
	headMoved := g.base.head != "" && snap.head != "" && g.base.head != snap.head
	movedHead := snap.head
	movedTop := snap.top
	if headMoved {
		g.base.head = snap.head
	}
	raised, grew := false, false
	switch a := g.alert; {
	case a == nil && len(changed) > 0:
		was := map[string]bool{}
		for _, p := range changed {
			if _, ok := g.base.files[p]; ok {
				was[p] = true
			}
		}
		g.alert = &guardAlert{at: time.Now(), paths: changed, wasDirty: was, gen: g.gen, byMarshal: g.marshalWrites == marshalWritesUnblocked}
		raised = true
	case a != nil && a.gen == g.gen:
		// Against the same baseline the alert is exactly what differs
		// now; reverted files leave it, and with none left it goes.
		grew = len(slices.DeleteFunc(slices.Clone(changed), func(p string) bool { return slices.Contains(a.paths, p) })) > 0
		for _, p := range changed {
			if _, ok := g.base.files[p]; ok && !slices.Contains(a.paths, p) {
				a.wasDirty[p] = true
			}
		}
		a.paths = changed
		if len(changed) == 0 {
			g.alert, g.armed = nil, false
		}
	case a != nil:
		// The baseline was retaken (a run came and went): keep what is
		// listed and add what is new.
		for _, p := range changed {
			if !slices.Contains(a.paths, p) {
				a.paths = append(a.paths, p)
				if _, ok := g.base.files[p]; ok {
					a.wasDirty[p] = true
				}
				grew = true
			}
		}
		slices.Sort(a.paths)
	}
	var paths []string
	byMarshal, onlyAllowed := false, false
	if g.alert != nil {
		onlyAllowed = len(g.allowedOf(g.alert.paths, snap.top)) == len(g.alert.paths)
		paths = slices.Clone(g.alert.paths)
		byMarshal = g.alert.byMarshal
	}
	prefix := snap.prefix
	g.mu.Unlock()
	if raised || grew {
		text := guardNoteText(paths, prefix, byMarshal)
		if onlyAllowed {
			text = guardAllowedNote(paths, prefix)
		}
		w.addNote(text, true)
	}
	if headMoved {
		attr := attributeHistoricalCommit(ctx, movedTop, movedHead, nil, nil)
		summary := fmt.Sprintf("out-of-run HEAD change detected: commit=%s actor=%s source=%s", attr.Commit, attr.Actor, attr.Source)
		_, _ = w.recordOutsideRunEvidence(w.providerRoot(), "guard-head", summary, runtimeEvidenceMeta{
			Event:  "guard-head-moved",
			Source: "guard",
			Actor:  attr.Actor,
		})
		w.addNote("Repository HEAD moved outside a run ("+shortCommit(movedHead)+", actor: "+attr.Actor+").", true)
	}
	if raised {
		if onlyAllowed {
			w.tellMarshalGuardText(ctx, guardAllowedMarshalText(paths, prefix))
		} else {
			w.tellMarshalGuard(ctx, paths, prefix, byMarshal)
		}
	}
	w.requestRepaint()
}

// guardShown is the paths as the person reads them: relative to the
// project, the first few, then how many more.
func guardShown(paths []string, prefix string, limit int) string {
	shown := make([]string, 0, min(len(paths), limit))
	for _, p := range paths {
		if len(shown) == limit {
			break
		}
		if prefix != "" {
			p = strings.TrimPrefix(p, prefix+"/")
		}
		shown = append(shown, cleanBoard(p))
	}
	s := strings.Join(shown, ", ")
	if n := len(paths) - len(shown); n > 0 {
		s += fmt.Sprintf(" and %d more", n)
	}
	return s
}

// guardNoteText is the red Activity line for a detection.
func guardNoteText(paths []string, prefix string, byMarshal bool) string {
	if byMarshal {
		return "The Marshal changed project files while planning: " + guardShown(paths, prefix, 4) + " — only workers may change them. [u] undo (recommended)  [K] keep"
	}
	return "Project files changed outside a run (Marshal chat open): " + guardShown(paths, prefix, 4) + " — workers should implement. [u] undo  [K] keep"
}

// guardMarshalText is the one message the Marshal gets per detection.
func guardMarshalText(paths []string, prefix string, byMarshal bool) string {
	if byMarshal {
		return marshalNotePrefix + "You changed project files while planning: " + guardShown(paths, prefix, 6) + ". Only workers change project files, in worktrees after the architecture is accepted. Tell the person you changed project files and recommend undoing them with [u] on the Board. Never recommend keeping them. The guard card already asks the person to decide. Do not open a second question about these files and do not implement — record the goal and continue the protocol, writing only under .marshal/."
	}
	return marshalNotePrefix + "Project files changed outside a run while you plan: " + guardShown(paths, prefix, 6) + ". The guard card asks whether to keep or undo them. Do not open a second question about these files. If you changed any of them yourself, say so and recommend undo, never keep. Remember: do not implement. Record the goal and continue the protocol, writing only under .marshal/. Workers implement in worktrees after the architecture is accepted."
}

// tellMarshalGuard delivers the notice to the Marshal chat through the
// say path, which waits for the chat's idle prompt.
func (w *Workspace) tellMarshalGuard(ctx context.Context, paths []string, prefix string, byMarshal bool) {
	w.tellMarshalGuardText(ctx, guardMarshalText(paths, prefix, byMarshal))
}

// tellMarshalGuardText is one guard notice to the Marshal chat, through the test seam
// when one is set.
func (w *Workspace) tellMarshalGuardText(ctx context.Context, text string) {
	if w.guardTell != nil {
		w.guardTell(text)
		return
	}
	if !w.nativeChatActive() {
		return
	}
	w.noticeToMarshal(ctx, text)
}

// guardPaint is the alert for a paint, nil for none, and whether its undo
// waits for Enter with what it would do.
func (w *Workspace) guardPaint() (*guardAlert, string, bool, guardUndo) {
	g := &w.guard
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.alert == nil {
		return nil, "", false, guardUndo{}
	}
	a := *g.alert
	a.paths = slices.Clone(a.paths)
	a.allowed = g.allowedOf(a.paths, g.last.top)
	var u guardUndo
	if g.armed {
		u = planGuardUndo(a.paths, g.untouchable(&a, g.last), g.last.files, g.last.prefix)
	}
	return &a, g.last.prefix, g.armed, u
}

// handleGuardKey is the guard's keys on the Board while an alert waits:
// u arms the undo, which Enter runs and any other key cancels; K keeps
// the files. It takes nothing while no alert waits.
func (w *Workspace) handleGuardKey(event KeyEvent) bool {
	g := &w.guard
	g.mu.Lock()
	alert, armed := g.alert != nil, g.armed
	g.mu.Unlock()
	if !alert {
		return false
	}
	if armed {
		// Undo changes files: only a deliberate Enter, the next key a
		// moment after u, runs it (board_typing.go).
		if w.deliberateConfirm(w.boardUI.guardArm, event) {
			w.guardUndoNow()
			return true
		}
		w.guardDisarm()
		if w.tooSoonEnter(w.boardUI.guardArm, event) {
			w.memoryAnswer(tooSoonNote("nothing was undone", "Press u, then Enter a moment later."), false)
			return true
		}
		w.memoryAnswer("Undo cancelled; nothing changed.", false)
		return true
	}
	if event.Type != KeyRune || w.anyBodyView() || w.gateArmed() != "" {
		return false
	}
	switch event.Rune {
	case 'u':
		w.boardUI.guardArm = w.armKey(event)
		w.guardArm()
		return true
	case 'K':
		w.guardKeep()
		return true
	}
	return false
}

// guardArm arms the undo, or says why there is nothing to undo.
func (w *Workspace) guardArm() {
	g := &w.guard
	g.mu.Lock()
	if g.alert == nil {
		g.mu.Unlock()
		return
	}
	u := planGuardUndo(g.alert.paths, g.untouchable(g.alert, g.last), g.last.files, g.last.prefix)
	if u.empty() {
		g.mu.Unlock()
		w.memoryAnswer("Nothing here can be undone safely: the files were already changed before, you allowed them, or they are not new or tracked changes. [K] keeps them; change them by hand if needed.", false)
		return
	}
	g.armed = true
	g.mu.Unlock()
	w.requestRepaint()
}

func (w *Workspace) guardDisarm() {
	w.guard.mu.Lock()
	w.guard.armed = false
	w.guard.mu.Unlock()
	w.requestRepaint()
}

// guardKeep keeps the files: the alert goes and the next look takes them
// into the baseline. An open question the Marshal asked about them is
// answered with its keep choice, so neither card outlives the decision.
func (w *Workspace) guardKeep() {
	g := &w.guard
	g.mu.Lock()
	a := g.alert
	g.mu.Unlock()
	if !w.guardKeepAlert(a) {
		return
	}
	if card, i := w.askForGuard(a); card != nil && i >= 0 && w.nativeChatShown() {
		w.answerAsk(i)
	}
}

// guardKeepAlert keeps alert a's files when it is still the open alert, and
// reports whether it was.
func (w *Workspace) guardKeepAlert(a *guardAlert) bool {
	g := &w.guard
	g.mu.Lock()
	if a == nil || g.alert != a {
		g.mu.Unlock()
		return false
	}
	g.alert, g.armed, g.baseOK = nil, false, false
	prefix := g.last.prefix
	g.mu.Unlock()
	w.memoryAnswer("Kept: "+guardShown(a.paths, prefix, 6)+". The Board no longer lists them.", false)
	w.addNote("Kept project files changed outside a run: "+guardShown(a.paths, prefix, 4), false)
	return true
}

// guardAlertNow is the open alert, nil for none; its identity names it.
func (w *Workspace) guardAlertNow() *guardAlert {
	w.guard.mu.Lock()
	defer w.guard.mu.Unlock()
	return w.guard.alert
}

// guardAnswered records on alert a, while it is open, that the owner
// answered the Marshal's question about its files with an undo.
func (w *Workspace) guardAnswered(a *guardAlert, label string) {
	w.guard.mu.Lock()
	if w.guard.alert == a {
		a.answered = label
	}
	w.guard.mu.Unlock()
	w.requestRepaint()
}

// guardUndoNow runs the armed undo off the key path, against a fresh look
// at the tree, for exactly the alert's paths.
func (w *Workspace) guardUndoNow() {
	g := &w.guard
	g.mu.Lock()
	a := g.alert
	g.armed = false
	if a == nil || g.busy {
		g.mu.Unlock()
		return
	}
	g.busy = true
	paths := slices.Clone(a.paths)
	g.mu.Unlock()
	w.memoryAnswer("Undoing the listed files…", false)
	ok := w.startBackground(w.workers.context(), func(ctx context.Context) {
		defer func() {
			g.mu.Lock()
			g.busy = false
			g.mu.Unlock()
		}()
		read := w.guardSource
		if read == nil {
			read = w.readGuardStatus
		}
		snap, err := read(ctx)
		if err != nil {
			w.memoryAnswer("Undo failed, nothing changed: "+err.Error(), true)
			return
		}
		g.mu.Lock()
		keep := g.untouchable(a, snap)
		g.mu.Unlock()
		u := planGuardUndo(paths, keep, snap.files, snap.prefix)
		err = runGuardUndo(ctx, snap.top, u)
		// Resolve a question tied to this alert while the hosted question
		// reader can still associate it with the alert.
		if err == nil {
			if card, _ := w.askForGuard(a); card != nil {
				w.clearAsk()
			}
		}
		g.mu.Lock()
		if g.alert == a {
			g.alert = nil
		}
		g.baseOK = false
		g.mu.Unlock()
		msg := guardUndoSummary(u, snap.prefix)
		if err != nil {
			w.memoryAnswer("Undo stopped: "+err.Error()+". "+msg, true)
			w.addNote("Undo of project files changed outside a run stopped: "+err.Error(), true)
			return
		}
		w.memoryAnswer(msg, false)
		w.addNote(msg, false)
		w.tellMarshalGuardText(ctx, marshalNotePrefix+"The person chose undo on the guard card. "+msg+" The decision is settled. Continue the protocol without asking again or undoing more files.")
	})
	if !ok {
		g.mu.Lock()
		g.busy = false
		g.mu.Unlock()
	}
}

// guardUndoSummary says what an undo did.
func guardUndoSummary(u guardUndo, prefix string) string {
	var parts []string
	if len(u.remove) > 0 {
		parts = append(parts, "removed "+guardShown(u.remove, prefix, 6))
	}
	if len(u.restore) > 0 {
		parts = append(parts, "restored to HEAD "+guardShown(u.restore, prefix, 6))
	}
	if len(u.kept) > 0 {
		parts = append(parts, "left as they were "+guardShown(u.kept, prefix, 6))
	}
	if len(parts) == 0 {
		return "Undo: nothing left to undo."
	}
	return "Undo: " + strings.Join(parts, "; ") + "."
}

// runGuardUndo removes u.remove and restores u.restore from HEAD in the
// repository at top. Each path is checked again: safe, a file or link (not
// a directory), its directory inside the repository.
func runGuardUndo(ctx context.Context, top string, u guardUndo) error {
	if d := evaluateMarshalConfinement(marshalConfinementRequest{
		Surface:               surfaceRuntimeGitWriter,
		ExplicitOperatorGrant: true,
		Command:               "guard undo",
	}); !d.Allowed {
		return errors.New(d.Reason)
	}
	realTop, err := filepath.EvalSymlinks(top)
	if err != nil {
		return err
	}
	inside := func(p string) (string, error) {
		if !guardSafePath(p, "") {
			return "", fmt.Errorf("refusing %q", p)
		}
		abs := filepath.Join(top, filepath.FromSlash(p))
		dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
		if err != nil {
			return "", err
		}
		if dir != realTop && !strings.HasPrefix(dir, realTop+string(filepath.Separator)) {
			return "", fmt.Errorf("refusing %q: outside the project", p)
		}
		rel, _ := filepath.Rel(realTop, filepath.Join(dir, filepath.Base(abs)))
		if statepath.Reserved(filepath.ToSlash(rel)) {
			return "", fmt.Errorf("refusing %q: MARSHAL state", p)
		}
		return abs, nil
	}
	for _, p := range u.remove {
		abs, err := inside(p)
		if err != nil {
			return err
		}
		fi, err := os.Lstat(abs)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if fi.IsDir() {
			return fmt.Errorf("refusing %q: a directory", p)
		}
		if err := os.Remove(abs); err != nil {
			return err
		}
	}
	if len(u.restore) == 0 {
		return nil
	}
	args := []string{"checkout", "HEAD", "--"}
	for _, p := range u.restore {
		if _, err := inside(p); err != nil {
			return err
		}
		args = append(args, ":(literal)"+p)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd, err := hostgit.Command(ctx, top, args...)
	if err != nil {
		return err
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git checkout: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// clickGuard is a click on the guard's buttons, the keys' paths.
func (w *Workspace) clickGuard(action rune) {
	if w.attachedWindow() {
		w.pressOwnerCardInHost(decisionGuard, decisionGuard+":"+string(action))
		return
	}
	g := &w.guard
	g.mu.Lock()
	armed := g.armed
	g.mu.Unlock()
	switch action {
	case 'u':
		if armed {
			w.guardUndoNow()
		} else {
			w.guardArm()
		}
	case 'K':
		w.guardKeep()
	case 'n':
		w.guardDisarm()
	}
}

// guardCount is 1 while an alert waits, for the inbox's counts.
func (v boardVisual) guardCount() int {
	if v.guard != nil {
		return 1
	}
	return 0
}

// ownerWaits reports whether something waits for the person: a gate's
// reply, the guard's decision, an open ask card, a requirements card, an
// open change card, the quota card or the "what next?" card.
func (v boardVisual) ownerWaits() bool {
	return waitingGates(v.gates) > 0 || v.guard != nil || v.ask != nil || v.req != nil || v.change != nil || v.next != nil || v.quotaCardActive()
}

// commitActorAttribution records whether a historical Git commit could be
// attributed from retained guard, provider, reflog or commit evidence. When no
// retained evidence identifies an actor, Actor is recorded as "unknown".
type commitActorAttribution struct {
	Commit     string `json:"commit"`
	Actor      string `json:"actor"`
	Source     string `json:"source"`
	Evidence   string `json:"evidence,omitempty"`
	Identified bool   `json:"identified"`
}

func shortCommit(commit string) string {
	commit = strings.TrimSpace(commit)
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func normalizeAttributedActor(actor string) string {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return ""
	}
	low := strings.ToLower(actor)
	switch low {
	case "unknown", "none", "n/a", "marshal":
		return ""
	}
	return RedactContent(actor, nil)
}

func extractEvidenceRecordActor(record, commit string) string {
	commit = strings.TrimSpace(commit)
	if commit == "" || record == "" {
		return ""
	}
	short := shortCommit(commit)
	if !strings.Contains(record, commit) && (len(short) < 7 || !strings.Contains(record, short)) {
		return ""
	}
	for _, field := range strings.Fields(record) {
		for _, prefix := range []string{"actor=", "actor:", "marshal-actor:"} {
			if strings.HasPrefix(strings.ToLower(field), prefix) {
				if actor := normalizeAttributedActor(field[len(prefix):]); actor != "" {
					return actor
				}
			}
		}
	}
	return ""
}

func matchRetainedEvidenceFiles(root, commit, wantSource string) (actor, evidenceFile string) {
	if root == "" || commit == "" {
		return "", ""
	}
	dir := filepath.Join(root, statepath.DirName, "evidence")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	short := shortCommit(commit)
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".meta.json") {
			continue
		}
		metaPath := filepath.Join(dir, name)
		if statepath.CheckPath(root, metaPath) != nil {
			continue
		}
		data, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var receipt runtimeEvidenceReceipt
		if json.Unmarshal(data, &receipt) != nil {
			continue
		}
		if wantSource != "" && !strings.Contains(strings.ToLower(receipt.Source), wantSource) {
			continue
		}
		candActor := normalizeAttributedActor(receipt.Actor)
		if candActor == "" {
			continue
		}
		// Match commit in metadata or companion text file.
		if strings.Contains(string(data), commit) || (len(short) >= 7 && strings.Contains(string(data), short)) {
			return candActor, name
		}
		if validEvidenceIdentifier(receipt.Timestamped) {
			path := filepath.Join(dir, receipt.Timestamped)
			if statepath.CheckPath(root, path) != nil {
				continue
			}
			body, err := os.ReadFile(path)
			if err == nil && (strings.Contains(string(body), commit) || (len(short) >= 7 && strings.Contains(string(body), short))) {
				return candActor, receipt.Timestamped
			}
		}
	}
	return "", ""
}

// attributeHistoricalCommit attributes a historical Git commit ONLY when
// retained guard, provider, reflog or explicit commit attribution evidence
// identifies the actor; otherwise it records Actor as "unknown".
func attributeHistoricalCommit(ctx context.Context, root, commit string, guardRecords, providerRecords []string) commitActorAttribution {
	commit = strings.TrimSpace(commit)
	out := commitActorAttribution{
		Commit:     commit,
		Actor:      "unknown",
		Source:     "unknown",
		Identified: false,
	}
	if commit == "" {
		return out
	}
	for _, rec := range guardRecords {
		if actor := extractEvidenceRecordActor(rec, commit); actor != "" {
			return commitActorAttribution{Commit: commit, Actor: actor, Source: "guard", Evidence: RedactContent(rec, nil), Identified: true}
		}
	}
	if actor, file := matchRetainedEvidenceFiles(root, commit, "guard"); actor != "" {
		return commitActorAttribution{Commit: commit, Actor: actor, Source: "guard", Evidence: file, Identified: true}
	}
	for _, rec := range providerRecords {
		if actor := extractEvidenceRecordActor(rec, commit); actor != "" {
			return commitActorAttribution{Commit: commit, Actor: actor, Source: "provider", Evidence: RedactContent(rec, nil), Identified: true}
		}
	}
	if actor, file := matchRetainedEvidenceFiles(root, commit, "provider"); actor != "" {
		return commitActorAttribution{Commit: commit, Actor: actor, Source: "provider", Evidence: file, Identified: true}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if root != "" {
		if cmd, err := hostgit.Command(ctx, root, "reflog", "--format=%H\t%gs"); err == nil {
			if raw, err := cmd.Output(); err == nil {
				for _, line := range strings.Split(string(raw), "\n") {
					hash, msg, ok := strings.Cut(line, "\t")
					if !ok || strings.TrimSpace(hash) != commit {
						continue
					}
					if actor := extractEvidenceRecordActor(hash+" "+msg, commit); actor != "" {
						return commitActorAttribution{Commit: commit, Actor: actor, Source: "reflog", Evidence: RedactContent(strings.TrimSpace(msg), nil), Identified: true}
					}
				}
			}
		}
		if cmd, err := hostgit.Command(ctx, root, "show", "-s", "--format=%B", commit); err == nil {
			if raw, err := cmd.Output(); err == nil {
				for _, line := range strings.Split(string(raw), "\n") {
					trimmed := strings.TrimSpace(line)
					for _, prefix := range []string{"Marshal-Actor:"} {
						if len(trimmed) > len(prefix) && strings.EqualFold(trimmed[:len(prefix)], prefix) {
							if actor := normalizeAttributedActor(trimmed[len(prefix):]); actor != "" {
								return commitActorAttribution{Commit: commit, Actor: actor, Source: "commit", Evidence: RedactContent(trimmed, nil), Identified: true}
							}
						}
					}
				}
			}
		}
	}
	return out
}

// refuseOutOfRunEvidenceCommit enforces that out-of-run evidence ingestion
// never commits to the project's Git repository.
func refuseOutOfRunEvidenceCommit(edition, platform string) error {
	d := evaluateMarshalConfinement(marshalConfinementRequest{
		Edition:  edition,
		Platform: platform,
		Surface:  surfaceRuntimeGitWriter,
		Rights:   marshal.RightsReadOnly,
		Command:  "git commit -m evidence",
	})
	if !d.Allowed {
		return errors.New(d.Reason)
	}
	return nil
}
