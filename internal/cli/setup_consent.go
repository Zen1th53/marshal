package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/hostgit"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tui"
)

// acceptSetupEnv set to 1 accepts the first-launch setup without asking, for
// launches with no terminal to answer on.
const acceptSetupEnv = "MARSHAL_ACCEPT_SETUP"

// initFiles are the project defaults init commits when HEAD lacks them.
var initFiles = []string{"CAPABILITIES.yaml", "PACK-VERSION.yaml", "RUNTIME-VERSION.yaml"}

// setupPreview is what opening Marshal in an existing Git project would do
// there, shown before anything is written.
type setupPreview struct {
	Files       []string // init files not yet in HEAD: the ones it commits
	Branch      string   // "" on a detached HEAD
	Commit      string   // short HEAD commit workers start from
	Uncommitted int      // changed or untracked paths workers will not see
	HostWorkers bool     // workers run as the user with their provider sandbox
	Telemetry   bool     // setup can ask about anonymous telemetry
}

// previewSetup reads, without changing anything, what setup would do in the
// repository containing root.
func previewSetup(ctx context.Context, root string) (setupPreview, error) {
	var p setupPreview
	git := func(args ...string) (string, error) {
		command, err := hostgit.Command(ctx, root, args...)
		if err != nil {
			return "", err
		}
		command.Stdin = nil
		output, err := command.Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
		}
		return string(output), nil
	}
	top, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return p, err
	}
	root = strings.TrimSpace(top)
	sha, err := git("rev-parse", "--short", "HEAD")
	if err != nil {
		return p, err
	}
	p.Commit = strings.TrimSpace(sha)
	for _, name := range initFiles {
		// Fails only when HEAD has no such path: HEAD itself resolved above.
		if _, err := git("rev-parse", "--verify", "--quiet", "HEAD:"+name); err != nil {
			p.Files = append(p.Files, name)
		}
	}
	if branch, err := git("symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		p.Branch = strings.TrimSpace(branch)
	}
	status, err := git("status", "--porcelain=v1", "-z")
	if err != nil {
		return p, err
	}
	p.Uncommitted = countUncommitted(status, p.Files)
	p.HostWorkers = tui.Edition() == "Marshal"
	return p, nil
}

// countUncommitted counts the paths of `git status --porcelain=v1 -z`,
// leaving out Marshal's own state and the files setup commits.
func countUncommitted(status string, committed []string) int {
	skip := map[string]bool{}
	for _, name := range committed {
		skip[name] = true
	}
	entries := strings.Split(status, "\x00")
	n := 0
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		if len(entry) < 4 {
			continue
		}
		code, path := entry[:2], entry[3:]
		if strings.ContainsAny(code, "RC") {
			i++ // the rename or copy source follows as its own entry
		}
		if strings.HasPrefix(path, statepath.DirName+"/") || strings.HasPrefix(path, statepath.OtherDirName+"/") || skip[path] {
			continue
		}
		n++
	}
	return n
}

// Render is the consent screen.
func (p setupPreview) Render() string {
	var b strings.Builder
	b.WriteString("Marshal is not set up in this project yet. Setting it up will:\n")
	branch := "branch " + p.Branch
	if p.Branch == "" {
		branch = "a detached HEAD (no branch)"
	}
	if len(p.Files) > 0 {
		fmt.Fprintf(&b, "  - commit %s on %s (commit %q)\n", joinNames(p.Files), branch, initCommitSubject)
	} else {
		fmt.Fprintf(&b, "  - make no commit (its files are already in %s)\n", branch)
	}
	b.WriteString("  - add .marshal/ to .git/info/exclude (your .gitignore is not changed)\n")
	switch p.Uncommitted {
	case 0:
		fmt.Fprintf(&b, "Workers start from your last commit (%s).\n", p.Commit)
	case 1:
		fmt.Fprintf(&b, "Workers start from your last commit (%s). 1 uncommitted file is not included: commit it first if workers should see it.\n", p.Commit)
	default:
		fmt.Fprintf(&b, "Workers start from your last commit (%s). %d uncommitted files are not included: commit them first if workers should see them.\n", p.Commit, p.Uncommitted)
	}
	if p.HostWorkers {
		b.WriteString("Workers run as you using their provider's sandbox settings.\n")
	}
	if p.Telemetry {
		b.WriteString("You can opt in to anonymous telemetry (install ID, public key, version, OS and architecture, and usage times).\n")
	} else {
		b.WriteString("Anonymous telemetry is off.\n")
	}
	return b.String()
}

