//go:build linux || darwin

package workerterminal

import (
	"bytes"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"

	"github.com/Zen1th53/marshal/internal/processgroup"
)

type countingMeter struct {
	started, outputs atomic.Int32
	ref              processgroup.Reference
}

func (m *countingMeter) Started(ref processgroup.Reference) { m.ref = ref; m.started.Add(1) }
func (m *countingMeter) Output()                            { m.outputs.Add(1) }

func TestMeterFollowsAWorkerAndChangesNothing(t *testing.T) {
	m := &countingMeter{}
	ctx := WithMeter(t.Context(), m)
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("/bin/sh", "-c", "printf one; printf two >&2; exit 3")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	done, err := Attach(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := Started(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil || cmd.ProcessState.ExitCode() != 3 {
		t.Fatalf("exit: %v", err)
	}
	if stdout.String() != "one" || stderr.String() != "two" {
		t.Fatalf("output %q, %q", stdout.String(), stderr.String())
	}
	if m.started.Load() != 1 || m.outputs.Load() != 2 {
		t.Fatalf("%d starts, %d outputs", m.started.Load(), m.outputs.Load())
	}
}

func TestMeterLeavesFilesAndMissingOutputsAlone(t *testing.T) {
	ctx := WithMeter(t.Context(), &countingMeter{})
	cmd := exec.Command("true")
	cmd.Stderr = os.Stderr
	if _, err := Attach(ctx, cmd); err != nil {
		t.Fatal(err)
	}
	if cmd.Stdout != nil || cmd.Stderr != os.Stderr {
		t.Fatalf("outputs were replaced: %T, %T", cmd.Stdout, cmd.Stderr)
	}
	var out bytes.Buffer
	cmd = exec.Command("true")
	cmd.Stdout = &out
	if _, err := Attach(t.Context(), cmd); err != nil || cmd.Stdout != &out {
		t.Fatalf("a worker without a meter was changed: %T, %v", cmd.Stdout, err)
	}
}
