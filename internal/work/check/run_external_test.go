//go:build external && unix

package check

import (
	"bytes"
	"context"
	"testing"
	"time"
)

// It starts /bin/sh.
func TestRun(t *testing.T) {
	var out bytes.Buffer
	if code := Run(context.Background(), t.TempDir(), "echo here; exit 3", &out); code != 3 || out.String() != "here\n" {
		t.Errorf("%d %q", code, out.String())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	begun := time.Now()
	if code := Run(ctx, t.TempDir(), "sleep 30 & sleep 30", &out); code != -1 || time.Since(begun) > 4*time.Second {
		t.Errorf("%d after %s", code, time.Since(begun))
	}
}
