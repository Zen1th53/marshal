package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/permission"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/usage"
)

type projectScan struct {
	Language      string
	Files         int
	Branch        string
	Changed       int
	Worktrees     int
	Unmerged      []string
	ActiveRun     *scanRun
	EarlierRuns   int
	Sessions      []scanSessions
	Limits        []scanLimit
	Knowledge     string
	KnowledgeErr  error
	KnowledgeRoot string
}

type scanRun struct {
	Title string
	Done  int
	Total int
	State marshal.RunState
}

type scanSessions struct {
	Provider   string
	Loaded     int
	Found      int
	NeedsGrant bool
}

type scanLimit struct {
	Provider    string
	LeftPercent int
	Known       bool
}

type scanGit struct {
	Branch  string
	Changed int
}

type scanFiles struct {
	Language string
	Files    int
}

var languageByExt = map[string]string{
	".go":    "Go",
	".ts":    "TypeScript",
	".tsx":   "TypeScript",
	".js":    "JavaScript",
	".jsx":   "JavaScript",
	".py":    "Python",
	".rs":    "Rust",
	".java":  "Java",
	".kt":    "Kotlin",
	".rb":    "Ruby",
	".php":   "PHP",
	".cs":    "C#",
	".c":     "C",
	".h":     "C",
	".cc":    "C++",
	".cpp":   "C++",
	".hpp":   "C++",
	".swift": "Swift",
}

var launchScanPartTimeout = 5 * time.Second

// launchActiveRuns records, per project root, whether the launch scan found a
// non-closed run in the store, for the launch steps that treat a project
// with work in flight differently from a fresh one.
var launchActiveRuns sync.Map // root (string) -> bool

func setLaunchActiveRun(root string, active bool) {
	if root == "" {
		return
	}
	launchActiveRuns.Store(root, active)
}

// launchActiveRun reports whether the last launch scan of root found an active
// run. It is false until a scan has run and false when the scan could not
// read the run, so an unknown scan never forces a resume cue.
func launchActiveRun(root string) bool {
	v, ok := launchActiveRuns.Load(root)
	if !ok {
		return false
	}
	active, _ := v.(bool)
	return active
}

// scanTitleMaxRunes bounds the active run's title in the briefing; the title
// is the first line of the owner's request and can be a whole paragraph.
const scanTitleMaxRunes = 80

var launchScanParts = struct {
	git       func(ctx context.Context, root string) (scanGit, error)
	files     func(ctx context.Context, root string) (scanFiles, error)
	worktrees func(ctx context.Context, root string) (int, error)
	unmerged  func(ctx context.Context, root string) ([]string, error)
	run       func(ctx context.Context, w *Workspace, root string) (*scanRun, error)
	runs      func(ctx context.Context, root string) (int, error)
	limits    func(ctx context.Context, w *Workspace) ([]scanLimit, error)
	knowledge func(ctx context.Context, w *Workspace, root string) (string, error)
}{
	git:       defaultScanGit,
	files:     defaultScanFiles,
	worktrees: defaultScanWorktrees,
	unmerged:  defaultScanUnmerged,
	run:       defaultScanRun,
	runs:      defaultScanRuns,
	limits:    defaultScanLimits,
	knowledge: defaultScanKnowledge,
}

// scanGitOutput runs one read-only Git query for the launch scan. Optional
// locks are off, so git status never refreshes or rewrites the index.
func scanGitOutput(ctx context.Context, root string, args ...string) ([]byte, error) {
	return scanGitOutputInput(ctx, root, nil, args...)
}

func scanGitOutputInput(ctx context.Context, root string, stdin []byte, args ...string) ([]byte, error) {
	cmd, err := hostgit.Command(ctx, root, args...)
	if err != nil {
		return nil, err
	}
	cmd.Env = append(cmd.Env, "GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = 100 * time.Millisecond
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	return cmd.Output()
}

func defaultScanGit(ctx context.Context, root string) (scanGit, error) {
	outBranch, err := scanGitOutput(ctx, root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return scanGit{}, err
	}
	branch := strings.TrimSpace(string(outBranch))

	outStatus, err := scanGitOutput(ctx, root, "status", "--porcelain")
	if err != nil {
		return scanGit{}, err
	}
	lines := strings.Split(strings.TrimSpace(string(outStatus)), "\n")
	changed := 0
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			changed++
		}
	}
	return scanGit{Branch: branch, Changed: changed}, nil
}

