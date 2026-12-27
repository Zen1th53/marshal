package wire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
)

type cutWriter struct {
	bytes.Buffer
	at int
}

func (w *cutWriter) Close() error { return nil }
func (w *cutWriter) Write(p []byte) (int, error) {
	n, _ := w.Buffer.Write(p[:min(w.at, len(p))])
	if n < len(p) && w.at%2 == 0 {
		return n, io.ErrClosedPipe
	}
	return n, nil
}

func TestInterruptedFrame(t *testing.T) {
	const line = "{\"jsonrpc\":\"2.0\",\"method\":\"session/cancel\"}\n"
	for i := 0; i < len(line); i++ {
		w := &cutWriter{at: i}
		c := New(w, func() {})
		if err := c.Notify(t.Context(), "session/cancel", nil, nil); err == nil {
			t.Fatalf("cut %d passed", i)
		}
		if !errors.Is(c.Notify(t.Context(), "next", nil, nil), ErrNotSent) || w.String() != line[:i] {
			t.Fatal(i, w.String())
		}
	}
}

func TestLateReply(t *testing.T) {
	r, w := io.Pipe()
	c := New(w, func() {})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Call(ctx, "quota/status", nil); done <- err }()
	if _, err := r.Read(make([]byte, 1024)); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if len(c.calls) != 0 {
		t.Error("abandoned call retained")
	}
	c = New(&cutWriter{at: 1024}, func() {})
	c.last = 1
	var result string
	if err := c.Start(t.Context(), "next", nil, func(raw json.RawMessage, err error) { result = string(raw) }); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`{"id":1,"result":"old"}`, `{"id":2,"result":"new"}`, `{"id":2,"result":"again"}`} {
		if err := c.receive([]byte(line), nil); err != nil {
			t.Fatal(err)
		}
	}
	if result != `"new"` {
		t.Fatal(result)
	}
}

func TestBadFrame(t *testing.T) {
	if testing.Short() {
		t.Skip("frame limit")
	}
	for _, data := range [][]byte{[]byte("log\n{\"jsonrpc\":\"2.0\",\n"), bytes.Repeat([]byte("x"), maxFrame)} {
		c := New(&cutWriter{at: 1024}, func() {})
		if err := c.Read(bytes.NewReader(data), nil); err == nil || c.Answer(json.RawMessage("1"), true, nil) {
			t.Fatal("damaged connection stayed open")
		}
	}
}

func TestRetiredBeforeWrite(t *testing.T) {
	w := &cutWriter{at: 1024}
	c := New(w, func() {})
	_, err := c.CallWhile(t.Context(), "_session/steering", nil, func() bool { return false }, nil)
	if !errors.Is(err, ErrNotSent) || w.Len() != 0 || len(c.calls) != 0 {
		t.Fatal(err, w.String())
	}
}
