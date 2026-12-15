package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// buildGateTimeout bounds Marshal's own `go build` of a hand-in.
var buildGateTimeout = 10 * time.Minute

const buildGateLineLimit = 300

// buildGateNetworkMarkers in a module-fetch line of the build's output mean
// Go could not reach a module source (offline, proxy down): the build could
// not be judged. Only lines that start with "go: " or contain a fetch URL
// (Get "http...) are looked at, so a compile error is never read as this.
var buildGateNetworkMarkers = []string{
	"dial tcp", "no such host", "network is unreachable", "connection refused",
	"connection reset", "i/o timeout", "tls handshake timeout", "proxyconnect",
	"server misbehaving", "temporary failure in name resolution", "goproxy=off",
	"module lookup disabled",
}

// moduleFetchLine is the masked first output line that shows Go could not
// fetch a module, or "".
func moduleFetchLine(output string) string {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		lower := strings.ToLower(line)
		if !strings.HasPrefix(lower, "go: ") && !strings.Contains(lower, "get \"http") && !strings.Contains(lower, "module lookup disabled") {
			continue
		}
		for _, marker := range buildGateNetworkMarkers {
			if strings.Contains(lower, marker) {
				return firstBuildErrorLine(line)
			}
		}
	}
	return ""
}

// buildGateVerdict is the outcome of Marshal's compile gate on one commit.
type buildGateVerdict struct {
	// Refuse is the masked first error line: the hand-in does not compile
	// (and the project built before the task).
	Refuse string
	// Note is a line that does not refuse the merge: "could not check that
	// it compiles: <reason>" or the project did not build before either.
	Note string
	// Conclusive is true when the gate reached a verdict (pass, refuse, or
	// the base was already broken); false when it could not check.
	Conclusive bool
	// Judged is true only when Marshal really ran its build on the commit and
	// read its result (compiled or not); never for a project that is not Go.
	Judged bool
}

// buildOutcome is one `go build` run.
type buildOutcome struct {
	ok      bool
	line    string // masked first error line when it failed
	unclear string // why the build could not be judged ("" when it could)
}

// runGoBuild runs `go build -o /dev/null ./...` in dir with Go's defaults.
func runGoBuild(ctx context.Context, dir string) buildOutcome {
	return runGoBuildTags(ctx, dir, "")
}

// runGoBuildTags is runGoBuild with a build tag ("governed" builds the other
// edition); "" builds with Go's defaults.
func runGoBuildTags(ctx context.Context, dir, tags string) buildOutcome {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return buildOutcome{unclear: "the go tool was not found"}
	}
	runCtx, cancel := context.WithTimeout(ctx, buildGateTimeout)
	defer cancel()
	args := []string{"build", "-o", "/dev/null"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	cmd := exec.CommandContext(runCtx, goBin, append(args, "./...")...)
	cmd.Dir = dir
	cmd.WaitDelay = 10 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	if err == nil {
		return buildOutcome{ok: true}
	}
	if ctx.Err() != nil {
		return buildOutcome{unclear: "the build was cancelled before it finished"}
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return buildOutcome{unclear: "the build did not finish within " + strconv.Itoa(int(buildGateTimeout/time.Minute)) + " minutes"}
	}
	line := firstBuildErrorLine(out.String())
	if fetch := moduleFetchLine(out.String()); fetch != "" {
		return buildOutcome{unclear: fetch}
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		// The tool could not run at all; it is not the code's fault.
		return buildOutcome{unclear: "the go tool could not run"}
	}
	if line == "" {
		line = "go build failed"
	}
	return buildOutcome{line: line}
}

// commitGoMod reports whether the commit tracks a root go.mod (the project is
// a Go project). An error means it could not be read: never "not Go".
func (s *MarshalService) commitGoMod(ctx context.Context, commit string) (bool, error) {
	if commit == "" {
		return false, errors.New("no commit")
	}
	cmd, err := hostgit.Command(ctx, s.Repository, "ls-tree", "--name-only", commit, "--", "go.mod")
	if err != nil {
		return false, err
	}
	out, err := cmd.Output()
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) == "go.mod", nil
}

