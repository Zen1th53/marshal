package cli

import (
	"errors"
	"strings"
	"testing"
)

func TestBoardStartupNestedSandbox(t *testing.T) {
	for _, msg := range []string{"sandbox-exec: sandbox_apply: Operation not permitted", "start tmux session: Operation not permitted"} {
		cause := errors.New(msg)
		got := boardStartupError(cause, func() bool { return false })
		if !errors.Is(got, cause) || !strings.Contains(got.Error(), "outer sandbox") {
			t.Fatal(got)
		}
	}
	generic := errors.New("Marshal stopped unexpectedly")
	if got := boardStartupError(generic, func() bool { return true }); !errors.Is(got, generic) || !strings.Contains(got.Error(), "outer sandbox") {
		t.Fatal(got)
	}
	if boardStartupError(generic, func() bool { return false }) != generic {
		t.Fatal("ordinary child failure changed")
	}
	cause := errors.New("open project: operation not permitted")
	if boardStartupError(cause, func() bool { return false }) != cause {
		t.Fatal("unrelated error changed")
	}
}
