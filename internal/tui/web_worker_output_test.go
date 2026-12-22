package tui

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// The Web Board reads the same worker, in words, without a secret that only
// this workspace knows.
func TestWebReadsTheWorkerOfATask(t *testing.T) {
	w := workerWorkspace(t)
	if _, err := app.Bootstrap(t.Context(), w.workDir); err != nil {
		t.Fatal(err)
	}
	runtime, err := app.Open(t.Context(), w.workDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	w.AttachRuntime(runtime, projectid.ID(runtime.ProjectIdentity()))
	const secret = "plain-words-only-we-know"
	w.mu.Lock()
	w.state.KnownSecrets = []string{secret}
	w.mu.Unlock()
	d := workerDriver(w, shellWorker(`echo '{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"make test"}}]}}'; printf '\033[31m  said `+secret+`\033[0m\n'; exit 4`))
	h, err := d.Launch(t.Context(), workerRequest(t, w, "RUN", "one"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = d.Wait(t.Context(), h)
	source := w.webWorkerOutput()
	worker, attempt, err := source.Newest(t.Context(), "RUN/one")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	var after uint64
	waitForWorker(t, "its end on the Web", func() bool {
		part, err := source.Read(t.Context(), worker, attempt, after)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range part.Entries {
			lines = append(lines, e.Lines...)
		}
		after = part.Next
		return part.Ended && part.ExitCode != nil && *part.ExitCode == 4
	})
	text := strings.Join(lines, "\n")
	if !strings.HasPrefix(text, "> Bash make test\n  said ") || strings.Contains(text, secret) || strings.Contains(text, "[31m") {
		t.Fatalf("%q", text)
	}
}