// goBuildGate is Marshal's own compile gate on a hand-in, separate from the
// task's check text: in a Go project (a tracked root go.mod) it runs
// `go build -o /dev/null ./...` in dir (the task's worktree or a checkout of
// its result), with Go's defaults. A build that fails is compared with the
// base commit: it is refused only when the base builds.
//
// A build that could not be judged (no go tool, no network for a module,
// cancellation, the timeout) is not a failure of the code: the verdict is a
// non-conclusive "could not check that it compiles: <reason>" note, and the
// owner may merge after seeing it.
func (s *MarshalService) goBuildGate(ctx context.Context, dir, commit, base string) buildGateVerdict {
	isGo, err := s.commitGoMod(ctx, commit)
	if err != nil {
		return unclearBuildVerdict("the project's files could not be read")
	}
	if !isGo {
		return buildGateVerdict{Conclusive: true}
	}
	res := runGoBuild(ctx, dir)
	if res.ok {
		return buildGateVerdict{Conclusive: true, Judged: true}
	}
	if res.unclear != "" {
		return unclearBuildVerdict(res.unclear)
	}
	if baseGo, baseErr := s.commitGoMod(ctx, base); baseErr == nil && !baseGo {
		// The base was not a Go project: there is no earlier build to excuse it.
		return buildGateVerdict{Refuse: res.line, Conclusive: true, Judged: true}
	} else if baseErr != nil {
		if base == "" {
			return buildGateVerdict{Refuse: res.line, Conclusive: true, Judged: true}
		}
		return unclearBuildVerdict("the base of the task could not be read")
	}
	baseRes := s.buildCommit(ctx, base)
	switch {
	case baseRes.unclear != "":
		return unclearBuildVerdict(baseRes.unclear)
	case baseRes.ok:
		return buildGateVerdict{Refuse: res.line, Conclusive: true, Judged: true}
	}
	return buildGateVerdict{Note: "the project did not build before this task either", Conclusive: true, Judged: true}
}

func unclearBuildVerdict(reason string) buildGateVerdict {
	return buildGateVerdict{Note: marshal.BuildUnclearPrefix + reason}
}

// buildCommit builds a commit that is not checked out, in a scratch detached
// worktree that is always removed.
func (s *MarshalService) buildCommit(ctx context.Context, commit string) buildOutcome {
	var res buildOutcome
	err := s.withCommitCheckout(ctx, commit, func(dir string) { res = runGoBuild(ctx, dir) })
	if err != nil {
		return buildOutcome{unclear: "the project could not be checked out to build it"}
	}
	return res
}

// withCommitCheckout runs fn in a scratch detached worktree of commit under
// the Marshal worktrees directory, then removes it (no branch is left).
func (s *MarshalService) withCommitCheckout(ctx context.Context, commit string, fn func(dir string)) error {
	if s.Worktrees == "" {
		return errors.New("no worktrees directory")
	}
	if err := os.MkdirAll(s.Worktrees, 0o700); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(s.Worktrees, "build-gate-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if _, err := gitMarshal(ctx, s.Repository, "worktree", "add", "--detach", dir, commit); err != nil {
		return err
	}
	defer func() {
		_, _ = gitMarshal(context.Background(), s.Repository, "worktree", "remove", "--force", dir)
		_, _ = gitMarshal(context.Background(), s.Repository, "worktree", "prune")
	}()
	fn(dir)
	return nil
}

