//go:build !governed

package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/marshal/driver"
)

func TestManualNativeHandInStoredWithoutLaunchDetails(t *testing.T) {
	manualReviewStub(t)
	ctx, r, service, order := manualOrderFixture(t, func() bool { return true })
	binary := filepath.Join(t.TempDir(), "worker")
	script := "#!/bin/sh\nprintf 'done\\n' > order-1.txt\nprintf 'checkout: %s\\n' \"$PWD\"\n"
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	native := driver.Codex(binary)
	const arg = "synthetic launch argument"
	native.Args = func(req driver.Request) []string {
		return []string{"-C", req.Worktree, arg}
	}
	service.Drivers["codex"] = native
	if _, err := manualStageAt(t, ctx, r, service, order.RunID, "build", order.TaskID); err != nil {
		t.Fatal(err)
	}
	receipt, err := r.Store().GetMarshalHandIn(ctx, order.RunID, order.TaskID, 1)
	if err != nil {
		t.Fatal(err)
	}
	observed := receipt.Value.RuntimeObserved
	if len(observed) == 0 || observed[0].Command != "codex (headless worker)" || !strings.Contains(observed[0].Output, "checkout: .\n") {
		t.Fatal("stored hand-in lost the worker label or relative checkout diagnostic")
	}
	payload, err := json.Marshal(receipt.Value)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{service.Worktrees, binary, "-C", arg} {
		if strings.Contains(string(payload), private) {
			t.Fatal("stored hand-in contains private launch details")
		}
	}
}
