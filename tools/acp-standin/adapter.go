package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport/acp/acptest"
)

// longest is how long a program that does not want to end may run. Nothing of
// a failed proof stays on the machine for ever.
const longest = 10 * time.Minute

// adapter runs the agent of an installed package.
func adapter(ctx context.Context, k *kit, entry string, args []string, in io.Reader, out, diagnostics io.Writer) (int, error) {
	name, version, err := readPackage(entry)
	if err != nil {
		return 1, err
	}
	if len(args) == 1 && args[0] == "--version" {
		_, err := io.WriteString(out, version+"\n")
		return 0, err
	}
	s, err := k.scenario(name, version)
	if err != nil {
		return 1, err
	}
	if s.Stubborn {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), longest)
		defer cancel()
	}
	pid := os.Getpid()
	a := acptest.Agent{Face: name, Version: version, Scenario: s, Args: args, Env: os.Environ(), Store: k,
		Journal: func(e acptest.Entry) { k.write(e, pid) },
		Child: func(kind string) (func(), error) {
			return startChild(k, kind)
		}}
	return a.Run(ctx, in, out, diagnostics), nil
}

// startChild starts the program below the adapter. It is this program again.
func startChild(k *kit, kind string) (func(), error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	command := exec.Command(self, "child", kind)
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	k.record("child", map[string]any{"kind": kind, "pid": command.Process.Pid})
	return func() {
		_ = input.Close()
		if kind == "tidy" {
			_ = command.Wait()
		}
	}, nil
}

// child is the program below the adapter: a tidy one ends with its input, a
// stubborn one ignores that and every polite signal.
func child(ctx context.Context, args []string, in io.Reader) int {
	if len(args) == 1 && args[0] == "stubborn" {
		signal.Ignore(os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		time.Sleep(longest)
		return 0
	}
	ended := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, in); close(ended) }()
	select {
	case <-ended:
	case <-ctx.Done():
	case <-time.After(longest):
	}
	return 0
}
