package app

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// A take-over goes on with a worker's conversation only when its output named it.
func TestWorkerConversationIsReadFromItsOutput(t *testing.T) {
	if hostEdition() != hostEditionDefault {
		t.Skip("a governed worker keeps no conversation to go on with")
	}
	started := time.Now()
	for want, line := range map[string]string{
		"claude-1": `{"type":"system","subtype":"init","session_id":"claude-1"}`,
		"codex-1":  `{"type":"thread.started","thread_id":"codex-1"}`,
		"agy-1":    `{"event":"init","conversation_id":"agy-1","init":{}}`,
		"open-1":   `{"type":"step_start","sessionID":"open-1"}`,
		"":         `{"session_id":"--dangerous"}`,
	} {
		root := t.TempDir()
		dir := statepath.Path(root, workerOutputDir, workerOutputName("run", "task"), "1-"+strconv.FormatInt(started.UnixMilli(), 10)+"-x")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{"stdout.0": "a word\n" + line + "\n", "stdout.4096": "the end\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		got, err := WorkerConversation(root, NativeAgentRecord{RunID: "run", TaskID: "task", StartedAt: started})
		if got != want || (want == "") != errors.Is(err, ErrNoWorkerConversation) || want == "" && !errors.Is(err, model.ErrConflict) {
			t.Errorf("%s: %q %v", line, got, err)
		}
	}
}
