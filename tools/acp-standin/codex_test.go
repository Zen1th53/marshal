package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

// The same as TestNothingSurvives for a conversation with Codex, and also for a
// session that is refused because the owner is not the one who approves.
func TestNothingOfCodexSurvives(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the end of a process is read from /proc")
	}
	for name, mode := range map[string]string{"tidy-child": acp.CodexWorkspaceWrite, "stubborn-child": acp.CodexWorkspaceWrite, "stubborn": acp.CodexReadOnly, "refused": "agent"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			k := testKit(t, func(k *kit) {
				k.Adapters["codex"].Versions["2.17.0"] = strings.Replace(name, "refused", "stubborn", 1)
			})
			d, err := acp.NewCodex(acp.CodexOptions{Mode: acp.CodexReadOnly}, chattransport.DriverOptions{})
			if name != "refused" {
				d, err = acp.NewCodex(acp.CodexOptions{Mode: mode}, chattransport.DriverOptions{})
			}
			if err != nil {
				t.Fatal(err)
			}
			err = d.Start(t.Context(), chattransport.Session{Binary: filepath.Join(k.dir, "bin", "node"), Args: []string{k.mustInstall(t, "codex", "2.17.0")},
				Dir: t.TempDir(), Env: append(os.Environ(), "INITIAL_AGENT_MODE="+mode)})
			if (err != nil) != (name == "refused") {
				t.Fatal(err)
			}
			if len(k.journal(t, "child")) != 1 {
				t.Error("there was no program below the adapter")
			}
			if err == nil {
				if err := d.Send(t.Context(), chattransport.Turn{ID: "1", Text: "work"}, chattransport.Delivery{}); err != nil {
					t.Fatal(err)
				}
				if err := d.Close(); err != nil {
					t.Error(err)
				}
			}
			for end := time.Now().Add(patience); len(running(k.dir)) > 0; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("still running: %q", running(k.dir))
				}
			}
			if err != nil {
				_ = d.Close()
			}
		})
	}
}
