package tui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/auth"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/doctor"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/setuphint"
)

// launchDoctor is the project check the launch gate runs. It is a package
// variable so a test can replace it without a real project on disk.
var launchDoctor = doctor.Check

// launchPhase is where the per-start project check stands.
type launchPhase int

const (
	// launchChecking is the starting phase: the check is running and the
	// Board paints its normal body while it does.
	launchChecking launchPhase = iota
	// launchReady means the check finished with no remaining problem: the
	// Marshal chat may start.
	launchReady
	// launchBlocked means a problem the Marshal cannot fix safely remains:
	// the Board shows the Blocked screen and the chat never starts.
	launchBlocked
)

// launchProgress records which startup checks have completed so the opening
// screen can show live progress instead of a static "Checking this project…"
// line while the doctor and project scan run.
type launchProgress struct {
	steps  map[string]bool
	counts map[string][2]int // step -> [done, total]
	// order preserves the first time each step reported so the line grows
	// steadily from left to right without shuffling.
	order []string
}

// launchState is the shared result of the per-start project check.
type launchState struct {
	mu                sync.Mutex
	phase             launchPhase
	blockers          []string
	warnings          []string
	started           time.Time
	scan              projectScan
	knowledgeProgress string
	progress          launchProgress

	openBoardAfterSetup bool
	// pending holds afterLaunchCheck callbacks waiting for the check to
	// finish ready; they run once then, and a later retry that turns ready
	// runs any registered since.
	pending []func()
	// permissionNoted is set once opening's state-folder repair note is in
	// Activity, so a retried check does not repeat it.
	permissionNoted bool
	// coreCopy is the project's first core file that differs from Marshal's
	// own, as the last check found it.
	coreCopy *vm.CoreCopy
	// notice waits for a page of the Web Board to show it.
	notice vm.Notice
}

// OpenBoardAfterSetup lets a newly set-up project reach the Board when
// there is no provider to choose. The launcher sets it before Run.
func (w *Workspace) OpenBoardAfterSetup() {
	w.launch.openBoardAfterSetup = true
}

// noteLaunchStep marks one named startup check as completed and repaints the
// opening screen while the launch check is still running.
func (w *Workspace) noteLaunchStep(step string) {
	if w == nil || step == "" {
		return
	}
	w.launch.mu.Lock()
	if w.launch.progress.steps == nil {
		w.launch.progress.steps = map[string]bool{}
	}
	changed := !w.launch.progress.steps[step]
	if changed {
		w.launch.progress.steps[step] = true
		if !slices.Contains(w.launch.progress.order, step) {
			w.launch.progress.order = append(w.launch.progress.order, step)
		}
	}
	checking := w.launch.phase == launchChecking
	w.launch.mu.Unlock()
	if changed && checking {
		w.requestRepaint()
	}
}

// noteLaunchCount updates a counted startup step (such as "providers" 2/4 or
// "history" 1/2) and repaints the opening screen while the check runs.
func (w *Workspace) noteLaunchCount(step string, done, total int) {
	if w == nil || step == "" || total <= 0 || done <= 0 {
		return
	}
	if done > total {
		done = total
	}
	w.launch.mu.Lock()
	if w.launch.progress.counts == nil {
		w.launch.progress.counts = map[string][2]int{}
	}
	prev := w.launch.progress.counts[step]
	// Never regress a count if concurrent work reports out of order.
	changed := done > prev[0] || total != prev[1]
	if changed {
		if done < prev[0] {
			done = prev[0]
		}
		w.launch.progress.counts[step] = [2]int{done, total}
		if !slices.Contains(w.launch.progress.order, step) {
			w.launch.progress.order = append(w.launch.progress.order, step)
		}
	}
	checking := w.launch.phase == launchChecking
	w.launch.mu.Unlock()
	if changed && checking {
		w.requestRepaint()
	}
}

// noteDoctorProgress maps a completed doctor check name onto the short
// plain-English step shown on the opening screen.
func (w *Workspace) noteDoctorProgress(name string) {
	switch name {
	case "git", "repository", "worktree":
		w.noteLaunchStep("git")
	case "sqlite", "security_subsystems", "permissions", "artifacts", "policy", "pack", "runtime_version", "socket":
		w.noteLaunchStep("state")
	case "resources", "bwrap", "mcp_providers":
		w.noteLaunchStep("host")
	}
}

