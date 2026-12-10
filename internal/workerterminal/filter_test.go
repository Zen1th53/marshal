//go:build linux || darwin

package workerterminal

import (
	"bytes"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/Zen1th53/marshal/internal/redaction"
)

func TestFilterWritersDoNotSpliceLines(t *testing.T) {
	t.Setenv("HOME", "/srv/u/alice")
	var sink bytes.Buffer
	var mu sync.Mutex
	out := newFilterWriter(&sink, &mu, redaction.Private)
	errw := newFilterWriter(&sink, &mu, redaction.Private)
	out.Write([]byte("abc"))
	errw.Write([]byte("x@y.org\n"))
	out.Write([]byte("def\n"))
	if got := sink.String(); got != "<email>\nabcdef\n" {
		t.Fatalf("sink = %q", got)
	}
}

func TestFilterWriterMasksJSONLineInChunks(t *testing.T) {
	var sink bytes.Buffer
	fw := newFilterWriter(&sink, &sync.Mutex{}, redaction.Private)
	line := "{\"result\":\"--token=\\\"a\\\\\\\"b\\\"\"}\n"
	fw.Write([]byte(line[:7]))
	fw.Write([]byte(line[7:15]))
	fw.Write([]byte(line[15:]))
	got := sink.String()
	if strings.Contains(got, "b\\\"") || strings.Contains(got, "\\\"b") {
		t.Fatalf("value tail leaked: %q", got)
	}
	var v map[string]string
	if err := json.Unmarshal([]byte(got), &v); err != nil {
		t.Fatalf("not valid JSON: %v: %q", err, got)
	}
}

func TestFilterWriterMasksEmailAndHoldsPartialLine(t *testing.T) {
	var sink bytes.Buffer
	fw := newFilterWriter(&sink, &sync.Mutex{}, redaction.Private)
	fw.Write([]byte("mail bob@example.com\n"))
	if got := sink.String(); got != "mail <email>\n" {
		t.Fatalf("sink = %q", got)
	}
	sink.Reset()
	fw.Write([]byte("--email x@y.org"))
	if sink.Len() != 0 {
		t.Fatalf("partial line written early: %q", sink.String())
	}
	fw.Flush()
	if got := sink.String(); got != "--email [redacted]" {
		t.Fatalf("flushed = %q", got)
	}
}

func TestFilterWriterCutsLongLine(t *testing.T) {
	var sink bytes.Buffer
	fw := newFilterWriter(&sink, &sync.Mutex{}, func(s string) string { return s })
	words := strings.Repeat("word ", 14*1024) // 70 KiB
	fw.Write([]byte(words))
	first := sink.Len()
	if first == 0 || first > maxPendingLine || !strings.HasSuffix(sink.String(), " ") {
		t.Fatalf("first cut = %d bytes", first)
	}
	if len(fw.pending) != len(words)-first {
		t.Fatalf("pending = %d", len(fw.pending))
	}
	fw.Write([]byte("\n"))
	if sink.String() != words+"\n" {
		t.Fatalf("rest not written on newline")
	}
}

func TestFilterWriterWriteSurvivesSinkError(t *testing.T) {
	fw := newFilterWriter(writerFunc(func([]byte) (int, error) { return 0, errors.New("closed") }), &sync.Mutex{}, redaction.Private)
	if n, err := fw.Write([]byte("hello\n")); n != 6 || err != nil {
		t.Fatalf("Write = %d, %v", n, err)
	}
	fw.Flush()
}

func TestAttachOutputFilterMasksRelayBytes(t *testing.T) {
	relay := newRelayHost()
	ctx := WithOutputFilter(WithHost(t.Context(), relay.host), redaction.Private)
	cmd := exec.Command("/bin/sh", "-c", `printf '%s\n' "--token s3cr3t"`)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &bytes.Buffer{}
	closeTerminal, err := Attach(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Run(); err != nil {
		closeTerminal()
		t.Fatal(err)
	}
	relay.waitFor(t, "--token [redacted]")
	closeTerminal()
	if strings.Contains(relay.output(), "s3cr3t") {
		t.Fatalf("relay saw the secret: %q", relay.output())
	}
	if !strings.Contains(stdout.String(), "s3cr3t") {
		t.Fatalf("driver observer must keep raw bytes: %q", stdout.String())
	}
}