func defaultScanFiles(ctx context.Context, root string) (scanFiles, error) {
	out, err := scanGitOutput(ctx, root, "ls-files", "-z")
	if err != nil {
		return scanFiles{}, err
	}
	counts := make(map[string]int)
	total := 0
	for _, line := range strings.Split(string(out), "\x00") {
		// Marshal's own files are not the person's project: a folder Marshal
		// just set up is an empty project, not a mixed one.
		if line == "" || project.MarshalOwnedFile(root, line) {
			continue
		}
		total++
		if lang, ok := languageByExt[strings.ToLower(filepath.Ext(line))]; ok {
			counts[lang]++
		}
	}
	return scanFiles{Language: dominantLanguage(counts), Files: total}, nil
}

// dominantLanguage is the mapped language with the most files, ties broken
// by name so the result is stable. Files with other extensions (docs,
// configuration) do not outvote the code; with no mapped file it is mixed.
func dominantLanguage(counts map[string]int) string {
	best, bestCount := "mixed", 0
	for lang, count := range counts {
		if count > bestCount || (count == bestCount && lang < best) {
			best, bestCount = lang, count
		}
	}
	return best
}

func defaultScanWorktrees(ctx context.Context, root string) (int, error) {
	out, err := scanGitOutput(ctx, root, "worktree", "list", "--porcelain")
	if err != nil {
		return 0, err
	}
	lines := strings.Split(string(out), "\n")
	worktrees := 0
	for _, l := range lines {
		if strings.HasPrefix(l, "worktree ") {
			worktrees++
		}
	}
	return max(0, worktrees-1), nil
}

func defaultScanUnmerged(ctx context.Context, root string) ([]string, error) {
	out, err := scanGitOutput(ctx, root, "for-each-ref", "--format=%(refname:short)", "refs/heads", "--no-merged", "HEAD")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	var unmerged []string
	for _, l := range lines {
		b := strings.TrimSpace(l)
		if b == "" || isMarshalBranch(b) {
			continue
		}
		// git --no-merged only checks commit ancestry, so squash-merged and
		// cherry-picked branches still appear. Skip any branch whose changes
		// are already in HEAD so the Marshal does not ask about finished work.
		merged, err := branchChangesInHead(ctx, root, b)
		if err != nil {
			return nil, err
		}
		if merged {
			continue
		}
		unmerged = append(unmerged, b)
	}
	return unmerged, nil
}

