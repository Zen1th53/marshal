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
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/testutil/processcheck"
	"github.com/Zen1th53/marshal/internal/usage"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

func TestHungProviderAndBusySQLiteDoNotFreezeBoard(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	provider := processcheck.NewLifetimePipe(t, "hung provider")
	child := processcheck.NewLifetimePipe(t, "hung provider child")
	binary := filepath.Join(dir, "provider")
	if err := os.WriteFile(binary, []byte(`#!/bin/sh
set -eu
(
  exec 3>"$2"
  printf x >&3
  exec /bin/sleep 30
) &
exec 3>"$1"
printf x >&3
wait
`), 0o700); err != nil {
		t.Fatal(err)
	}
	releaseHealthy := make(chan struct{})
	finished := make(chan error, 1)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	// Each wait below is far shorter than the hung read and the SQLite lock,
	// so a Board that waits for either one still fails.
	const deadline = 8 * time.Second
	const wait = 3 * time.Second
	poller := app.NewPollingServiceWithOptions(app.PollingOptions{
		Now: func() time.Time { return now },
		QuotaJobs: []app.QuotaJob{
			{Provider: "agy", Every: time.Hour, Timeout: deadline, Read: func(ctx context.Context, _ time.Time) usage.Quota {
				_, err := workerlaunch.ReadProvider(ctx, nil, true, binary, provider.Path, child.Path)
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
	db, err := sql.Open("sqlite", filepath.Join(dir, "busy.sqlite")+"?_pragma=busy_timeout(60000)")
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
	provider.WaitStarted(t, wait)
	child.WaitStarted(t, wait)
	_, stream := openStream(t, h.s, h.s.token)
	var frame Frame
	first, ok := nextBoard(t, stream, wait)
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
	case <-time.After(wait):
		t.Fatal("the healthy provider waited for the hung provider")
	}

	event, ok := nextBoard(t, stream, wait)
	if !ok || event.id == first.id || json.Unmarshal([]byte(event.data), &frame) != nil || !freezeFrameHasClaude(frame) {
		t.Fatalf("no healthy provider update in the stream: %+v", event)
	}

	client := &http.Client{Timeout: wait}
	q, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+h.s.Addr()+"/api/board", nil)
	if err != nil {
		t.Fatal(err)
	}
	q.Header.Set("Authorization", "Bearer "+h.s.token)
	response, err := client.Do(q)
	if err != nil {
		t.Fatalf("GET /api/board did not answer in time: %v", err)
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
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > deadline+wait {
			t.Fatalf("provider deadline: %v after %s", err, time.Since(began))
		}
	case <-time.After(deadline + wait):
		t.Fatal("inherited provider pipe prevented the read from returning")
	}
	provider.WaitExited(t, wait)
	child.WaitExited(t, wait)
}

func freezeFrameHasClaude(frame Frame) bool {
	for _, entry := range frame.Limits {
		if entry.Provider == "claude" && len(entry.Rows) == 1 && entry.Rows[0].PercentLeft == 41 {
			return true
		}
	}
	return false
}
