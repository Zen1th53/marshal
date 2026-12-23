package app

import (
	"context"
	"errors"
	"os/exec"
	"runtime"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func ProbeNativeSandbox(ctx context.Context) (string, bool) {
	if !workerlaunch.OSConfinement || runtime.GOOS != "linux" {
		return "", false
	}
	bin, err := exec.LookPath("bwrap")
	if err != nil || bin == "" {
		return "", false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cap := sandbox.NewBwrap(bin).Probe(ctx)
	if !cap.Available {
		return "", false
	}
	return bin, true
}

// WrapNativeReadOnlySandbox wraps command in Linux bubblewrap with the
// project worktree and its Git metadata mounted read-only. Of Marshal's own
// folder only the ones that the Marshal reads are there: everything else in it,
// also what is made later, is hidden.
func WrapNativeReadOnlySandbox(ctx context.Context, root string, command []string) (model.CommandSpec, error) {
	bin, ok := ProbeNativeSandbox(ctx)
	if !ok {
		return model.CommandSpec{}, errors.New("Linux bubblewrap isolation is unavailable")
	}
	return sandbox.NewBwrap(bin).Wrap(readOnlyProject(root), command)
}

// marshalReadableFolders are the folders in Marshal's own folder that the Marshal
// reads directly.
var marshalReadableFolders = []string{"inbox", "briefing", "marshal", "proposals"}

func readOnlyProject(root string) model.SandboxRequest {
	return model.SandboxRequest{Worktree: root, ReadOnlyWorktree: true, HiddenDir: statepath.DirName, ShownDirs: marshalReadableFolders}
}