// branchChangesInHead reports, strictly read-only, whether branch's changes
// are already present in HEAD (for example after a squash-merge or
// cherry-pick). Only context cancellation is returned as an error; other git
// failures (such as an orphan branch with no merge-base) conservatively report
// the branch as unmerged.
func branchChangesInHead(ctx context.Context, root, branch string) (bool, error) {
	ref := "refs/heads/" + branch

	// 1. Per-commit patch-id equivalence: catches single-commit squash-merges,
	// cherry-picks, and rebased branches even if HEAD later edited the same files.
	if out, err := scanGitOutput(ctx, root, "cherry", "HEAD", ref); err == nil {
		hasUnique := false
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "+") {
				hasUnique = true
				break
			}
		}
		if !hasUnique {
			return true, nil
		}
	} else if ctx.Err() != nil {
		return false, ctx.Err()
	}

	// 2. Paths changed by branch since its merge-base with HEAD. Passing
	// --no-renames ensures both source and destination paths of a rename are
	// checked against HEAD.
	changedOut, err := scanGitOutput(ctx, root, "diff", "--no-renames", "--name-only", "-z", "HEAD..."+ref)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	var paths []string
	for _, p := range strings.Split(string(changedOut), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return true, nil
	}

	// 3. Tree diff to HEAD restricted to the branch's paths: catches
	// multi-commit squash-merges whose files match HEAD as-is.
	treeMatches := true
	const pathChunk = 200
	for i := 0; i < len(paths); i += pathChunk {
		end := min(i+pathChunk, len(paths))
		args := make([]string, 0, 4+end-i)
		args = append(args, "diff", "--name-only", "HEAD", ref, "--")
		args = append(args, paths[i:end]...)
		diffOut, err := scanGitOutput(ctx, root, args...)
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			treeMatches = false
			break
		}
		if len(bytes.TrimSpace(diffOut)) > 0 {
			treeMatches = false
			break
		}
	}
	if treeMatches {
		return true, nil
	}

	// 4. Squashed patch-id match: catches a multi-commit squash-merge even
	// when later commits on HEAD modified the same files.
	branchDiff, err := scanGitOutput(ctx, root, "diff", "--no-renames", "HEAD..."+ref)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	branchPatchOut, err := scanGitOutputInput(ctx, root, branchDiff, "patch-id", "--stable")
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	branchPatchID := firstField(string(branchPatchOut))
	if branchPatchID == "" {
		return false, nil
	}
	baseOut, err := scanGitOutput(ctx, root, "merge-base", "HEAD", ref)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	base := strings.TrimSpace(string(baseOut))
	if base == "" {
		return false, nil
	}
	// Any squash commit of branch on HEAD must have touched paths[0].
	revOut, err := scanGitOutput(ctx, root, "rev-list", "--first-parent", "--no-merges", "-n", "200", base+"..HEAD", "--", paths[0])
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	shas := strings.Fields(string(revOut))
	if len(shas) == 0 {
		return false, nil
	}
	showArgs := make([]string, 0, 3+len(shas))
	showArgs = append(showArgs, "show", "--format=commit %H", "-p", "--no-renames")
	showArgs = append(showArgs, shas...)
	commitsDiff, err := scanGitOutput(ctx, root, showArgs...)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	headPatches, err := scanGitOutputInput(ctx, root, commitsDiff, "patch-id", "--stable")
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	for _, line := range strings.Split(string(headPatches), "\n") {
		if firstField(line) == branchPatchID {
			return true, nil
		}
	}
	return false, nil
}

