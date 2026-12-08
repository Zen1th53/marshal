package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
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
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(`#!/bin/sh
/bin/sleep 30 &
echo "$$ $!" > "$MARSHAL_TEST_REVIEW_OWNER/pids" || exit 2
wait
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
	for deadline := time.Now().Add(12 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(filepath.Join(dir, "pids"))
		fields := strings.Fields(string(data))
		if len(fields) == 2 {
			pids := make([]int, 2)
			for i, field := range fields {
				pids[i], err = strconv.Atoi(field)
				if err != nil || pids[i] <= 1 {
					t.Fatalf("invalid PID: %q", field)
				}
				defer syscall.Kill(pids[i], syscall.SIGKILL)
			}
			if err := owner.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			for _, pid := range pids {
				for exit := time.Now().Add(2 * time.Second); ; time.Sleep(20 * time.Millisecond) {
					stat, _ := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
					if syscall.Kill(pid, 0) == syscall.ESRCH || strings.Contains(string(stat), ") Z ") {
						break
					}
					if time.Now().After(exit) {
						t.Errorf("review process %d survived owner death", pid)
						break
					}
				}
			}
			return
		}
		if time.Now().After(deadline) {
			data, _ := os.ReadFile(log.Name())
			t.Fatalf("review did not start: %s", data)
		}
	}
}
