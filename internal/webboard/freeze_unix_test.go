//go:build unix

package webboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestHungProviderAndBusySQLiteDoNotFreezeBoard(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	pidFile := filepath.Join(dir, "pids")
	binary := filepath.Join(dir, "provider")
	if err := os.WriteFile(binary, []byte(`#!/bin/sh
/bin/sleep 300 &
printf '%s %s\n' "$$" "$!" > "$1"
wait
`), 0o700); err != nil {
		t.Fatal(err)
	}
	releaseHealthy := make(chan struct{})
	finished := make(chan error, 1)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	const deadline = 3 * time.Second
	poller := app.NewPollingServiceWithOptions(app.PollingOptions{
		Now: func() time.Time { return now },
		QuotaJobs: []app.QuotaJob{
			{Provider: "agy", Every: time.Hour, Timeout: deadline, Read: func(ctx context.Context, _ time.Time) usage.Quota {
				_, err := workerlaunch.ReadProvider(ctx, nil, true, binary, pidFile)
				finished <- err
				return usage.Quota{}
			}},
			{Provider: "claude", Every: time.Hour, Read: func(ctx context.Context, now time.Time) usage.Quota {
				select {
				case <-releaseHealthy:
					return usage.Quota{Known: true, AsOf: now, Windows: []usage.Window{{Label: "5h", LeftPercent: 41, ResetsAt: now.Add(time.Hour)}}}
				case <-ctx.Done():
					return usage.Quota{}
				}
			}},
		},
	})
	sub, err := poller.Subscribe(t.Context(), poller.Cursor())
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()

	h := newSettingsHarness(t)
	h.s.source = func() vm.Board {
		b := fixtureRunning()
		for _, q := range poller.Quotas() {
			if q.Known {
				b.Limits = append(b.Limits, vm.ProviderLimits{Provider: q.Provider, Rows: []vm.LimitRow{{Window: q.Windows[0].Label, PercentLeft: 41}}})
			}
		}
		return b
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "busy.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(t.Context(), "CREATE TABLE capabilities (id INT)"); err != nil {
		t.Fatal(err)
	}
	writer, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	attempted := make(chan struct{}, 1)
	if err := h.s.ConfigureSettings(SettingsConfig{Store: h.st, Source: func() SettingsState {
		select {
		case attempted <- struct{}{}:
		default:
		}
		var count int
		_ = db.QueryRow("SELECT COUNT(*) FROM capabilities").Scan(&count)
		return SettingsState{ProjectID: "project", Fence: "session"}
	}}); err != nil {
		t.Fatal(err)
	}
	<-attempted // Discard the setup read.
	// The in-flight capability query waits for a real SQLite write lock.
	if _, err := writer.ExecContext(t.Context(), "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer writer.ExecContext(context.Background(), "ROLLBACK")

	began := time.Now()
	poller.Start(t.Context())
	defer poller.Stop()
	group, child := freezeProviderPIDs(t, pidFile)
	cleanupGroup := true
	t.Cleanup(func() {
		if cleanupGroup {
			_ = syscall.Kill(-group, syscall.SIGKILL)
		}
	})
	_, stream := openStream(t, h.s, h.s.token)
	var frame Frame
	first, ok := nextBoard(t, stream, time.Second)
	if !ok || json.Unmarshal([]byte(first.data), &frame) != nil || freezeFrameHasClaude(frame) {
		t.Fatalf("no initial frame before the healthy read: %+v", first)
	}
	select {
	case <-attempted:
	default:
		t.Fatal("no frame capability read attempted under the SQLite lock")
	}
	close(releaseHealthy)
	select {
	case event := <-sub.Events():
		if qs := event.Observation.Quotas; len(qs) != 1 || qs[0].Provider != "claude" {
			t.Fatalf("first published quotas = %+v", qs)
		}
	case <-time.After(time.Second):
		t.Fatal("the healthy provider waited for the hung provider")
	}

	event, ok := nextBoard(t, stream, time.Second)
	if !ok || event.id == first.id || json.Unmarshal([]byte(event.data), &frame) != nil || !freezeFrameHasClaude(frame) {
		t.Fatalf("no healthy provider update in the stream: %+v", event)
	}

	client := &http.Client{Timeout: time.Second}
	q, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+h.s.Addr()+"/api/board", nil)
	if err != nil {
		t.Fatal(err)
	}
	q.Header.Set("Authorization", "Bearer "+h.s.token)
	response, err := client.Do(q)
	if err != nil {
		t.Fatalf("GET /api/board did not answer within one second: %v", err)
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(&frame); response.StatusCode != http.StatusOK || err != nil || !freezeFrameHasClaude(frame) {
		t.Fatalf("GET /api/board status %d, limits %+v, error %v", response.StatusCode, frame.Limits, err)
	}
	select {
	case err := <-finished:
		t.Fatalf("fake provider finished before its deadline: %v", err)
	default:
	}
	select {
	case err := <-finished:
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > deadline+time.Second {
			t.Fatalf("provider deadline: %v after %s", err, time.Since(began))
		}
	case <-time.After(deadline + time.Second):
		t.Fatal("inherited provider pipe prevented the read from returning")
	}
	for _, pid := range []int{group, child} {
		waitFreezeProcessGone(t, pid)
	}
	cleanupGroup = false
}

func freezeFrameHasClaude(frame Frame) bool {
	for _, entry := range frame.Limits {
		if entry.Provider == "claude" && len(entry.Rows) == 1 && entry.Rows[0].PercentLeft == 41 {
			return true
		}
	}
	return false
}

func freezeProviderPIDs(t *testing.T, path string) (int, int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(path)
		if parts := strings.Fields(string(raw)); len(parts) == 2 && strings.HasSuffix(string(raw), "\n") {
			parent, parentErr := strconv.Atoi(parts[0])
			child, childErr := strconv.Atoi(parts[1])
			if parentErr == nil && childErr == nil && parent > 1 && child > 1 {
				return parent, child
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("fake provider did not start")
	return 0, 0
}

func waitFreezeProcessGone(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		// Linux may leave a killed orphan as a zombie until PID 1 reaps it.
		if raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && strings.Contains(string(raw), ") Z ") {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("provider process %d survived the deadline", pid)
}
