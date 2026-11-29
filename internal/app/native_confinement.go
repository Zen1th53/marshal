package app

import (
	"context"
	"errors"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/sandbox"
	"os/exec"
	"runtime"
)

func ProbeNativeSandbox(ctx context.Context) (string, bool) {
	if runtime.GOOS != "linux" {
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

// wrapMarshalReadOnlySandbox wraps command in Linux bubblewrap with the
// project worktree and its Git metadata mounted read-only.
func WrapNativeReadOnlySandbox(ctx context.Context, root string, command []string) (model.CommandSpec, error) {
	bin, ok := ProbeNativeSandbox(ctx)
	if !ok {
		return model.CommandSpec{}, errors.New("Linux bubblewrap isolation is unavailable")
	}
	return sandbox.NewBwrap(bin).Wrap(model.SandboxRequest{
		Worktree:         root,
		ReadOnlyWorktree: true,
	}, command)
}
