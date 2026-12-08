package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

func TestAdoptMovedProjectSaysOnceWhenSlow(t *testing.T) {
	old := adoptSlowAfter
	adoptSlowAfter = 20 * time.Millisecond
	defer func() { adoptSlowAfter = old }()
	var out bytes.Buffer
	c := &command{stderr: &out}
	err := c.adoptMovedProject(context.Background(), "/x", func(context.Context, string) error {
		time.Sleep(120 * time.Millisecond)
		return nil
	})
	if err != nil || strings.Count(out.String(), "still working") != 1 {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
	out.Reset()
	if err := c.adoptMovedProject(context.Background(), "/x", func(context.Context, string) error { return nil }); err != nil || out.Len() != 0 {
		t.Fatalf("a quick adoption printed %q (%v)", out.String(), err)
	}
}

func TestAdoptMovedProjectNamesTheOpenWindow(t *testing.T) {
	c := &command{stderr: &bytes.Buffer{}}
	err := c.adoptMovedProject(context.Background(), "/x", func(context.Context, string) error { return app.ErrRuntimeOwned })
	if err == nil || !strings.Contains(err.Error(), "old location") {
		t.Fatalf("err = %v", err)
	}
}