// setupConsentInteractive reports whether someone at a terminal can answer
// the consent screen; tests replace it.
var setupConsentInteractive = func(c *command) bool { return c.isInteractiveTerminal() }

// setupDeclinedLine is printed when the owner says no.
const setupDeclinedLine = "Nothing was changed. To set up Marshal here later, run `marshal` again or `marshal init`."

// consentToSetup shows what first-launch setup will do and asks before it
// does it. It returns true to go ahead; false when the owner declined (the
// caller exits cleanly). With no terminal and no MARSHAL_ACCEPT_SETUP=1 it
// returns an error saying how to continue.
func (c *command) consentToSetup(ctx context.Context) (bool, error) {
	preview, err := previewSetup(ctx, c.root)
	if err != nil {
		return false, err
	}
	preview.Telemetry = c.telemetryAvailable()
	if os.Getenv(acceptSetupEnv) == "1" {
		return true, nil
	}
	if !setupConsentInteractive(c) {
		return false, fmt.Errorf("%w: Marshal is not set up in this project yet, and there is no terminal to ask before it commits %s. Run `marshal init` here, or set %s=1 to accept", model.ErrApprovalRequired, joinNamesOr(preview.Files, "its files"), acceptSetupEnv)
	}
	fmt.Fprint(c.stderr, "\n"+wrapForTerminal(c.stderr, preview.Render()))
	reader := bufio.NewReader(c.stdin)
	const setupQuestion = "Set up Marshal here? [y/N] "
	yes, keyed := false, false
	if in, ok := c.stdin.(*os.File); ok && term.IsTerminal(int(in.Fd())) {
		// One key answers; no Enter is needed.
		yes, keyed = readSetupKey(in, c.stderr, setupQuestion)
	}
	if !keyed {
		yes = askYesNo(c.stderr, reader, setupQuestion, false)
	}
	if !yes {
		fmt.Fprintln(c.stderr, wrapForTerminal(c.stderr, setupDeclinedLine))
		return false, nil
	}
	if preview.Telemetry {
		enable := askYesNo(c.stderr, reader, "Enable anonymous telemetry? [y/N] ", false)
		c.chooseTelemetryAtSetup(ctx, enable)
	}
	return true, nil
}

