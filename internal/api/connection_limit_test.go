package api

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOperatorConnectionLimitIncludesIncompleteHeaders(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ready")
	}))
	listener := &connectionLimitListener{Listener: server.Listener, slots: make(chan struct{}, 2)}
	server.Listener = listener
	server.Start()
	defer server.Close()
	var clients []net.Conn
	defer func() {
		for _, conn := range clients {
			_ = conn.Close()
		}
	}()
	waitSlots := func(want int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for len(listener.slots) != want {
			if time.Now().After(deadline) {
				t.Fatalf("live connections: got %d, want %d", len(listener.slots), want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	for i := 0; i < 2; i++ {
		conn, err := net.DialTimeout("tcp", server.Listener.Addr().String(), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, conn)
		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: local\r\n"); err != nil {
			t.Fatal(err)
		}
	}
	waitSlots(2)
	excess, err := net.DialTimeout("tcp", server.Listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer excess.Close()
	_ = excess.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := excess.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("excess connection was not closed: %v", err)
	}
	_ = clients[0].Close()
	waitSlots(1)
	client := server.Client()
	client.Timeout = 3 * time.Second
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("released capacity unavailable: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "ready" {
		t.Fatalf("admitted request: %q %v", body, err)
	}
}

func TestLimitedConnectionCloseReleasesOnce(t *testing.T) {
	local, remote := net.Pipe()
	defer remote.Close()
	slots := make(chan struct{}, 1)
	slots <- struct{}{}
	conn := &limitedConnection{Conn: local, release: func() { <-slots }}
	_ = conn.Close()
	if len(slots) != 0 {
		t.Fatal("connection close retained capacity")
	}
	// A duplicate close must not consume another connection's reservation.
	slots <- struct{}{}
	_ = conn.Close()
	if len(slots) != 1 {
		t.Fatal("duplicate close released another connection's capacity")
	}
}
