//go:build governed

package chattransport_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

// savedClaudeSession is a conversation "source" whose file has the given text.
func savedClaudeSession(t *testing.T, text string) (*chattransport.ClaudeSession, *argsRunner, string) {
	t.Helper()
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "projects", "-project", "source.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &argsRunner{scriptedClaude: newScriptedClaude(t, 1)}
	d := chattransport.NewClaudeSession(chattransport.DriverOptions{Runner: r})
	t.Cleanup(func() { r.current().end(""); _ = d.Close() })
	if err := d.Start(t.Context(), chattransport.Session{Binary: "claude", Dir: home, Env: []string{"HOME=" + home}, SessionID: "source"}); err != nil {
		t.Fatal(err)
	}
	return d, r, path
}

// Claude's file is read while Claude may be writing it, and it can be very long.
func TestClaudeSavedFileIsReadAsItIs(t *testing.T) {
	source := chattransport.SessionRef{ID: "source"}
	long := strings.Repeat("x", 3<<20)
	var many strings.Builder
	parent := "answer-3"
	for i := range 20_000 {
		id := "more-" + strconv.Itoa(i)
		many.WriteString(`{"type":"system","uuid":"` + id + `","parentUuid":"` + parent + `"}` + "\n")
		parent = id
	}
	for name, more := range map[string]string{
		"a half-written last line": `{"type":"assistant","uuid":"answer-4","parentUuid":"answer-3","message":{"content":[{"type":"te`,
		"a line of 3 MB":           `{"type":"user","uuid":"long","parentUuid":"answer-3","message":{"content":"` + long + `"}}` + "\n",
		"no line break at the end": `{"type":"system","uuid":"last","parentUuid":"answer-3"}`,
		"twenty thousand lines":    many.String(),
	} {
		t.Run(name, func(t *testing.T) {
			d, _, _ := savedClaudeSession(t, savedClaude+more)
			ref, err := d.ForkBefore(t.Context(), source, "ask-3")
			if err != nil || !strings.Contains(ref.ID, "answer-1") {
				t.Fatalf("going back gave %q, %v", ref.ID, err)
			}
		})
	}
}

func TestClaudeSavedFileThatCannotBeRead(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	d, _, path := savedClaudeSession(t, savedClaude)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	source := chattransport.SessionRef{ID: "source"}
	_, whole := d.Fork(t.Context(), source)
	_, back := d.ForkBefore(t.Context(), source, "ask-2")
	for _, err := range []error{whole, back} {
		if !errors.Is(err, chattransport.ErrRefused) || !strings.Contains(err.Error(), "cannot be read") {
			t.Errorf("an unreadable file: %v", err)
		}
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ForkBefore(t.Context(), source, "ask-2"); err != nil {
		t.Errorf("readable again: %v", err)
	}
}

// Claude writes its file a moment after it has spoken. A copy made at once waits
// for what was said, for a short time only.
func TestClaudeSavedFileComesLate(t *testing.T) {
	early, late, _ := strings.Cut(savedClaude, `{"type":"user","uuid":"copied-3"`)
	late = `{"type":"user","uuid":"copied-3"` + late
	source := chattransport.SessionRef{ID: "source"}
	// says has Claude answer with answer-3, which its file does not have yet.
	says := func(d *chattransport.ClaudeSession, r *argsRunner) {
		t.Helper()
		if err := d.Send(t.Context(), turn("ask-3"), chattransport.Delivery{}); err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(r.current().in, `{"type":"assistant","uuid":"answer-3","session_id":"source","message":{"content":[{"type":"text","text":"third"}]}}`+"\n")
		r.Finish()
		for observe(t, d).Event.Kind != chattransport.EventResult {
		}
	}

	d, r, path := savedClaudeSession(t, early)
	says(d, r)
	written := make(chan error, 1)
	go func() {
		time.Sleep(200 * time.Millisecond) // Claude's own delay
		written <- os.WriteFile(path, []byte(early+late), 0o600)
	}()
	ref, err := d.ForkBefore(t.Context(), source, "ask-3")
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if err != nil || !strings.Contains(ref.ID, "answer-1") {
		t.Fatalf("the late file was not waited for: %q, %v", ref.ID, err)
	}

	d, r, _ = savedClaudeSession(t, early)
	says(d, r)
	begun := time.Now()
	if _, err := d.ForkBefore(t.Context(), source, "ask-3"); !errors.Is(err, chattransport.ErrRefused) {
		t.Errorf("a message that never came into the file: %v", err)
	}
	if waited := time.Since(begun); waited < time.Second || waited > 30*time.Second {
		t.Errorf("it waited %s", waited)
	}
}
