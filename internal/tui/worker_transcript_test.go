package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/projectid"
)

// An open worker shows what it prints now and how it ended, and closing it
// ends the reading.
func TestOpenWorkerShowsLiveOutputAndEnd(t *testing.T) {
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
	gate := filepath.Join(t.TempDir(), "go")
	d := workerDriver(w, shellWorker(`echo '{"type":"assistant","message":{"content":[{"type":"text","text":"first words"},{"type":"tool_use","name":"Bash","input":{"command":"make test"}}]}}'; while [ ! -e "`+gate+`" ]; do sleep 0.05; done; echo '{"type":"assistant","message":{"content":[{"type":"text","text":"last words"}]}}'; echo '{"type":"result","result":"last words"}'; exit 4`))
	h, err := d.Launch(t.Context(), workerRequest(t, w, "RUN", "one"))
	if err != nil {
		t.Fatal(err)
	}
	answer := func() string {
		w.mu.RLock()
		defer w.mu.RUnlock()
		return w.answer
	}
	w.openWorker("RUN", "one", "test-1")
	open := w.boardUI.worker
	waitForWorker(t, "its live output", func() bool {
		s := answer()
		return strings.Contains(s, "first words\n> Bash make test") && strings.Contains(s, "The worker is running.")
	})
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = d.Wait(t.Context(), h)
	waitForWorker(t, "its end", func() bool {
		s := answer()
		return strings.Count(s, "last words") == 1 && strings.Contains(s, "The worker has ended (exit code 4).")
	})
	// The one line that a finished build leaves does not take the box.
	w.publishBoardAnswer("Build finished.", false, nil)
	if !w.syncWorkerTranscript() || open.note != "Build finished." || !strings.Contains(answer(), "last words") {
		t.Fatalf("the open worker gave way to a note: %q", answer())
	}
	// Esc: the box is acknowledged, and the next paint ends the reading.
	w.boardUI.ackSeq = open.seq
	if w.syncWorkerTranscript() || w.boardUI.worker != nil {
		t.Fatal("the closed worker is still followed")
	}
}

// The count of skipped lines stays in sight however much comes after it.
func TestWorkerTranscriptKeepsTheSkippedCount(t *testing.T) {
	view := &workerTranscript{skipped: 7000, state: "The worker is running."}
	for range 3 * workerTranscriptKept {
		view.add("line")
	}
	if got := view.text(); !strings.HasSuffix(got, "(7000 lines skipped)\nThe worker is running.") {
		t.Fatalf("%q", got[max(0, len(got)-100):])
	}
}

func TestWorkerLineMasksDecodedText(t *testing.T) {
	// A governed worker prints only its result.
	if got := workerLine(`{"type":"result","is_error":false,"result":"done"}`); len(got) != 1 || got[0] != "done" {
		t.Fatalf("%q", got)
	}
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	line := `{"type":"assistant","message":{"content":[{"type":"text","text":"gh\u0070_` + secret[4:] + `"}]}}`
	if got := strings.Join(workerLine(line), "\n"); got == "" || strings.Contains(got, secret) {
		t.Fatalf("%q", got)
	}
}