// launchProgressLine formats the completed startup checks for the opening
// screen (e.g. "providers 2/4 · git · state"), or "" before any step has
// finished.
func (w *Workspace) launchProgressLine(useUnicode bool) string {
	if w == nil {
		return ""
	}
	w.launch.mu.Lock()
	defer w.launch.mu.Unlock()
	if len(w.launch.progress.order) == 0 {
		return ""
	}
	parts := make([]string, 0, len(w.launch.progress.order))
	for _, step := range w.launch.progress.order {
		if c, ok := w.launch.progress.counts[step]; ok && c[1] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d/%d", step, c[0], c[1]))
		} else if w.launch.progress.steps[step] {
			parts = append(parts, step)
		}
	}
	sep := " · "
	if !useUnicode {
		sep = " - "
	}
	return strings.Join(parts, sep)
}

// runLaunchCheck runs the doctor once (twice when a safe fix applies), decides
// whether the start is ready, blocked, or ready with warnings, and releases the
// Marshal chat only when it is ready. It is meant to run in the background: it
// does not block the first paint.
func (w *Workspace) runLaunchCheck(ctx context.Context) {
	w.launch.mu.Lock()
	w.launch.phase = launchChecking
	w.launch.started = time.Now()
	w.launch.blockers, w.launch.warnings = nil, nil
	// Keep provider lookup progress if loadFirstUse started concurrently
	// ahead of runLaunchCheck, while clearing per-check doctor/scan steps.
	var prevProviders [2]int
	if c, ok := w.launch.progress.counts["providers"]; ok && c[1] > 0 {
		prevProviders = c
	}
	w.launch.progress = launchProgress{}
	if prevProviders[1] > 0 {
		w.launch.progress.counts = map[string][2]int{"providers": prevProviders}
		w.launch.progress.order = []string{"providers"}
	}
	w.launch.mu.Unlock()
	w.requestRepaint()

	root := w.providerRoot()
	checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// The project scan runs beside the doctor and stores itself on the
	// Workspace; the check is ready only once it has finished.
	var scanWG sync.WaitGroup
	scanWG.Add(1)
	go func() {
		defer scanWG.Done()
		w.runLaunchScan(checkCtx, root)
	}()

	layout, err := project.Discover(root)
	if err != nil {
		// Discovery failing is the repository check failing: the project is
		// not a usable Git repository, so there is nothing else to report.
		scanWG.Wait()
		w.finishLaunchCheck(ctx, []string{blockLine("repository", "", project.Layout{})}, nil)
		return
	}
	w.noteLaunchStep("git")

	// Opening already restored the state folder's permissions; what it
	// found is said here, since its notice went to a log nobody reads.
	var changed *vm.CoreCopy
	if names := app.ChangedCoreCopies(layout.Root); len(names) > 0 {
		changed = new(vm.CoreCopy(names[0]))
	}
	w.launch.mu.Lock()
	w.launch.coreCopy = changed
	noted := w.launch.permissionNoted
	w.launch.permissionNoted = true
	w.launch.mu.Unlock()
	if note := w.runtime.StatePermissionNote(); note != "" && !noted {
		w.RecordActivity(note)
	}
	w.sayAutoLocked(ctx)
	w.keepAutoLockNotice(ctx)
	opts := doctor.Options{OnProgress: w.noteDoctorProgress}
	report := launchDoctor(checkCtx, root, opts)
	if fixed := launchSafeFix(layout, report); len(fixed) > 0 {
		report = launchDoctor(checkCtx, root, opts)
		w.RecordActivity("Fixed: " + strings.Join(fixed, ", ") + ".")
	}

	if checkCtx.Err() == context.DeadlineExceeded {
		scanWG.Wait()
		w.finishLaunchCheck(ctx, []string{"I can't fix this safely: the project check did not finish in 20 seconds. Run marshal doctor, then press r."}, nil)
		return
	}

	leavePlannerToOwner(report, root)
	blockers, warnings := launchLines(report, layout)
	for _, warning := range warnings {
		w.RecordActivity(warning)
	}
	scanWG.Wait()
	w.finishLaunchCheck(ctx, blockers, warnings)
}

