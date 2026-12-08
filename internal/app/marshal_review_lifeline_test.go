package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
)

func TestReviewProcessesDieWithOwner(t *testing.T) {
	const fixture = "MARSHAL_TEST_REVIEW_OWNER"
	if dir := os.Getenv(fixture); dir != "" {
		cli := &MarshalCLI{Provider: "claude", Dir: dir, Binary: filepath.Join(dir, "claude")}
		_, err := cli.Review(requiredMarshalTestContext(t, cli), marshal.Task{PlanTaskID: "a"}, marshal.HandIn{}, marshal.ControlStrict)
		t.Fatal(err)
	}
	dir := t.TempDir()
	// The provider and a helper it starts both append to a heartbeat file.
	// Process IDs are not comparable here: a sandboxed provider runs in its
	// own PID namespace. When the owner dies, the heartbeat must stop.
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(`#!/bin/sh
( while :; do echo helper >> "$MARSHAL_TEST_REVIEW_OWNER/beat"; /bin/sleep 0.05; done ) &
echo started > "$MARSHAL_TEST_REVIEW_OWNER/pids" || exit 2
while :; do echo provider >> "$MARSHAL_TEST_REVIEW_OWNER/beat"; /bin/sleep 0.05; done
`), 0700); err != nil {
		t.Fatal(err)
	}
	owner := exec.Command(os.Args[0], "-test.run", "^TestReviewProcessesDieWithOwner$")
	owner.Env = append(os.Environ(), fixture+"="+dir)
	log, err := os.Create(filepath.Join(dir, "owner.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	owner.Stdout, owner.Stderr = log, log
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Process.Kill(); _ = owner.Wait() }()
	size := func() int64 {
		info, err := os.Stat(filepath.Join(dir, "beat"))
		if err != nil {
			return -1
		}
		return info.Size()
	}
	for deadline := time.Now().Add(12 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "pids")); err == nil && size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			data, _ := os.ReadFile(log.Name())
			t.Fatalf("review did not start: %s", data)
		}
	}
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	for stop := time.Now().Add(5 * time.Second); ; {
		before := size()
		time.Sleep(500 * time.Millisecond)
		if size() == before {
			return
		}
		if time.Now().After(stop) {
			t.Fatal("review processes survived owner death")
		}
	}
}
