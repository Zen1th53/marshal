package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/tmux"
)

// controlCentreOutdatedNotice is shown when the running control centre was
// started by an older Marshal and the owner did not restart it.
const controlCentreOutdatedNotice = "Marshal was updated, but this project's control centre still runs the previous version. Type /quit in it and run marshal again to load the update."

// controlCentreBinaryFile records which Marshal binary started the control
// centre, so a later launch can tell it was updated since.
func controlCentreBinaryFile(root string) string {
	return statepath.Path(root, "runtime", "control-centre-binary")
}

func binaryIdentity(exe string) string {
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s %d %d", exe, info.Size(), info.ModTime().UnixNano())
}

func recordControlCentreBinary(root, exe string) {
	identity := binaryIdentity(exe)
	if identity == "" {
		return
	}
	path := controlCentreBinaryFile(root)
	if err := os.MkdirAll(statepath.Path(root, "runtime"), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, []byte(identity+"\n"), 0o600)
}

// controlCentreOutdated reports whether the running control centre was
// started by a different build of Marshal than this one. An unknown start
// (no record, from before this check existed) is not called outdated.
func controlCentreOutdated(root, exe string) bool {
	data, err := os.ReadFile(controlCentreBinaryFile(root))
	if err != nil {
		return false
	}
	current := binaryIdentity(exe)
	return current != "" && strings.TrimSpace(string(data)) != current
}

// confirmRestartUpdated asks the owner, on the terminal, before replacing a
// running control centre; it may be supervising work.
func (c *command) confirmRestartUpdated() bool {
	fmt.Fprint(c.stderr, "Marshal was updated, but this project's control centre still runs the previous version.\nRestart it now to load the update? Anything the control centre is running stops. [Y/n] ")
	line, err := bufio.NewReader(c.stdin).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "" || answer == "y" || answer == "yes"
}

// olderControlCentreNotice is shown when an older control centre for this
// project runs on another tmux server and the owner keeps it.
const olderControlCentreNotice = "An older control centre for this project is still running on another tmux server; opening it. Type /quit in it and run marshal again to start a new one."

// The socket discovery and confirmation seams are replaced in tests.
var (
	olderControlCentreSockets = tmux.OtherServerSockets
	olderControlCentreFind    = tmux.SessionElsewhere
	olderControlCentreRun     = tmux.RunOnServer
	olderControlCentreAttach  = tmux.AttachSessionOnServer
	olderControlCentreHeld    = app.ProjectHeldElsewhere
	olderControlCentreConfirm = func(c *command) bool { return c.isInteractiveTerminal() && c.confirmReplaceOlder() }
)

func (c *command) attachOrReplaceOlderCentre(ctx context.Context, root, name, socket string, lock *os.File, start func() error) error {
	run := func(ctx context.Context, args ...string) ([]byte, error) {
		return olderControlCentreRun(ctx, socket, args...)
	}
	centre, err := centreStatus(ctx, run, name)
	if err != nil {
		return fmt.Errorf("inspect earlier Marshal session: %w", err)
	}
	if centre.id == "" {
		return fmt.Errorf("cannot verify the earlier session belongs to Marshal")
	}
	alive, err := centreChildAlive(ctx, centre.shell)
	if err != nil {
		return err
	}
	if !alive || olderControlCentreConfirm(c) {
		if err := centre.kill(ctx, run); err != nil {
			if stillLive, _ := centreChildAlive(ctx, centre.shell); !alive || !stillLive {
				return fmt.Errorf("stop earlier Marshal session: %w", err)
			}
			fmt.Fprintf(c.stderr, "Could not stop the older control centre: %v\n", err)
		} else {
			for deadline := time.Now().Add(5 * time.Second); olderControlCentreHeld(root) && time.Now().Before(deadline); {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}
			}
			return start()
		}
	}
	fmt.Fprintln(c.stderr, olderControlCentreNotice)
	if c.offerRunningControlCentreHomes(ctx, root, false) == homeHandshakeUnavailable {
		fmt.Fprintln(c.stderr, legacyHomeNotice)
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return c.attachControlCentre(ctx, root, name, run, centre,
		func(ctx context.Context, id string, in io.Reader, out, stderr io.Writer) error {
			return olderControlCentreAttach(ctx, socket, id, in, out, stderr)
		})
}

// confirmReplaceOlder asks the owner, on the terminal, before stopping a
// control centre on another tmux server; it may be supervising work.
func (c *command) confirmReplaceOlder() bool {
	fmt.Fprint(c.stderr, "An older control centre for this project is still running on another tmux server. It may be using different provider homes.\nReplace it now using this launch's provider homes? Anything it is running stops. [Y/n] ")
	line, err := bufio.NewReader(c.stdin).ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "" || answer == "y" || answer == "yes"
}
