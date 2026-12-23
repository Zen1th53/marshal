package app

import (
	"strings"
	"testing"
	"time"
)

// A worker whose CLI says that its sign-in is refused and then falls silent is
// noticed once, while it still runs. Its reply never counts.
func TestWorkerThatWaitsForASignInIsNoticed(t *testing.T) {
	at := time.Now()
	watch := func() *signInWatch {
		return &signInWatch{refused: func(_, text string) bool { return strings.Contains(text, "not logged in") }}
	}
	w := watch()
	w.output("stderr", []byte("not logged in"), at)
	if w.waits("claude", at.Add(signInQuiet/2)) {
		t.Fatal("noticed while the CLI may still try again")
	}
	if !w.waits("claude", at.Add(signInQuiet)) || w.waits("claude", at.Add(2*signInQuiet)) {
		t.Fatal("not noticed exactly once")
	}
	w = watch()
	w.output("stdout", []byte("not logged in"), at)
	if w.waits("claude", at.Add(signInQuiet)) {
		t.Fatal("the worker's own words were taken for the CLI's")
	}
	w = watch()
	w.output("stderr", []byte("not logged in"), at)
	w.output("stdout", []byte("working"), at.Add(time.Second))
	if w.waits("claude", at.Add(time.Hour)) {
		t.Fatal("a worker that went on was taken for one that waits")
	}
	// Antigravity can ask before its first record; after it, all is its reply.
	for _, first := range []string{"", `{"event":"init"}` + "\n"} {
		w = watch()
		w.records = true
		if first != "" {
			w.output("stdout", []byte(first), at)
		}
		w.output("stdout", []byte("not logged in"), at)
		if got := w.waits("agy", at.Add(signInQuiet)); got != (first == "") {
			t.Fatalf("after %q: waits = %v", first, got)
		}
	}
	if (*signInWatch)(nil).waits("claude", at) {
		t.Fatal("a worker without a watch waits")
	}
}
