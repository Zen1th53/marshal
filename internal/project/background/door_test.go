//go:build unix

package background

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLend(t *testing.T) {
	// A path that is too long for a socket is no hindrance.
	d, err := Open(filepath.Join(t.TempDir(), strings.Repeat("long", 25)), "1")
	if err != nil {
		t.Fatal(err)
	}
	keys, screen, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := Lend(t.Context(), d.Address+"x", keys, screen); !errors.Is(err, ErrNobody) {
		t.Errorf("nobody there: %v", err)
	}
	over := make(chan error, 1)
	come := func() *Guest {
		go func() { over <- Lend(t.Context(), d.Address, keys, screen) }()
		return <-d.Guests()
	}
	// The program ends while it has the terminal.
	g := come()
	g.conn.Close()
	if err := <-over; !errors.Is(err, ErrLost) {
		t.Errorf("lost: %v", err)
	}
	g.Leave()

	// The door closes: whoever is inside stays, and nobody else comes in.
	g = come()
	d.Close()
	d.Close()
	if err := Lend(t.Context(), d.Address, keys, screen); !errors.Is(err, ErrNobody) {
		t.Errorf("closed: %v", err)
	}
	select {
	case <-g.Gone():
		t.Error("the guest was sent away")
	case <-time.After(20 * time.Millisecond):
	}
	g.Leave()
	if err := <-over; err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(d.Address); err == nil {
		t.Error("the socket is still there")
	}
}
