//go:build unix

package workerlaunch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestReadProviderOutputBoundAndNoninteractiveEnvironment(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	out, err := ReadProvider(ctx, []string{"HOME=" + home, "TERM=screen", "CI=0"}, true, "/bin/sh", "-c",
		`if read -r answer; then exit 9; fi
printf '%s %s %s %s' "$TERM" "$CI" "$NO_COLOR" "$GIT_TERMINAL_PROMPT" >&2`)
	if err != nil || string(out) != "dumb 1 1 0" {
		t.Fatalf("noninteractive output = %q, err = %v", out, err)
	}
	out, err = ReadProvider(ctx, nil, true, "/bin/sh", "-c", `while :; do printf '%1024s' x; done`)
	if !errors.Is(err, ErrProviderOutputLimit) || len(out) != providerOutputLimit || !strings.Contains(string(out), "x") {
		t.Fatalf("output bound: bytes=%d err=%v", len(out), err)
	}
}
