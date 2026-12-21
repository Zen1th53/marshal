//go:build linux || darwin

package processgroup_test

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/workerterminal"
)

// A worker on its own terminal must be able to read from it: a background
// group would be suspended at the first read.
func TestOwnedWorkerReadsItsTerminal(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	result := filepath.Join(t.TempDir(), "input")
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `IFS= read -r line && printf %s "$line" > "$1"`, "worker", result)
	release, err := processgroup.WrapOwned(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var terminal net.Conn
	hosted := workerterminal.WithInteractive(workerterminal.WithHost(ctx, func(_ context.Context, socket string) error {
		var err error
		terminal, err = net.Dial("unix", socket)
		return err
	}))
	closeTerminal, err := workerterminal.Attach(hosted, cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTerminal()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := terminal.Write([]byte("typed text\n")); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("worker did not finish: %v", err)
	}
	if got, err := os.ReadFile(result); err != nil || string(got) != "typed text" {
		t.Fatalf("worker read %q (%v)", got, err)
	}
}
