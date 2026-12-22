package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A Stop ends the question for a CLI's version although a child of that CLI
// lives on and keeps the output open.
func TestStopEndsTheVersionCheckOfAHangingCLI(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	script := "#!/bin/sh\nsleep 40 &\n: > '" + started + "'\nwait\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	done := make(chan string, 1)
	go func() { done <- installedCLIVersion(ctx, "codex") }()
	for deadline := time.Now().Add(8 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the CLI did not start")
		}
	}
	stop()
	select {
	case version := <-done:
		if version != "" {
			t.Fatalf("version = %q", version)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the stopped version check still waits")
	}
}