// finishLaunchCheck records the result, moves to the ready or blocked phase,
// repaints, and runs the pending chat-start callbacks when ready. When ready it
// first decides the Marshal picker (protocol v2 step 1): if the picker opens,
// the callbacks are held until confirmPicker releases them.
func (w *Workspace) finishLaunchCheck(ctx context.Context, blockers, warnings []string) {
	ready := len(blockers) == 0
	// The launch screen is decided while the opening screen still shows, so
	// it never pops up over a Home the owner has started typing on: that
	// decision reads providers and limits and can take seconds. In the governed
	// edition it can also wait for the owner's answer about a sign-in, which
	// ends, unanswered, when the owner leaves: ctx is the window's.
	picker := ready && w.decideMarshalPicker(ctx)
	if ctx.Err() != nil {
		return
	}
	w.launch.mu.Lock()
	w.launch.blockers = blockers
	w.launch.warnings = warnings
	if ready {
		w.launch.phase = launchReady
	} else {
		w.launch.phase = launchBlocked
	}
	w.launch.mu.Unlock()
	w.requestRepaint()
	if !ready || picker {
		// A picker holds the chat start; confirmPicker releases it.
		return
	}
	w.releaseLaunchPending()
}

// releaseLaunchPending runs and clears the queued chat-start callbacks. It is
// called once the start is settled: the check turned ready with no picker, or
// the picker was answered.
func (w *Workspace) releaseLaunchPending() {
	w.launch.mu.Lock()
	ready := w.launch.pending
	w.launch.pending = nil
	w.launch.mu.Unlock()
	for _, fn := range ready {
		fn()
	}
}

// dropLaunchPending forgets the queued chat-start callbacks without running
// them (the owner went on to the Board with no provider to start a chat on).
func (w *Workspace) dropLaunchPending() {
	w.launch.mu.Lock()
	w.launch.pending = nil
	w.launch.mu.Unlock()
}

// retryLaunchCheck re-runs the check after the owner fixed what blocked it.
func (w *Workspace) retryLaunchCheck() {
	w.launch.mu.Lock()
	w.launch.phase = launchChecking
	w.launch.mu.Unlock()
	w.requestRepaint()
	w.startBackground(context.Background(), func(ctx context.Context) {
		w.lookAgainAtEngines(ctx)
		w.runLaunchCheck(ctx)
	})
}

// afterLaunchCheck runs fn once the check is ready: immediately if it already
// is, queued otherwise, and never while the start is blocked. A later retry
// that turns ready runs any callback queued since.
func (w *Workspace) afterLaunchCheck(fn func()) {
	if fn == nil {
		return
	}
	w.launch.mu.Lock()
	if w.launch.phase == launchReady && !w.pickerOpen() {
		w.launch.mu.Unlock()
		fn()
		return
	}
	w.launch.pending = append(w.launch.pending, fn)
	w.launch.mu.Unlock()
}

// launchBlocked reports whether the Board must show the Blocked screen.
func (w *Workspace) launchBlocked() bool {
	w.launch.mu.Lock()
	defer w.launch.mu.Unlock()
	return w.launch.phase == launchBlocked
}

// launchBlockers is the current Blocked-screen lines.
func (w *Workspace) launchBlockers() []string {
	w.launch.mu.Lock()
	defer w.launch.mu.Unlock()
	return append([]string(nil), w.launch.blockers...)
}

// launchSafeFix applies the only two safe fixes the launch gate is allowed to
// make: making the state folder and what it holds owner-only, and the
// artifact directory 0700, when the doctor reports them FAIL. Each is applied
// only to a real directory the current user owns, never through a symlink or
// to an entry owned by someone else. It returns a plain-English line per fix
// made, for Activity.
func launchSafeFix(layout project.Layout, report doctor.Report) (fixed []string) {
	tighten := func(name, dir, note string) {
		result := report.Check(name)
		if result == nil || result.Verdict != doctor.Fail {
			return
		}
		if !ownedRealDir(dir) {
			return
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return
		}
		fixed = append(fixed, note)
	}
	if result := report.Check("permissions"); result != nil && result.Verdict != doctor.Pass && ownedRealDir(layout.RuntimeDir) {
		// The whole state folder, as opening does: never through a link,
		// never another user's entry (auth.RepairStatePermissions).
		if repaired, err := auth.RepairStatePermissions(layout.RuntimeDir); err == nil && repaired.Changed() {
			what := fmt.Sprintf("%d entries", len(repaired.Loose))
			if len(repaired.Loose) == 1 {
				what = "1 entry"
			}
			fixed = append(fixed, "made "+what+" in the .marshal folder private to you")
		}
	}
	tighten("artifacts", layout.Artifacts, "made the artifacts folder private to you")
	return fixed
}

