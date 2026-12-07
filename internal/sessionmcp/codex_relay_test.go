//go:build darwin

package sessionmcp

import (
	"bufio"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func dialCodexRelay(t *testing.T, path string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestCodexRelayStartsWhilePreviousClientIsStillConnected(t *testing.T) {
	path, closeRelay, err := StartCodexRelay("/bin/cat", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeRelay)
	const request = `{"jsonrpc":"2.0","id":1,"method":"initialize"}` + "\n"
	for range 2 {
		conn := dialCodexRelay(t, path)
		if _, err := io.WriteString(conn, request); err != nil {
			t.Fatal(err)
		}
		if got, err := bufio.NewReader(conn).ReadString('\n'); err != nil || got != request {
			t.Fatalf("second MCP client must make progress with the first still connected: got %q, %v", got, err)
		}
	}
}

func TestCodexRelayReportsServerExitBeforeClientClosesStdin(t *testing.T) {
	path, closeRelay, err := StartCodexRelay("/bin/sh", []string{"-c", "read line; exit 7"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeRelay)
	conn := dialCodexRelay(t, path)
	if _, err := io.WriteString(conn, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`+"\n"); err != nil {
		t.Fatal(err)
	}
	if n, err := conn.Read(make([]byte, 1)); n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("server exit should close the transport while client stdin stays open: n=%d err=%v", n, err)
	}
}
