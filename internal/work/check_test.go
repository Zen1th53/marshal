//go:build external

package work

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The tests run on a worker's result in a copy, with the user's installed parts.
func TestCheck(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	b.scripted(func(folder, _ string, _ <-chan struct{}) string { put(t, folder, "w.txt", "w\n"); return "Done." })
	_, run := b.last(b.Build(ctx, BuildOrder{Task: Task{Title: "W"}}))
	put(t, b.repo, ".gitignore", "node_modules\n")
	b.git("add", "-A")
	b.git("commit", "-q", "-m", "ignore")
	os.Mkdir(filepath.Join(b.repo, "node_modules"), 0o700)
	put(t, b.repo, "node_modules/part.js", "part\n")
	code, output := 1, "1 failed, 2 passed\n"
	b.runTests = func(_ context.Context, folder, command string, out io.Writer) int {
		if command != "test it" || read(folder, "w.txt") != "w\n" || read(folder, "node_modules/part.js") != "part\n" {
			t.Errorf("%s in %s", command, folder)
		}
		io.WriteString(out, output)
		return code
	}
	b.needs.Rules = func() Rules { return Rules{TestCommand: "test it"} }
	last := b.read(b.Check(ctx, CheckOrder{Run: run.ID}))
	if c := b.run(run.ID).Check; last.Kind != Finished || c == nil || c.State != CheckFailed || c.Output != output {
		t.Fatalf("%+v %+v", last, c)
	}
	if read(b.repo, "node_modules/part.js") != "part\n" {
		t.Fatal("the user's installed parts are gone")
	}
	if got := found(b.run(run.ID)); len(got) != 1 || !strings.Contains(got[0], "1 failed") {
		t.Errorf("%q", got)
	}
	b.Accept(ctx, run.ID) // a failed check holds nothing back
	code, output = 0, "3 passed\n"
	b.read(b.Check(ctx, CheckOrder{}))
	if c, err := b.LastCheck(); err != nil || c == nil || c.State != CheckPassed {
		t.Errorf("%+v %v", c, err)
	}
}

// What is found stays in the list also when another command is chosen.
func TestFoundTestCommands(t *testing.T) {
	b := newBench(t)
	if all := b.TestCommands(); len(all) != 0 {
		t.Errorf("%q", all)
	}
	put(t, b.repo, "go.mod", "module x\n")
	put(t, b.repo, "Makefile", "test:\n\ttrue\n")
	b.needs.Rules = func() Rules { return Rules{TestCommand: "my own"} }
	if all := b.TestCommands(); !slices.Equal(all, []string{"go test ./...", "make test"}) || b.CheckCommand() != "my own" {
		t.Errorf("%q %q", all, b.CheckCommand())
	}
}