// ownedRealDir reports whether path is a real directory (not a symlink) owned
// by the current user, the only thing the launch gate will chmod.
func ownedRealDir(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Getuid())
}

// launchLines turns a doctor report into the Blocked-screen lines and the
// warning lines. When git or the repository itself FAILs, only those lines are
// shown, because every later check is a consequence of them.
func launchLines(report doctor.Report, layout project.Layout) (blockers, warnings []string) {
	gitFail := failed(report, "git")
	repoFail := failed(report, "repository")
	if gitFail || repoFail {
		if gitFail {
			blockers = append(blockers, blockLine("git", "", layout))
		}
		if repoFail {
			blockers = append(blockers, blockLine("repository", "", layout))
		}
		return blockers, nil
	}
	for _, result := range report.Results {
		switch result.Verdict {
		case doctor.Fail:
			blockers = append(blockers, blockLine(result.Name, result.Detail, layout))
		case doctor.Degraded:
			warnings = append(warnings, warnLine(result))
		}
	}
	return blockers, warnings
}

func failed(report doctor.Report, name string) bool {
	result := report.Check(name)
	return result != nil && result.Verdict == doctor.Fail
}

// blockLine is the one Blocked-screen line for a FAILed check: what went wrong
// in plain words and the exact command that fixes it. A check not in the table
// falls back to its own detail, so a new doctor check never disappears.
func blockLine(name, detail string, layout project.Layout) string {
	const prefix = "I can't fix this safely: "
	switch name {
	case "sqlite", "security_subsystems":
		// A corrupt or unreadable state is not something a command restores;
		// the owner is asked only to capture it for a bug report, untouched.
		return prefix + "this project's MARSHAL state can't be read. Nothing was changed. Run marshal doctor --json > marshal-doctor.json and send it with a bug report, then press r."
	case "pack", "runtime_version", "policy":
		// The doctor names the file and the command that works for what is
		// wrong with it: marshal init never rewrites a file that is there.
		return prefix + detail + ", then press r."
	}
	if what, command, ok := launchTable(name, layout); ok {
		return prefix + what + ". Run " + command + ", then press r."
	}
	return prefix + strings.TrimRight(strings.TrimSpace(detail), ". ") + ". Run marshal doctor, then press r."
}

// launchTable maps a FAILing doctor check to its plain-English cause and the
// exact command that fixes it.
func launchTable(name string, layout project.Layout) (what, command string, ok bool) {
	switch name {
	case "git":
		return "Git is missing or not working", setuphint.InstallCommandFor("git"), true
	case "repository":
		return "this folder is not a Git repository with a first commit", `git init && git add -A && git commit -m "first commit"`, true
	case "permissions":
		// Never a recursive chmod: the checkpoints' integrity digest covers
		// each saved file's mode, so one would make every rollback fail.
		// The folder alone is enough; reopening restores what it holds, and
		// its notice (the same one marshal doctor shows) names the first
		// entries Marshal cannot change. The line itself names no command
		// (TestBlockedScreenHasNoJargon).
		return "the .marshal folder must be private to you (reopening MARSHAL restores what it holds and names entries it cannot change)", "chmod 700 " + layout.RuntimeDir, true
	case "artifacts":
		return "the artifacts folder must be private to you", "chmod 700 " + layout.Artifacts, true
	case "socket":
		// marshal has no `daemon stop` subcommand, so the fix is removing the
		// leftover socket directly.
		return "a leftover MARSHAL socket has unsafe permissions", "rm " + layout.Socket, true
	case "worktree":
		return "Git worktrees don't work in this repository", "git worktree prune", true
	}
	return "", "", false
}

// warnLine is the one warning line for a DEGRADED check: the bubblewrap case
// names the install command; any other reuses the check's own detail with its
// first letter upper-cased and a full stop, and no check name in front.
func warnLine(result doctor.Result) string {
	if result.Name == "bwrap" {
		return "Workers run without isolation: bubblewrap is missing. Install it with " + setuphint.InstallCommandFor("bubblewrap") + "."
	}
	detail := strings.TrimSpace(result.Detail)
	if detail == "" {
		return detail
	}
	runes := []rune(detail)
	runes[0] = unicode.ToUpper(runes[0])
	line := strings.TrimRight(string(runes), ".")
	return line + "."
}