// gateCommitVerdict is the gate on a commit that is not checked out.
func (s *MarshalService) gateCommitVerdict(ctx context.Context, commit, base string) buildGateVerdict {
	isGo, err := s.commitGoMod(ctx, commit)
	if err != nil {
		return unclearBuildVerdict("the project's files could not be read")
	}
	if !isGo {
		return buildGateVerdict{Conclusive: true}
	}
	verdict := unclearBuildVerdict("the project could not be checked out to build it")
	if err := s.withCommitCheckout(ctx, commit, func(dir string) { verdict = s.goBuildGate(ctx, dir, commit, base) }); err != nil {
		return verdict
	}
	return verdict
}

// recordBuildGate writes a verdict onto the task for its result commit.
func recordBuildGate(t *marshal.Task, v buildGateVerdict, commit string) {
	t.BuildFailure, t.BuildFailureCommit, t.BuildGateCommit = "", "", ""
	t.BuildNote, t.BuildNoteCommit, t.BuildJudgedCommit = "", "", ""
	if v.Judged {
		t.BuildJudgedCommit = commit
	}
	if v.Refuse != "" {
		t.BuildFailure, t.BuildFailureCommit = v.Refuse, commit
	}
	if v.Conclusive {
		t.BuildGateCommit = commit
	}
	if v.Note != "" {
		t.BuildNote, t.BuildNoteCommit = v.Note, commit
	}
}

// firstBuildErrorLine is the first line of the compiler's output that is an
// error: not the "# package" header or a download note.
func firstBuildErrorLine(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if line = cleanBuildLine(line); line != "" {
			return line
		}
	}
	return ""
}

// checkReasonLine is the line of a failed check's output that tells the owner
// what went wrong. Never a summary line ("ok pkg", "?", "PASS", "FAIL pkg",
// "exit status N") or a runtime banner ("Node.js v…", npm log footers,
// "Process exited…"). It prefers a Go "_test.go:<n>:" line, then "--- FAIL:",
// then "panic:", then the first line with "AssertionError", "Error:",
// "Expected", "!==" or "assert" (in that order), then the error line that ends
// Python's last traceback, then the first "at …:line:col" frame in the
// project's own files, and otherwise a diagnostic or the last line with letters. A Python
// failure line that names no file and line gets the first project-file frame
// ("test_wc.py:23") added, as the Node case does; frames in the standard library
// and site-packages are skipped.
func checkReasonLine(output string) string {
	lines := dropSourceEcho(strings.Split(stripCheckoutPaths(output), "\n"))
	var failLine, panicLine, frameLine, pyFrame string
	var keyed [len(checkKeywordRanks)]string
	var diagnostic [len(checkDiagnosticRanks)]string
	var firstFailure, lastLetter string
	for _, raw := range lines {
		line := cleanBuildLine(raw)
		if !checkReasonCandidate(line) {
			continue
		}
		lower := strings.ToLower(line)
		if firstFailure == "" && (strings.Contains(lower, "error") || strings.Contains(lower, "fail")) {
			firstFailure = line
		}
		if strings.IndexFunc(line, unicode.IsLetter) >= 0 {
			lastLetter = line
		}
		if pyFrame == "" {
			pyFrame = pythonProjectFrame(line)
		}
		switch {
		case goTestFileLine.MatchString(line):
			return line
		case failLine == "" && strings.HasPrefix(line, "--- FAIL:"):
			failLine = line
		case panicLine == "" && strings.HasPrefix(line, "panic:"):
			panicLine = line
		case strings.HasPrefix(line, "at "):
			if frameLine == "" && ownFrameLine.MatchString(line) && !strings.Contains(line, "node:") && !strings.Contains(line, "node_modules/") {
				frameLine = line
			}
		case strings.HasPrefix(line, "File \""):
		default:
			for i, word := range checkDiagnosticRanks {
				if diagnostic[i] == "" && (strings.Contains(line, word) || word == "Error" && strings.Contains(lower, "error")) {
					diagnostic[i] = line
				}
			}
			for i, word := range checkKeywordRanks {
				if keyed[i] == "" && strings.Contains(line, word) {
					keyed[i] = line
					break
				}
			}
		}
	}
	if failLine != "" {
		return failLine
	}
	if panicLine != "" {
		return panicLine
	}
	for _, line := range keyed {
		if line != "" {
			if pyFrame != "" {
				return withFrame(line, pyFrame)
			}
			return withAssertionFrame(line, frameLine)
		}
	}
	// A Python traceback ends with the line that names the error: the first
	// unindented line after the last "Traceback" header.
	for i, raw := range slices.Backward(lines) {
		if !strings.HasPrefix(raw, "Traceback (most recent call last)") {
			continue
		}
		// The frame comes from this traceback, not an earlier failure's.
		frame := ""
		for _, next := range lines[i+1:] {
			if next == "" {
				continue
			}
			if next[0] == ' ' || next[0] == '\t' {
				if frame == "" {
					frame = pythonProjectFrame(cleanBuildLine(next))
				}
				continue
			}
			if line := cleanBuildLine(next); checkReasonCandidate(line) {
				return withFrame(line, frame)
			}
		}
		break
	}
	for _, line := range diagnostic {
		if line != "" {
			return line
		}
	}
	if frameLine != "" {
		return frameLine
	}
	if firstFailure != "" {
		return firstFailure
	}
	return lastLetter
}

