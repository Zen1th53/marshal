//go:build external && unix

package project

import (
	"context"
	"io"
	"os"
	"testing"
	"time"
)

const roleVariable = "MARSHAL_TEST_BACKGROUND"

// The Marshal in the background, as the test below starts it.
func TestBackgroundRole(t *testing.T) {
	dir := os.Getenv(roleVariable)
	if dir == "" {
		t.Skip("this is the part of another test")
	}
	h := New()
	h.KeepIn(dir)
	door, err := h.OpenDoor("9")
	if err != nil {
		t.Fatal(err)
	}
	defer door.Close()
	if err := door.Claim(t.Context(), "."); err != nil {
		t.Fatal(err)
	}
	p, err := h.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Enter()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Leave()
	if err := door.Tell(in); err != nil {
		t.Fatal(err)
	}
	go func() {
		for g := range door.Guests() {
			_, _ = g.Out.WriteString("drawn")
			g.Leave()
		}
	}()
	_ = door.idle(t.Context(), time.Second, 50*time.Millisecond, func() bool { return false })
}

// Starts a program of its own, which is this test program again.
func TestStartBackground(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(roleVariable, dir)
	p := openIn(t, dir, t.TempDir())
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second)
	defer stop()
	keys, _, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	screen, screenIn, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := p.ShowBackground(ctx, keys, screenIn, "-test.run=^TestBackgroundRole$"); err != nil {
		t.Fatal(err)
	}
	screenIn.Close()
	if shown, _ := io.ReadAll(screen); string(shown) != "drawn" {
		t.Errorf("%q", shown)
	}
	for range 100 {
		if _, there, _ := p.Background(); !there {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("it did not end by itself")
}
