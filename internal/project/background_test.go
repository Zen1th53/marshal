//go:build unix

package project

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/project/background"
)

// Everything runs in this one program: the Marshal in the background, and the
// terminals, which are pipes. Only the start of a program of its own is left out.
func TestBackground(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	h := New()
	h.KeepIn(dir)
	door, err := h.OpenDoor("1.2")
	must(err)
	must(door.Claim(ctx, folder))
	must(door.Claim(ctx, folder)) // the same again

	user := openIn(t, dir, folder)
	if _, there, err := user.Background(); there || err != nil {
		t.Errorf("found before it was told: %v", err)
	}
	served, err := h.Open(folder)
	must(err)
	in, err := served.Enter()
	must(err)
	must(in.TellWeb("http://127.0.0.1:1/"))
	must(door.Tell(in))
	b, there, err := user.Background()
	if !there || err != nil || b.Version != "1.2" || b.Web != "http://127.0.0.1:1/" || b.Started.IsZero() {
		t.Fatalf("%+v, %v, %v", b, there, err)
	}
	if all, err := user.Running(); err != nil || len(all) != 1 || !all[0].Background || all[0].Version != "1.2" {
		t.Errorf("%+v, %v", all, err)
	}
	// A second one has nothing to do.
	second, err := h.OpenDoor("1.2")
	must(err)
	if err := second.Claim(ctx, folder); !errors.Is(err, ErrInBackground) {
		t.Errorf("two for one folder: %v", err)
	}
	second.Close()

	// Two terminals at once. The window answers what is typed.
	t.Setenv("TERM", "xterm-test")
	type terminal struct {
		keys, screen *os.File
		over         chan error
		back         context.CancelFunc
	}
	open := func() terminal {
		keysOut, keys, err := os.Pipe()
		must(err)
		screen, screenIn, err := os.Pipe()
		must(err)
		mine, back := context.WithCancel(ctx)
		one := terminal{keys, screen, make(chan error, 1), back}
		go func() {
			err := user.ShowBackground(mine, keysOut, screenIn)
			keysOut.Close()
			screenIn.Close()
			one.over <- err
		}()
		return one
	}
	first := open()
	guest := <-door.Guests()
	other := open()
	otherGuest := <-door.Guests()
	if guest.Env("TERM") != "xterm-test" || guest.Env("HOME") != "" {
		t.Errorf("env: %q", guest.Env("TERM"))
	}
	_, err = first.keys.WriteString("hello")
	must(err)
	part := make([]byte, 5)
	_, err = io.ReadFull(guest.In, part)
	must(err)
	_, err = guest.Out.WriteString("seen " + string(part))
	must(err)

	// The user leaves the window: the terminal is free, and the other one stays.
	guest.Leave()
	guest.Leave()
	must(<-first.over)
	if shown, err := io.ReadAll(first.screen); err != nil || string(shown) != "seen hello" {
		t.Errorf("%q, %v", shown, err)
	}
	select {
	case <-otherGuest.Gone():
		t.Error("the other terminal left too")
	default:
	}
	// The other terminal is closed: its window hears of it.
	other.back()
	<-otherGuest.Gone()
	otherGuest.Leave()
	must(<-other.over)

	// Another folder is opened: the door stays, and the folder before is free.
	next := t.TempDir()
	must(door.Claim(ctx, next))
	in.Leave()
	served, err = h.Open(next)
	must(err)
	in, err = served.Enter()
	must(err)
	must(door.Tell(in))
	if _, there, err := user.Background(); there || err != nil {
		t.Errorf("still found in the folder before: %v", err)
	}
	third, err := h.OpenDoor("")
	must(err)
	must(third.Claim(ctx, folder))
	third.Close()

	// It ends only when nobody needs it.
	user = openIn(t, dir, next)
	last := open()
	guest = <-door.Guests()
	busy, idle := make(chan bool), make(chan error, 1)
	go func() {
		idle <- door.idle(ctx, 60*time.Millisecond, 5*time.Millisecond, func() bool {
			select {
			case b := <-busy:
				return b
			default:
				return false
			}
		})
	}()
	select {
	case <-idle:
		t.Fatal("it ended under a terminal")
	case <-time.After(150 * time.Millisecond):
	}
	guest.Leave()
	must(<-last.over)
	select { // it is asked, unless its time is over already
	case busy <- true:
		must(<-idle)
	case err := <-idle:
		must(err)
	}
	if _, there, err := user.Background(); there || err != nil {
		t.Errorf("found after its end: %v", err)
	}
	door.Close()
	in.Leave()
}

// One that ends at once instead of coming to life is started once, not again and again.
func TestBackgroundThatDoesNotStart(t *testing.T) {
	p := openIn(t, t.TempDir(), t.TempDir())
	ended := make(chan struct{})
	close(ended)
	ctx, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	tried := 0
	_, err := p.startBackground(ctx, func() (*background.Begun, error) {
		tried++
		return &background.Begun{Ended: ended}, nil
	})
	if tried != 1 || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%d, %v", tried, err)
	}
}

// One start is enough, and what is found is the one that was started.
func TestStartedOnce(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	p := openIn(t, dir, folder)
	started := 0
	begin := func() (*background.Begun, error) {
		started++
		go func() { // as the program in the background does
			h := New()
			h.KeepIn(dir)
			door, err := h.OpenDoor("3")
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(door.Close)
			if err := door.Claim(t.Context(), folder); err != nil {
				t.Error(err)
				return
			}
			served, err := h.Open(folder)
			if err != nil {
				t.Error(err)
				return
			}
			in, err := served.Enter()
			if err != nil {
				t.Error(err)
				return
			}
			t.Cleanup(in.Leave)
			if err := door.Tell(in); err != nil {
				t.Error(err)
			}
		}()
		return &background.Begun{Ended: make(chan struct{})}, nil
	}
	for range 2 {
		if b, err := p.startBackground(t.Context(), begin); err != nil || b.Version != "3" || b.door == "" {
			t.Errorf("%+v, %v", b, err)
		}
	}
	if started != 1 {
		t.Errorf("started %d times", started)
	}
}