func firstField(line string) string {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func isMarshalBranch(name string) bool {
	if strings.HasPrefix(name, "marshal/") ||
		strings.HasPrefix(name, "marshal-extreme/") ||
		strings.HasPrefix(name, "limited-") {
		return true
	}
	if statepath.RefName != "" && strings.HasPrefix(name, statepath.RefName+"/") {
		return true
	}
	if statepath.LegacyRefName != "" && strings.HasPrefix(name, statepath.LegacyRefName+"/") {
		return true
	}
	return false
}

func defaultScanRun(ctx context.Context, w *Workspace, root string) (*scanRun, error) {
	if w == nil {
		return nil, nil
	}
	st := w.store
	if st == nil && w.runtime != nil {
		st = w.runtime.Store()
	}
	if st == nil {
		return nil, nil
	}
	projectID := w.projectID
	if projectID == "" && w.runtime != nil {
		projectID = w.runtime.ProjectID()
	}
	if projectID == "" {
		return nil, nil
	}

	_, record, err := st.LatestMarshalRun(ctx, projectID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	r := record.Value
	if r.State == "" || r.State == marshal.Closed {
		return nil, nil
	}

	total := len(r.Tasks)
	done := 0
	for _, t := range r.Tasks {
		if t.State == marshal.Merged {
			done++
		}
	}

	return &scanRun{
		Title: extractPlanTitle(r),
		Done:  done,
		Total: total,
		State: r.State,
	}, nil
}

// extractPlanTitle is the run's title for the briefing, at most
// scanTitleMaxRunes long.
func extractPlanTitle(r marshal.Run) string {
	title := planTitleLine(r)
	if runes := []rune(title); len(runes) > scanTitleMaxRunes {
		title = strings.TrimSpace(string(runes[:scanTitleMaxRunes])) + "…"
	}
	return title
}

func planTitleLine(r marshal.Run) string {
	if r.GoalBinding != "" {
		line := strings.TrimSpace(strings.Split(r.GoalBinding, "\n")[0])
		line = strings.TrimPrefix(line, "#")
		line = strings.TrimSpace(line)
		line = strings.Trim(line, `"'`)
		if line != "" {
			return line
		}
	}
	if r.Pack != nil && r.Pack.Requirements != "" {
		for _, l := range strings.Split(r.Pack.Requirements, "\n") {
			l = strings.TrimSpace(l)
			l = strings.TrimPrefix(l, "#")
			l = strings.TrimSpace(l)
			l = strings.Trim(l, `"'`)
			if l != "" {
				return l
			}
		}
	}
	if len(r.Tasks) > 0 && r.Tasks[0].Title != "" {
		return r.Tasks[0].Title
	}
	return "plan"
}

func defaultScanRuns(ctx context.Context, root string) (int, error) {
	pattern := filepath.Join(root, statepath.DirName, "marshal", "runs", "*", "plan")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.IsDir() {
			count++
		}
	}
	return count, nil
}

func defaultScanLimits(ctx context.Context, w *Workspace) ([]scanLimit, error) {
	if w == nil {
		return nil, nil
	}
	now := time.Now()
	quotas := usage.DispatchQuotas(w.readUsage(now))
	limits := make([]scanLimit, 0, len(quotas))
	for _, q := range quotas {
		if !q.Known {
			limits = append(limits, scanLimit{Provider: q.Provider, Known: false})
			continue
		}
		win, ok := q.BindingAt(now)
		if !ok || !win.Known() {
			limits = append(limits, scanLimit{Provider: q.Provider, Known: false})
			continue
		}
		limits = append(limits, scanLimit{
			Provider:    q.Provider,
			LeftPercent: usageLeft(win),
			Known:       true,
		})
	}
	return limits, nil
}

func defaultScanKnowledge(ctx context.Context, w *Workspace, root string) (string, error) {
	if w == nil || w.runtime == nil {
		return "", nil
	}
	owner := w.runtime.ProjectRoot()
	if root != owner {
		rel, err := filepath.Rel(filepath.Join(owner, statepath.DirName, "worktrees"), root)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", nil
		}
	}
	// The launch scan never starts the project knowledge index or reads the
	// folder for it: it uses knowledge only when an index some function
	// already asked for is complete, and otherwise records it as not read
	// yet. The planner reads project_context for its goal before approval.
	st := w.runtime.KnowledgeIndexStatus()
	if st.Indexing {
		if line := st.ProgressLine(); line != "" {
			return "", fmt.Errorf("%w (%s)", app.ErrKnowledgeIndexing, line)
		}
		return "", app.ErrKnowledgeIndexing
	}
	if !st.Done || st.Err != nil {
		return "", errKnowledgeNotReadYet
	}
	return projectKnowledgeFetch(ctx, w.runtime, root)
}