// readSetupKey asks question and takes one key or one click as the answer: y or Y
// is yes, anything else that ends the question (n, Enter, Esc, Ctrl+C, Ctrl+D) is
// no, and a click on one of the two words behind the question is that word.
// Any input typed with it, such as the Enter of a habitual y+Enter, is
// drained so it cannot answer the next prompt. keyed is false when the
// terminal could not be read key by key; nothing was asked then.
func readSetupKey(in *os.File, out io.Writer, question string) (yes, keyed bool) {
	fd := int(in.Fd())
	flags, err := unix.FcntlInt(in.Fd(), unix.F_GETFL, 0)
	if err != nil {
		return false, false
	}
	if flags&unix.O_NONBLOCK == 0 {
		if err := unix.SetNonblock(fd, true); err != nil {
			return false, false
		}
		defer unix.FcntlInt(in.Fd(), unix.F_SETFL, flags)
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return false, false
	}
	fmt.Fprint(out, question+setupWords+setupMouseOn)
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	var key [1]byte
	// The question stands on the normal screen, so its row is not known: a click
	// asks the terminal where the cursor is, which waits right behind the words.
	click := setupReport{}
	answered, enterAnswered := "", false
	for answered == "" {
		n, err := unix.Poll(fds, 1000)
		if err == unix.EINTR || n == 0 && err == nil {
			continue
		}
		if err != nil || fds[0].Revents&unix.POLLIN == 0 {
			answered = "n"
			break
		}
		n, err = unix.Read(fd, key[:])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			answered = "n"
			break
		}
		switch key[0] {
		case 27:
			switch report := readSetupReport(fds); report.kind {
			case setupClick:
				click = report
				fmt.Fprint(out, setupWhere)
			case setupCursor:
				if click.kind == setupClick && click.row == report.row {
					switch setupWordAt(click.col, report.col) {
					case 'y':
						answered, yes = "y", true
					case 'n':
						answered = "n"
					}
				}
				click = setupReport{}
			case setupOther:
				// A press of a button or the wheel answers nothing.
			default:
				answered = "n"
			}
		case 'y', 'Y':
			answered, yes = "y", true
		case 'n', 'N', '\r', '\n', 3, 4:
			answered = "n"
			enterAnswered = key[0] == '\r' || key[0] == '\n'
		}
	}
	fmt.Fprint(out, setupMouseOff)
	// Drain what was typed with the answer, waiting briefly for an Enter that
	// follows the key.
	wait := 300 * time.Millisecond
	if enterAnswered {
		wait = 0
	}
	for until := time.Now().Add(wait); ; {
		n, err := unix.Poll(fds, int(max(0, time.Until(until)).Milliseconds()))
		if err == unix.EINTR {
			continue // a signal is no answer: the Enter may still come
		}
		if n <= 0 || err != nil || fds[0].Revents&unix.POLLIN == 0 {
			break
		}
		var junk [256]byte
		m, err := unix.Read(fd, junk[:])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if m <= 0 || err != nil || strings.ContainsAny(string(junk[:m]), "\r\n") {
			break
		}
	}
	_ = term.Restore(fd, state)
	fmt.Fprintln(out, answered)
	return yes, true
}

// askYesNo reads one answer; an empty answer is def, a closed input is no.
func askYesNo(out io.Writer, reader *bufio.Reader, question string, def bool) bool {
	fmt.Fprint(out, question)
	line, err := reader.ReadString('\n')
	if err != nil && strings.TrimSpace(line) == "" {
		fmt.Fprintln(out)
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return def
	case "y", "yes":
		return true
	}
	return false
}

// telemetryAvailable reports whether setup can offer the telemetry choice.
func (c *command) telemetryAvailable() bool {
	if !cloud.LoadConfig().Enabled() {
		return false
	}
	dir, err := c.machineCloudDir()
	if err != nil {
		return false
	}
	st, err := cloud.NewStore(dir).Load()
	return errors.Is(err, os.ErrNotExist) || (err == nil && !st.TelemetryDisabled)
}

// chooseTelemetryAtSetup saves the answer locally before any registration.
func (c *command) chooseTelemetryAtSetup(ctx context.Context, enable bool) {
	dir, err := c.machineCloudDir()
	if err != nil {
		return
	}
	store := cloud.NewStore(dir)
	if _, _, err := store.SetTelemetryEnabled(ctx, enable); err != nil {
		fmt.Fprintf(c.stderr, "Could not save the telemetry choice: %v.\n", err)
		return
	}
	if enable {
		store.TakeTelemetryNotice(ctx)
		_, _ = cloud.RegisterInstallation(ctx, cloud.LoadConfig(), dir, cloudClientVersion(Version))
		return
	}
	fmt.Fprintln(c.stderr, "Telemetry is off. `marshal telemetry enable` turns it back on.")
}

func joinNamesOr(names []string, none string) string {
	if len(names) == 0 {
		return none
	}
	return joinNames(names)
}