func checkReasonCandidate(line string) bool {
	return !strings.HasPrefix(line, "[marshal] ") && !checkSummaryLine(line) && strings.IndexFunc(line, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
}

var checkDiagnosticRanks = [...]string{"ERR!", "command not found", "not found", "Cannot find", "No such file", "Error", "FAIL", "failed"}

// checkKeywordRanks are the words that mark a failure line, best first.
var checkKeywordRanks = [...]string{"AssertionError", "Error:", "Expected", "!==", "assert"}

// reasonFileLine is a file and line in a reason: "test.js:60".
var reasonFileLine = regexp.MustCompile(`[\w./-]+\.\w+:\d+`)

// frameFileLine is the file and line of a stack frame, without the column:
// "at f (/x/test.js:60:8)" gives "test.js:60".
var frameFileLine = regexp.MustCompile(`([^\s()]+):(\d+):\d+\)?$`)

// withAssertionFrame adds the first project-file frame ("test.js:60") to an
// assertion failure whose message names no file and line itself.
func withAssertionFrame(reason, frame string) string {
	if frame == "" || !strings.Contains(reason, "AssertionError") {
		return reason
	}
	m := frameFileLine.FindStringSubmatch(frame)
	if m == nil {
		return reason
	}
	file := strings.TrimPrefix(m[1], "file://")
	if strings.HasPrefix(file, "/") {
		file = file[strings.LastIndex(file, "/")+1:]
	}
	return withFrame(reason, file+":"+m[2])
}

// withFrame appends a frame ("test.js:60", "test_wc.py:23") to a failure line
// that names no file and line itself. Node and Python share it.
func withFrame(reason, frame string) string {
	if frame == "" || reasonFileLine.MatchString(reason) {
		return reason
	}
	return reason + " (" + frame + ")"
}

// pythonFrameLine is a Python traceback frame: `File "/x/test_wc.py", line 23, in f`.
var pythonFrameLine = regexp.MustCompile(`^File "([^"]+)", line (\d+)`)

// pytestFrameLine is pytest's own location line: "test_wc.py:23: AssertionError"
// or, with a short traceback, "test_wc.py:23: in test_count".
var pytestFrameLine = regexp.MustCompile(`^([\w./\\-]+\.py):(\d+):(?: |$)`)

// pythonProjectFrame is "test_wc.py:23" for a traceback frame in the project's
// own files; "" for a frame in the standard library, site-packages or frozen
// or generated code, or in a temporary directory.
func pythonProjectFrame(line string) string {
	m := pythonFrameLine.FindStringSubmatch(line)
	if m == nil {
		m = pytestFrameLine.FindStringSubmatch(line)
	}
	if m == nil {
		return ""
	}
	path := strings.ReplaceAll(m[1], "\\", "/")
	if strings.HasPrefix(path, "<") {
		return ""
	}
	lower := strings.ToLower(path)
	temp := strings.TrimRight(strings.ToLower(strings.ReplaceAll(os.TempDir(), "\\", "/")), "/")
	if temp != "" && strings.HasPrefix(lower, temp+"/") {
		return ""
	}
	for _, root := range []string{"/tmp/", "/private/tmp/", "/var/tmp/", "/private/var/tmp/", "/var/folders/", "/private/var/folders/"} {
		if strings.HasPrefix(lower, root) {
			return ""
		}
	}
	if len(lower) > 2 && lower[1:3] == ":/" && strings.Contains(lower, "/appdata/local/temp/") {
		return ""
	}
	for _, skip := range []string{"/lib/python", "/Lib/", "/lib64/python", "site-packages", "dist-packages", "/Python.framework/", "/.venv/", "/venv/"} {
		if strings.Contains(path, skip) {
			return ""
		}
	}
	return path[strings.LastIndex(path, "/")+1:] + ":" + m[2]
}

// ownFrameLine is a stack frame with a file, line and column: "at f (x.js:75:10)".
var ownFrameLine = regexp.MustCompile(`^at .*:\d+:\d+\)?$`)

// checkoutPath is a temp checkout of the tested result, as a check prints it.
var checkoutPath = regexp.MustCompile(`(?:file://)?[^\s()"']*marshal-check-[A-Za-z0-9]+/tree/`)

// stripCheckoutPaths turns paths in a temp checkout into the task's relative path.
func stripCheckoutPaths(text string) string {
	return checkoutPath.ReplaceAllString(text, "")
}

// dropSourceEcho removes what Node echoes before an error: the source line and
// the line of "^" under it.
func dropSourceEcho(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, raw := range lines {
		if t := strings.TrimSpace(raw); t != "" && strings.Trim(t, "^") == "" {
			for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
				out = out[:len(out)-1]
			}
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			continue
		}
		out = append(out, raw)
	}
	return out
}

