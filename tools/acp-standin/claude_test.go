package main

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/chattransport/acp"
)

// Marshal's driver for Claude Code leaves no process behind, also when it closes
// in the middle of a turn and the programs do not want to end.
func TestNothingOfClaudeSurvives(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the end of a process is read from /proc")
	}
	t.Setenv("XDG_CACHE_HOME", t.TempDir()) // for the record of Claude's limits
	for _, name := range []string{"tidy-child", "stubborn-child", "stubborn"} {
		t.Run(name, func(t *testing.T) {
			k := testKit(t, func(k *kit) { k.Adapters["claude"].Versions["0.119.2"] = name })
			s, err := acp.NewClaude(acp.ClaudeOptions{Model: "opus"}, chattransport.DriverOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			ctx, cancel := context.WithTimeout(t.Context(), patience)
			defer cancel()
			if err := s.Start(ctx, chattransport.Session{Binary: filepath.Join(k.dir, "bin", "node"), Args: []string{k.mustInstall(t, "claude", "0.119.2")}, Dir: t.TempDir()}); err != nil {
				t.Fatal(err)
			}
			if err := s.Send(ctx, chattransport.Turn{ID: "1", Text: "work"}, chattransport.Delivery{}); err != nil {
				t.Fatal(err)
			}
			if len(running(k.dir)) < 1 {
				t.Fatal("nothing runs")
			}
			if err := s.Close(); err != nil {
				t.Error(err)
			}
			for end := time.Now().Add(patience); len(running(k.dir)) > 0; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(end) {
					t.Fatalf("still running: %q", running(k.dir))
				}
			}
		})
	}
}