func (w *Workspace) runLaunchScan(ctx context.Context, root string) projectScan {
	var scan projectScan
	scan.KnowledgeRoot = root
	parts := launchScanParts

	var wg sync.WaitGroup
	var mu sync.Mutex

	timeout := launchScanPartTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	// runPart runs one part in its own goroutine with its own timeout. The
	// part hands back a function that applies its result; it is applied only
	// when the part finished in time, so a part still running after its
	// timeout never touches the scan. A failed or timed-out part is unknown.
	runPart := func(step string, action func(context.Context) (func(), error), onUnknown func(error)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer w.noteLaunchStep(step)
			partCtx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			type outcome struct {
				apply func()
				err   error
			}
			done := make(chan outcome, 1)
			go func() {
				apply, err := action(partCtx)
				done <- outcome{apply, err}
			}()
			var got outcome
			select {
			case got = <-done:
			case <-partCtx.Done():
				got.err = partCtx.Err()
			}
			mu.Lock()
			defer mu.Unlock()
			if got.err != nil || got.apply == nil {
				onUnknown(got.err)
				return
			}
			got.apply()
		}()
	}

	runPart("git", func(c context.Context) (func(), error) {
		res, err := parts.git(c, root)
		return func() { scan.Branch, scan.Changed = res.Branch, res.Changed }, err
	}, func(error) { scan.Branch, scan.Changed = "unknown", -1 })

	runPart("git", func(c context.Context) (func(), error) {
		res, err := parts.files(c, root)
		return func() { scan.Language, scan.Files = res.Language, res.Files }, err
	}, func(error) { scan.Language, scan.Files = "unknown", -1 })

	runPart("git", func(c context.Context) (func(), error) {
		res, err := parts.worktrees(c, root)
		return func() { scan.Worktrees = res }, err
	}, func(error) { scan.Worktrees = -1 })

	runPart("git", func(c context.Context) (func(), error) {
		res, err := parts.unmerged(c, root)
		return func() { scan.Unmerged = res }, err
	}, func(error) { scan.Unmerged = []string{"unknown"} })

	runPart("state", func(c context.Context) (func(), error) {
		res, err := parts.run(c, w, root)
		return func() { scan.ActiveRun = res }, err
	}, func(error) { scan.ActiveRun = &scanRun{State: "unknown"} })

	runPart("state", func(c context.Context) (func(), error) {
		res, err := parts.runs(c, root)
		return func() { scan.EarlierRuns = res }, err
	}, func(error) { scan.EarlierRuns = -1 })

	runPart("limits", func(c context.Context) (func(), error) {
		res, err := parts.limits(c, w)
		return func() { scan.Limits = res }, err
	}, func(error) { scan.Limits = nil })

	runPart("knowledge", func(c context.Context) (func(), error) {
		res, err := parts.knowledge(c, w, root)
		return func() { scan.Knowledge, scan.KnowledgeErr = res, nil }, err
	}, func(err error) {
		if err == nil {
			err = context.DeadlineExceeded
		}
		scan.Knowledge, scan.KnowledgeErr = "", err
	})

	// Earlier provider history is loaded within one shared launch budget. In
	// governed builds, inspect only whether the project folder exists until a
	// stored read grant authorizes inventory and transcript reads.
	type sessionsResult struct{ sessions []scanSessions }
	sessionsDone := make(chan sessionsResult, 1)
	go func() {
		sessionsDone <- sessionsResult{sessions: w.scanEarlierSessions(ctx, root)}
	}()

	wg.Wait()
	select {
	case result := <-sessionsDone:
		scan.Sessions = result.sessions
	case <-ctx.Done():
	}
	// The run part reports an active run only as a real non-closed run; its
	// failure sentinel carries State "unknown" and must not open with Continue.
	setLaunchActiveRun(root, scan.ActiveRun != nil && scan.ActiveRun.State != "unknown")
	if w != nil {
		w.launch.mu.Lock()
		w.launch.scan = scan
		w.launch.mu.Unlock()
	}
	return scan
}

func (w *Workspace) scanEarlierSessions(ctx context.Context, root string) []scanSessions {
	prefs, err := settingscatalog.ReadScopedPreference(filepath.Join(root, ".marshal", "session-import"), "session-import")
	if err == nil && settingscatalog.Preference(prefs, "session-import") == "off" {
		return nil
	}

	if w == nil || w.runtime == nil {
		return nil
	}
	budget, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	providers := []string{"claude", "codex"}
	out := make([]scanSessions, 0, len(providers))
	for i, provider := range providers {
		if budget.Err() != nil {
			break
		}
		// Report progress as each provider's earlier-session check finishes,
		// since scanning history is often the slowest part of startup.
		deferStep := func(done int) { w.noteLaunchCount("history", done, len(providers)) }
		folder := w.runtime.EarlierWorkFolder(provider)
		if folder == "" {
			deferStep(i + 1)
			continue
		}
		if !w.runtime.HasReadGrant(folder) {
			if launchEarlierWorkThroughQueue {
				// Shipped passes undecided reads, so a refusal here is an
				// explicit operator denial, which wins: never queue past it.
				deferStep(i + 1)
				continue
			}
			if _, err := os.Stat(folder); err != nil {
				deferStep(i + 1)
				continue
			}
			sess := scanSessions{Provider: provider, NeedsGrant: true}
			out = append(out, sess)
			w.permissions.mu.Lock()
			if w.permissions.continuations == nil {
				w.permissions.continuations = make(map[string]string)
			}
			w.permissions.continuations[filepath.Clean(folder)] = provider
			w.permissions.mu.Unlock()
			w.queuePermission(permission.Request{Kind: "read", Object: folder, Scope: "this project, until revoked, read-only", Who: "Marshal", Reason: "Load earlier " + provider + " work for this project", ContinuationProvider: provider})
			deferStep(i + 1)
			continue
		}
		listCtx, listCancel := context.WithTimeout(budget, 10*time.Second)
		inventory, err := w.runtime.Sessions(listCtx, provider)
		listCancel()
		if err != nil {
			w.RecordActivity(fmt.Sprintf("Couldn't list earlier %s sessions: %s.", provider, shortLaunchError(err)))
			deferStep(i + 1)
			continue
		}
		found := 0
		for _, session := range inventory.Native {
			if session.Provider == provider {
				found++
			}
		}
		if found == 0 {
			deferStep(i + 1)
			continue
		}
		sess := scanSessions{Provider: provider, Found: found}
		out = append(out, sess)
		if !launchEarlierWorkThroughQueue {
			// Governed: a stored operator grant already decided this read, as
			// for /continue; queueing it again would re-ask the operator.
			if _, err := w.continueEarlierWork(budget, provider, folder); err == nil {
				out[len(out)-1].Loaded = found
				w.RecordActivity(loadedEarlierSessionsLine(provider, found))
			}
			deferStep(i + 1)
			continue
		}
		wait := make(chan error, 1)
		w.permissions.mu.Lock()
		if w.permissions.continuationDone == nil {
			w.permissions.continuationDone = make(map[string]chan error)
		}
		w.permissions.continuationDone[filepath.Clean(folder)] = wait
		w.permissions.mu.Unlock()
		w.queuePermission(permission.Request{Kind: "read", Object: folder, Scope: "this project, until revoked, read-only", Who: "Marshal", Reason: "Load earlier " + provider + " work for this project", ContinuationProvider: provider})
		select {
		case err := <-wait:
			if err == nil {
				for i := range out {
					if out[i].Provider == provider {
						out[i].Loaded = found
					}
				}
				w.RecordActivity(loadedEarlierSessionsLine(provider, found))
			}
			deferStep(i + 1)
		case <-budget.Done():
			return out
		}
	}
	return out
}

