package mcp

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStdioStopsWritingWhenClientStopsReading(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	srv := NewScopedServer(nil, "marshal", "")
	input := strings.NewReader(strings.Repeat(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n", 1024))
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- srv.ServeStdio(ctx, input, writer) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked MCP stdout ended with %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("MCP stdout ignored its deadline")
	}
	// No further messages may be served after a partial frame.
	writer.Close()
	var got bytes.Buffer
	if _, err := got.ReadFrom(reader); err != nil || got.Len() == 0 {
		t.Fatalf("no MCP frames were written before backpressure: %v", err)
	}
}
