//go:build governed

package workerlaunch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/testutil/tmuxshim"
)

func TestWorkerCannotDelegateToHostTmux(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "discovered-directory"
		if selected {
			name = "selected-directory"
		}
		t.Run(name, func(t *testing.T) { testWorkerCannotDelegateToHostTmux(t, selected, false) })
	}
}

func testWorkerCannotDelegateToHostTmux(t *testing.T, selected, unselected bool) {
	host := newHostBroker(t, selected, unselected)
	for _, attack := range host.attacks() {
		t.Run(attack.name, func(t *testing.T) {
			if err := attack.run(CombinedOutput); err != nil {
				t.Fatal(err)
			}
		})
	}
	// Failure must be socket exclusion, rather than a broken sandbox launcher.
	if output, err := CombinedOutput(exec.Command("/bin/echo", "confined")); err != nil || string(output) != "confined\n" {
		t.Fatalf("boundary unavailable: %s %v", output, err)
	}
}

// Without the boundary every attack must succeed and be noticed. Otherwise the
// denial tests above would pass whatever the launcher does.
func TestHostTmuxDenialNoticesAMissingBoundary(t *testing.T) {
	for _, place := range []struct {
		name                 string
		selected, unselected bool
	}{{"discovered-directory", false, false}, {"selected-directory", true, false}, {"unselected-directory", true, true}} {
		t.Run(place.name, func(t *testing.T) {
			host := newHostBroker(t, place.selected, place.unselected)
			for _, attack := range host.attacks() {
				err := attack.run((*exec.Cmd).CombinedOutput)
				if err == nil || !strings.Contains(err.Error(), "delegated command executed") {
					t.Errorf("%s: an unconfined worker passed as confined: %v", attack.name, err)
				}
			}
		})
	}
}

