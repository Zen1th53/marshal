package project

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCopiesChanged(t *testing.T) {
	dir, folder := t.TempDir(), t.TempDir()
	here, there := openIn(t, dir, folder), openIn(t, dir, folder) // as two Marshals
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed := here.copies.Changed(ctx, 5*time.Millisecond)
	signal := func(after string) {
		t.Helper()
		select {
		case _, open := <-changed:
			if !open {
				t.Fatalf("closed after %s", after)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("no signal after %s", after)
		}
	}
	quiet := func(after string) {
		t.Helper()
		select {
		case <-changed:
			t.Fatalf("a signal after %s", after)
		case <-time.After(100 * time.Millisecond):
		}
	}
	quiet("nothing")
	c, err := there.SaveCopy()
	if err != nil {
		t.Fatal(err)
	}
	signal("a copy was saved")
	if all, _, err := here.Copies(); err != nil || len(all) != 1 || all[0].ID != c.ID {
		t.Errorf("%+v, %v", all, err)
	}
	if err := os.WriteFile(filepath.Join(here.copies.Dir, ".new-1"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	quiet("a copy that is not whole yet")
	if err := there.RemoveCopy(c.ID); err != nil {
		t.Fatal(err)
	}
	signal("a copy was removed")
	// What is done here is not waited for, in no window.
	first, second := here.copies.Changed(ctx, time.Hour), here.copies.Changed(ctx, time.Hour)
	at := func(after string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		for _, changed = range []<-chan struct{}{first, second} {
			signal(after)
		}
	}
	c, err = here.SaveCopy()
	at("a copy was saved here", err)
	before, err := here.RestoreCopy(c.ID)
	at("a copy was brought back here", err)
	at("a copy was removed here", here.RemoveCopy(before.ID))
	cancel()
	for range changed { // until it is closed
	}
}
