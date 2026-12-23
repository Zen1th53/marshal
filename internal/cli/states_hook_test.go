package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// The hook runs at any moment, also while the running Marshal puts a new file
// in the place of the old one. It always gives one whole line, never an older
// one than before.
func TestStatesHookWhileTheFileIsReplaced(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(statepath.Path(root), 0o700); err != nil {
		t.Fatal(err)
	}
	line := func(i int) string {
		return fmt.Sprintf("Task states now: change %d%s.", i, strings.Repeat(" x", i%200))
	}
	since := time.Now().Add(-time.Second).UnixMilli()
	if err := app.WriteTaskStatesCache(root, "run", line(0)); err != nil {
		t.Fatal(err)
	}
	const changes = 400
	written := make(chan error, 1)
	go func() {
		var err error
		for i := 1; i <= changes && err == nil; i++ {
			err = app.WriteTaskStatesCache(root, "run", line(i))
		}
		written <- err
	}()
	args := []string{"mcp", "states-hook", "--project", root, "--owner-pid", strconv.Itoa(os.Getpid()), "--not-before", strconv.FormatInt(since, 10)}
	last, reads := 0, 0
	read := func() {
		t.Helper()
		var reply struct {
			Hook struct {
				Event   string `json:"hookEventName"`
				Context string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		out := statesHookOutput(args)
		if err := json.Unmarshal([]byte(out), &reply); err != nil || reply.Hook.Event != "UserPromptSubmit" {
			t.Fatalf("after change %d the hook gave %q: %v", last, out, err)
		}
		var now int
		if _, err := fmt.Sscanf(reply.Hook.Context, "Task states now: change %d", &now); err != nil || reply.Hook.Context != line(now) || now < last {
			t.Fatalf("after change %d the hook gave %q: %v", last, reply.Hook.Context, err)
		}
		last = now
		reads++
	}
	for writing := true; writing; {
		select {
		case err := <-written:
			if err != nil {
				t.Fatal(err)
			}
			writing = false
		default:
			read()
		}
	}
	read()
	if last != changes || reads < 10 {
		t.Fatalf("%d reads ended at change %d of %d", reads, last, changes)
	}
}
