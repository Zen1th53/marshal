//go:build linux && !governed

package proposalmcp

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestConfinedWorkerReachesProposalBroker(t *testing.T) {
	cfg, cleanup, err := Listen(func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	output, err := workerlaunch.CombinedOutput(exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProposalBrokerDialHelper$", "--", cfg.Endpoint))
	if err != nil {
		t.Fatalf("confined worker could not reach its broker: %s %v", output, err)
	}
	cleanup()
	output, err = workerlaunch.CombinedOutput(exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProposalBrokerDialHelper$", "--", cfg.Endpoint))
	if err == nil {
		t.Fatalf("closed broker still reachable: %s", output)
	}
}

func TestProposalBrokerDialHelper(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	connection, err := net.DialTimeout("unix", os.Args[len(os.Args)-1], 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	connection.Close()
}