// nodeInternalLine is "node:assert:126", where Node's own code threw.
var nodeInternalLine = regexp.MustCompile(`^node:\S+:\d+$`)

// checkBannerLine is a runtime's own banner or footer, never the reason.
func checkBannerLine(line string) bool {
	return nodeInternalLine.MatchString(line) || strings.HasPrefix(line, "Node.js v") || strings.HasPrefix(line, "npm ERR! A complete log") ||
		strings.HasPrefix(line, "npm error A complete log") || strings.HasPrefix(line, "Process exited")
}

// goTestFileLine is a Go test's own failure line: "calc_test.go:9: ...".
var goTestFileLine = regexp.MustCompile(`_test\.go:\d+:`)

// checkSummaryLine is a cleaned line of a check's output that never says why
// it failed: a passing package ("ok  pkg 0.4s"), one with no tests ("?"),
// "PASS", "FAIL <pkg>" or a bare "FAIL", and "exit status N".
func checkSummaryLine(line string) bool {
	return strings.HasPrefix(line, "ok ") || strings.HasPrefix(line, "?") ||
		strings.HasPrefix(line, "PASS") || line == "FAIL" || strings.HasPrefix(line, "FAIL ") ||
		strings.HasPrefix(line, "exit status") || checkBannerLine(line)
}

// cleanBuildLine is one output line made safe to show: spaces collapsed,
// secrets and control characters removed, cut to the line limit; "" for a
// blank line, a "# package" header or a download note.
func cleanBuildLine(line string) string {
	line = strings.Join(strings.Fields(line), " ")
	if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "go: downloading ") {
		return ""
	}
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, redaction.Private(line))
	if r := []rune(line); len(r) > buildGateLineLimit {
		line = string(r[:buildGateLineLimit]) + "…"
	}
	return line
}
