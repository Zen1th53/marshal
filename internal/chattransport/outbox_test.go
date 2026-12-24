package chattransport

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOutboxRejectsMalformedOrUnversionedState(t *testing.T) {
	for _, data := range []string{`{`, `null`, `{}`, `{"Version":2}`, `{"Version":1,"Pending":{"Text":"lost ID"}}`} {
		path := filepath.Join(t.TempDir(), "outbox.json")
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenOutbox(path); err == nil {
			t.Fatalf("accepted invalid state: %s", data)
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != data {
			t.Fatal("invalid intent overwritten")
		}
	}
}

// A message of an earlier version is read with its whole file, settled once and
// not lost by a second message.
func TestOutboxOfAnEarlierVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "outbox.json")
	const old = `{"Version":1,"Pending":{"ID":"two","Text":"hello","Owner":true},"Completed":["one"],"Abandoned":[{"ID":"zero","Text":"old"}]}`
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	o, err := OpenOutbox(path)
	if err != nil {
		t.Fatal(err)
	}
	if p := o.Pending(); p == nil || *p != (Turn{ID: "two", Text: "hello", Owner: true}) {
		t.Fatalf("pending %+v", p)
	}
	if err := o.Save(NewTurn("another")); !errors.Is(err, ErrRefused) {
		t.Fatalf("a second message: %v", err)
	}
	if o.Resolve("one") == nil || o.Resolve("two") != nil || o.Pending() != nil {
		t.Fatal("not settled by its own ID alone")
	}
	if err := o.Save(Turn{ID: "one", Text: "hello"}); err != nil || o.Pending() != nil {
		t.Fatalf("a settled message is open again: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != `{"Version":1,"Pending":null,"Completed":["one","two"],"Abandoned":[{"ID":"zero","Text":"old"}]}` {
		t.Fatalf("the file has %s, %v", after, err)
	}
}

func TestOneLineAndSummarize(t *testing.T) {
	if got := OneLine("a\x1b[31m\n\tb", 0); got != "a [31m b" {
		t.Fatalf("OneLine control: %q", got)
	}
	if got := OneLine("abcdef", 4); got != "abc…" {
		t.Fatalf("OneLine bound: %q", got)
	}
	if got := Summarize(json.RawMessage(`{"file_path":"/a/b.go","content":"x"}`), 40); got != "/a/b.go" {
		t.Fatalf("Summarize: %q", got)
	}
}

func TestProviderRejectionIncludesDiagnostics(t *testing.T) {
	r := ExecRunner{}
	p, err := r.Start(t.Context(), "/bin/sh", "", []string{"-c", "printf 'invalid option: provider rejected input' >&2; exit 2"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Wait()
	if err == nil || !strings.Contains(err.Error(), "provider rejected input") {
		t.Fatalf("missing rejection reason: %v", err)
	}
}
