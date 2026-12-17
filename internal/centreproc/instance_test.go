//go:build darwin || linux

package centreproc

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/testutil/testgit"
	"github.com/google/uuid"
)

func TestReapRecordedLaunchesOnly(t *testing.T) {
	root := testgit.Canonical(t, t.TempDir())
	foreign := t.TempDir()
	id := uuid.NewString()
	i := instance{root: root, id: id}
	if err := os.MkdirAll(filepath.Dir(i.dir()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statepath.Path(root, "runtime", "control-centre-instance"), []byte(id), 0600); err != nil {
		t.Fatal(err)
	}
	start := func(dir string) *exec.Cmd {
		t.Helper()
		cmd := exec.Command("/bin/sleep", "60")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "MARSHAL_TUI_INSTANCE="+id)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			if cmd.ProcessState == nil {
				_ = cmd.Wait()
			}
		})
		return cmd
	}
	owner := start(root)
	ownerRecord, err := i.capture(owner.Process.Pid, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := i.write("owner", ownerRecord); err != nil {
		t.Fatal(err)
	}
	recorded := start(root)
	unrecorded := start(root)
	moved := start(foreign)
	stale := start(root)
	wrongLaunch := start(root)
	write := func(cmd *exec.Cmd, change func(*launch)) {
		t.Helper()
		rec, err := i.capture(cmd.Process.Pid, root)
		if err != nil {
			t.Fatal(err)
		}
		if change != nil {
			change(&rec)
		}
		if err := i.write(strconv.Itoa(rec.PID), rec); err != nil {
			t.Fatal(err)
		}
	}
	write(recorded, nil)
	write(moved, nil)
	write(stale, func(rec *launch) { rec.Start += "-stale" })
	write(wrongLaunch, func(rec *launch) { rec.Dir = foreign })
	var report bytes.Buffer
	liveCtx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	err = Reap(liveCtx, root, &report)
	cancel()
	if err == nil || !strings.Contains(report.String(), "no verified exit") {
		t.Fatalf("live Board was not respected: %v, %s", err, &report)
	}
	if err := owner.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = owner.Wait()
	report.Reset()
	if err := Reap(t.Context(), root, &report); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		fmt.Sprintf("reaped PID %d", recorded.Process.Pid), "working directory belongs outside", "recorded launch belongs outside",
	} {
		if !strings.Contains(report.String(), want) {
			t.Errorf("missing %q in %s", want, &report)
		}
	}
	// 0.8.14 "quitting no longer prints a stray recovery line": a record
	// whose PID now belongs to another process is skipped without a line.
	stalePID := stale.Process.Pid
	for _, unwanted := range []string{"process exited or its PID was reused", fmt.Sprintf("launch %d:", stalePID), fmt.Sprintf("PID %d ", stalePID)} {
		if strings.Contains(report.String(), unwanted) {
			t.Errorf("stale launch was reported (%q): %s", unwanted, &report)
		}
	}
	for _, cmd := range []*exec.Cmd{unrecorded, moved, stale, wrongLaunch} {
		start, err := startTime(cmd.Process.Pid)
		if err != nil || start == "" {
			t.Errorf("unrelated PID %d was affected: %q, %v", cmd.Process.Pid, start, err)
		}
	}
	done := make(chan error, 1)
	go func() { done <- recorded.Wait() }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "terminated") {
			t.Fatalf("recorded process exit: %v", err)
		}
	case <-time.After(time.Second):
		_ = recorded.Process.Kill()
		<-done
		t.Fatal("recorded process survived")
	}
}