func shortLaunchError(err error) string {
	if err == nil {
		return "unavailable"
	}
	message := strings.Join(strings.Fields(err.Error()), " ")
	if message == "" {
		return "unavailable"
	}
	if len(message) > 120 {
		message = message[:120]
	}
	return message
}

func loadedEarlierSessionsLine(provider string, count int) string {
	name := "Claude"
	if provider == "codex" {
		name = "Codex"
	}
	noun := "sessions"
	if count == 1 {
		noun = "session"
	}
	return fmt.Sprintf("Loaded %d earlier %s %s for this project.", count, name, noun)
}

// earlierWorkFailedLine is the Activity line for earlier provider work that
// could not be loaded. The run does not depend on it.
func earlierWorkFailedLine(provider string, err error) string {
	name := "Claude"
	if provider == "codex" {
		name = "Codex"
	}
	return fmt.Sprintf("Couldn't load earlier %s work for this project (%s). The run does not need it.", name, shortLaunchError(err))
}

func (w *Workspace) finishEarlierContinuation(folder string, err error) {
	key := filepath.Clean(folder)
	w.permissions.mu.Lock()
	done := w.permissions.continuationDone[key]
	delete(w.permissions.continuationDone, key)
	w.permissions.mu.Unlock()
	if done != nil {
		done <- err
	}
}

func (w *Workspace) earlierWorkFolderFound(path string) bool {
	if w == nil || w.runtime == nil {
		return false
	}
	clean := filepath.Clean(path)
	w.launch.mu.Lock()
	defer w.launch.mu.Unlock()
	for _, session := range w.launch.scan.Sessions {
		if (session.Found > 0 || session.NeedsGrant) && clean == filepath.Clean(w.runtime.EarlierWorkFolder(session.Provider)) {
			return true
		}
	}
	return false
}