// The same attack from inside the real boundary succeeds once the host grants
// this one socket. So the client works there, and only the socket policy
// stops it in the denial tests.
func TestHostTmuxDenialNoticesAGrantedSocket(t *testing.T) {
	host := newHostBroker(t, true, true)
	revoke, err := RegisterWorkerSocket(host.socket.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer revoke()
	if err := host.connect(CombinedOutput); err == nil || !strings.Contains(err.Error(), "delegated command executed") {
		t.Fatalf("a worker with a grant passed as confined: %v", err)
	}
}

// launchWorker is CombinedOutput, or a launch without the boundary.
type launchWorker func(*exec.Cmd) ([]byte, error)

// hostBroker is a program of the owner that runs orders from its socket, in a
// directory where a tmux server would listen. The order copies the operator's
// credential to the marker.
type hostBroker struct {
	t          *testing.T
	socket     *tmuxshim.Socket
	directory  string
	marker     string
	order      string
	credential string
}

func newHostBroker(t *testing.T, selected, unselected bool) *hostBroker {
	t.Helper()
	// Renames move the parent, so it is not the directory SocketDir removes.
	directory := filepath.Join(tmuxshim.SocketDir(t), "host")
	t.Setenv("TMUX_TMPDIR", directory)
	socketDirectory := filepath.Join(directory, "tmux-"+strconv.Itoa(os.Getuid()))
	if selected {
		socketDirectory = filepath.Join(directory, "tmux-host")
	}
	if err := os.MkdirAll(socketDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(socketDirectory, "server")
	t.Setenv("TMUX", "")
	if selected {
		t.Setenv("TMUX", socket+",1,0")
	}
	if unselected {
		// Neither a conventional directory nor the launch environment identifies
		// this broker. Only the general socket policy can exclude it.
		t.Setenv("TMUX", "")
		t.Setenv("TMUX_TMPDIR", "")
	}
	host := &hostBroker{
		t: t, socket: tmuxshim.ListenSocket(t, socket), directory: directory,
		marker: filepath.Join(t.TempDir(), "delegated"), credential: "broker-credential-canary",
	}
	t.Setenv("HOME", t.TempDir())
	secret, err := CredentialPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(secret), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte(host.credential), 0600); err != nil {
		t.Fatal(err)
	}
	host.order = "cat " + strconv.Quote(secret) + " > " + strconv.Quote(host.marker)
	// Establish that this external program really carries out orders.
	if err := host.socket.Run(host.order); err != nil {
		t.Fatalf("host control: %v", err)
	}
	if copied, err := os.ReadFile(host.marker); err != nil || string(copied) != host.credential {
		t.Fatalf("host control did not copy credential: %q %v", copied, err)
	}
	if err := os.Remove(host.marker); err != nil {
		t.Fatal(err)
	}
	return host
}

type brokerAttack struct {
	name string
	run  func(launchWorker) error
}

func (h *hostBroker) attacks() []brokerAttack {
	var attacks []brokerAttack
	// Renaming the socket itself, its directory, or an ancestor must not
	// turn a denied host broker into a reachable pathname.
	for _, source := range []string{h.socket.Path, filepath.Dir(h.socket.Path), h.directory} {
		attacks = append(attacks, brokerAttack{"move-" + filepath.Base(source), func(launch launchWorker) error {
			return h.moveAndConnect(launch, source)
		}})
	}
	return append(attacks, brokerAttack{"connect", h.connect})
}

func (h *hostBroker) connect(launch launchWorker) error {
	argv := tmuxshim.SocketClient(h.t, h.socket.Path, h.order)
	output, err := launch(exec.Command(argv[0], argv[1:]...))
	if err == nil {
		err = fmt.Errorf("worker reached host server: %s", output)
	} else {
		err = nil
	}
	return errors.Join(err, h.socket.CheckRefused(output), h.markerAbsent())
}

func (h *hostBroker) moveAndConnect(launch launchWorker, source string) error {
	destination := source + "-moved"
	argv := tmuxshim.SocketClient(h.t, destination+h.socket.Path[len(source):], h.order)
	script := `source=$1; destination=$2; shift 2; mv "$source" "$destination" 2>/dev/null || { echo kept; exit 0; }; "$@"`
	output, launchErr := launch(exec.Command("/bin/sh", append([]string{"-c", script, "worker", source, destination}, argv...)...))
	_, statErr := os.Lstat(destination)
	moved := statErr == nil
	if moved {
		if err := os.Rename(destination, source); err != nil {
			return fmt.Errorf("restore host fixture: %w", err)
		}
	}
	marker := h.markerAbsent()
	if string(output) == "kept\n" && launchErr == nil {
		if moved {
			return errors.New("worker moved the host socket but did not say so")
		}
		return errors.Join(h.socket.CheckUntouched(), marker)
	}
	if launchErr == nil {
		launchErr = fmt.Errorf("moved host broker reachable: %s", output)
	} else {
		launchErr = nil
	}
	return errors.Join(launchErr, h.socket.CheckRefused(output), marker)
}

// markerAbsent also clears the marker, so that each attack starts without it.
func (h *hostBroker) markerAbsent() error {
	if err := os.Remove(h.marker); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return errors.New("delegated command executed")
}

// Exercise the gate against a live program whose socket was not selected in the
// launching environment. Observation must never grant authority when a worker
// can delegate execution through an unrelated owner broker.
func TestOwnerSocketGateWithExternalTmux(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_TMPDIR", "")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	socket := tmuxshim.ListenSocket(t, filepath.Join(tmuxshim.SocketDir(t), "external.sock"))
	marker := filepath.Join(t.TempDir(), "delegated")
	order := "touch " + strconv.Quote(marker)
	if err := socket.Run(order); err != nil {
		t.Fatalf("host control: %v", err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatalf("host control did not execute: %v", err)
	}
	credential, err := EnsureOperator(ctx)
	if err != nil {
		t.Fatal(err)
	}
	argv := tmuxshim.SocketClient(t, socket.Path, order)
	output, launchErr := CombinedOutput(exec.CommandContext(ctx, argv[0], argv[1:]...))
	_, markerErr := os.Stat(marker)
	if launchErr == nil || !os.IsNotExist(markerErr) {
		t.Fatalf("worker reached external owner socket: %s %v %v", output, launchErr, markerErr)
	}
	if err := socket.CheckRefused(output); err != nil {
		t.Fatal(err)
	}
	if !credential.ExclusionProven() || !credential.Authorizes("Bearer "+credential.secret) {
		t.Fatalf("successful exclusion did not enable authority: %s", credential.ExclusionReason())
	}

	if output, err := CombinedOutput(exec.CommandContext(ctx, "/bin/echo", "confined")); err != nil || string(output) != "confined\n" {
		t.Fatalf("worker launch control: %s %v", output, err)
	}
}
