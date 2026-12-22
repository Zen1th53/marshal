package webboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/model"
)

// An open view needs the page's sign-in, stays with the attempt it began with
// when the task gets another, starts again when its place is gone, and never
// carries a secret.
func TestWorkerOutputStaysWithItsAttempt(t *testing.T) {
	s, err := Start(fixtureRunning, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	secret, newest, exit := "ghp_"+strings.Repeat("a1B2", 9), "one", 3
	s.ConfigureWorkerOutput(WorkerOutputSource{
		Newest: func(_ context.Context, task string) (string, string, error) {
			if task != "run/a" {
				return "", "", model.ErrNotFound
			}
			return "worker", newest, nil
		},
		Read: func(_ context.Context, worker, attempt string, after uint64) (WorkerOutputPart, error) {
			switch after {
			case 0:
				return WorkerOutputPart{Entries: []WorkerEntry{{Lines: []string{"  " + attempt + " " + secret}}}, Next: 7}, nil
			case 7:
				return WorkerOutputPart{Next: 9, Skipped: 2}, nil
			}
			return WorkerOutputPart{}, model.ErrConflict
		},
	})
	if r := get(t, s, "GET", workerOutputPath+"?task=run/a", "", ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no bearer: %d", r.StatusCode)
	}
	if code := read(t, s, workerOutputPath+"?task=other", nil); code != http.StatusNotFound {
		t.Errorf("unknown task: %d", code)
	}
	if code := read(t, s, workerOutputPath+"?id=worker", nil); code != http.StatusBadRequest {
		t.Errorf("raw place: %d", code)
	}
	path := workerOutputPath + "?task=run/a"
	ask := func() (reply WorkerOutputReply) {
		t.Helper()
		if code := read(t, s, path, &reply); code != http.StatusOK {
			t.Fatalf("%d", code)
		}
		if raw, _ := json.Marshal(reply); strings.Contains(string(raw), secret) {
			t.Fatalf("a secret reached the page: %s", raw)
		}
		path = workerOutputPath + "?id=" + url.QueryEscape(reply.Next)
		return reply
	}
	if first := ask(); len(first.Entries) != 1 || !strings.HasPrefix(first.Entries[0].Lines[0], "  one ") {
		t.Fatalf("%+v", first)
	}
	newest = "two"
	if silent := ask(); silent.Skipped != 2 || silent.Ended || silent.Next == "" {
		t.Fatalf("%+v", silent)
	}
	if again := ask(); !again.Restarted || !strings.HasPrefix(again.Entries[0].Lines[0], "  one ") {
		t.Fatalf("%+v", again)
	}
	s.ConfigureWorkerOutput(WorkerOutputSource{
		Newest: func(context.Context, string) (string, string, error) { return "worker", "one", nil },
		Read: func(context.Context, string, string, uint64) (WorkerOutputPart, error) {
			return WorkerOutputPart{Ended: true, ExitCode: &exit}, nil
		},
	})
	if end := ask(); !end.Ended || end.Next != "" || end.ExitCode == nil || *end.ExitCode != exit {
		t.Fatalf("%+v", end)
	}
}