func (s projectScan) briefingBlock(doctorWarnings []string) string {
	lines := []string{"PROJECT SCAN (data, read only, taken at launch):"}

	// doctor:
	if len(doctorWarnings) == 0 {
		lines = append(lines, "- doctor: passed")
	} else {
		lines = append(lines, "- doctor: warnings: "+strings.Join(doctorWarnings, "; "))
	}

	// project:
	if s.Language == "unknown" || s.Files < 0 {
		lines = append(lines, "- project: unknown")
	} else if s.Language != "" && s.Files == 0 {
		lines = append(lines, "- project: empty, no files yet")
	} else if s.Language != "" || s.Files > 0 {
		lines = append(lines, fmt.Sprintf("- project: %s, %d files", s.Language, s.Files))
	}

	// branch:
	var branchParts []string
	if s.Branch == "unknown" {
		branchParts = append(branchParts, "branch: unknown")
	} else if s.Branch != "" {
		branchParts = append(branchParts, "branch: "+s.Branch)
	}
	if s.Changed < 0 {
		branchParts = append(branchParts, "uncommitted changes: unknown")
	} else if s.Branch != "unknown" || s.Changed >= 0 {
		branchParts = append(branchParts, fmt.Sprintf("uncommitted changes: %d files", s.Changed))
	}
	if s.Worktrees < 0 {
		branchParts = append(branchParts, "open worktrees: unknown")
	} else {
		branchParts = append(branchParts, fmt.Sprintf("open worktrees: %d", s.Worktrees))
	}
	if len(branchParts) > 0 {
		lines = append(lines, "- "+strings.Join(branchParts, "; "))
	}

	// unmerged branches:
	if len(s.Unmerged) == 1 && s.Unmerged[0] == "unknown" {
		lines = append(lines, "- unmerged branches: unknown")
	} else if len(s.Unmerged) > 0 {
		if len(s.Unmerged) <= 10 {
			lines = append(lines, "- unmerged branches: "+strings.Join(s.Unmerged, ", "))
		} else {
			first10 := strings.Join(s.Unmerged[:10], ", ")
			more := len(s.Unmerged) - 10
			lines = append(lines, fmt.Sprintf("- unmerged branches: %s, and %d more", first10, more))
		}
	}

	// active run:
	if s.ActiveRun == nil {
		lines = append(lines, "- active run: none")
	} else if s.ActiveRun.State == "unknown" {
		lines = append(lines, "- active run: unknown")
	} else {
		lines = append(lines, fmt.Sprintf("- active run: %q, %d of %d tasks done, state %s", s.ActiveRun.Title, s.ActiveRun.Done, s.ActiveRun.Total, s.ActiveRun.State))
	}

	// earlier runs:
	if s.EarlierRuns < 0 {
		lines = append(lines, "- earlier runs: unknown")
	} else if s.EarlierRuns > 0 {
		lines = append(lines, fmt.Sprintf("- earlier runs: %d (requirements under .marshal/marshal/runs/*/plan/)", s.EarlierRuns))
	}

	// earlier sessions:
	if len(s.Sessions) > 0 {
		var sessParts []string
		for _, sess := range s.Sessions {
			if sess.NeedsGrant {
				sessParts = append(sessParts, fmt.Sprintf("%s needs your OK", sess.Provider))
			} else if sess.Loaded > 0 {
				sessParts = append(sessParts, fmt.Sprintf("%s %d loaded", sess.Provider, sess.Loaded))
			} else if sess.Found > 0 {
				sessParts = append(sessParts, fmt.Sprintf("%s %d found, not loaded", sess.Provider, sess.Found))
			}
		}
		if len(sessParts) > 0 {
			lines = append(lines, "- earlier sessions: "+strings.Join(sessParts, ", "))
		}
	}

	// limits:
	if s.Limits == nil {
		lines = append(lines, "- limits: unknown")
	} else if len(s.Limits) > 0 {
		var limParts []string
		for _, lim := range s.Limits {
			if lim.Provider == "opencode" {
				limParts = append(limParts, lim.Provider+" "+usage.LimitsNotReported)
			} else if lim.Known {
				limParts = append(limParts, fmt.Sprintf("%s %d%% left", lim.Provider, lim.LeftPercent))
			} else {
				limParts = append(limParts, fmt.Sprintf("%s %s", lim.Provider, limitUnknown))
			}
		}
		lines = append(lines, "- limits: "+strings.Join(limParts, " · "))
	}

	return strings.Join(lines, "\n")
}

func (w *Workspace) launchScanBlock(root string) string {
	w.launch.mu.Lock()
	scan := w.launch.scan
	warnings := append([]string(nil), w.launch.warnings...)
	w.launch.mu.Unlock()

	if scan.KnowledgeRoot == "" || scan.KnowledgeRoot != root {
		return ""
	}
	block := scan.briefingBlock(warnings)
	if block == "" {
		return ""
	}
	return "\n" + block + "\n"
}
