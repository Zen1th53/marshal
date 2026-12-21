package workerlog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"strings"
	"testing"
	"time"
)

func next(t *testing.T, v *View) Batch {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	batch, err := v.Next(ctx)
	if err != nil {
		t.Fatalf("Next: %v", err)
	}
	return batch
}

func wantEOF(t *testing.T, v *View) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if batch, err := v.Next(ctx); err != io.EOF {
		t.Fatalf("Next = %+v, %v; want io.EOF", batch, err)
	}
}

func wantNothing(t *testing.T, v *View) {
	t.Helper()
	if batch, ok, done := v.take(); ok || done {
		t.Fatalf("view holds %+v (done %v), want nothing yet", batch, done)
	}
}

func wantBatch(t *testing.T, v *View, skipped int64, lines string) {
	t.Helper()
	if got := next(t, v); got.Skipped != skipped || string(got.Lines) != lines {
		t.Fatalf("batch = skipped %d %q, want skipped %d %q", got.Skipped, got.Lines, skipped, lines)
	}
}

func TestViewDeliversWholeLinesOnly(t *testing.T) {
	var out Viewers
	v := out.Attach(0)
	fmt.Fprint(&out, "first\nsec")
	wantBatch(t, v, 0, "first\n")
	wantNothing(t, v)
	fmt.Fprint(&out, "ond\nlast")
	wantBatch(t, v, 0, "second\n")
	out.Close()
	wantBatch(t, v, 0, "last\n")
	wantEOF(t, v)
	wantEOF(t, v)
}

func TestViewDropsOldestLinesAndCountsThem(t *testing.T) {
	var out Viewers
	v := out.Attach(12)
	fmt.Fprint(&out, "aaa\nbbb\nccc\n") // exactly the limit
	wantBatch(t, v, 0, "aaa\nbbb\nccc\n")
	fmt.Fprint(&out, "aaa\nbbb\nccc\nd") // one byte over it
	wantBatch(t, v, 1, "bbb\nccc\n")
	fmt.Fprint(&out, "\n")
	wantBatch(t, v, 0, "d\n") // the count starts again after each batch
}

func TestViewSkipsALineLongerThanItsBuffer(t *testing.T) {
	for _, pieces := range []int{1, 5, 1000} {
		var out Viewers
		v := out.Attach(10)
		input := "a\nb\n" + strings.Repeat("x", 100) + "\nc\n"
		for len(input) > 0 {
			n := min(pieces, len(input))
			fmt.Fprint(&out, input[:n])
			input = input[n:]
		}
		wantBatch(t, v, 3, "c\n")
	}

	// The skip is reported while the line is still being printed, once.
	var out Viewers
	v := out.Attach(10)
	fmt.Fprint(&out, strings.Repeat("x", 50))
	wantBatch(t, v, 1, "")
	fmt.Fprint(&out, strings.Repeat("x", 50))
	wantNothing(t, v)
	fmt.Fprint(&out, "\nafter\n")
	wantBatch(t, v, 0, "after\n")
	fmt.Fprint(&out, strings.Repeat("x", 50))
	out.Close()
	wantBatch(t, v, 1, "")
	wantEOF(t, v)
}

// Whatever the sizes of writes, lines and buffer, a client gets whole lines in
// order and the skip counts stand exactly where the lines are missing.
func TestViewAccountsForEveryLine(t *testing.T) {
	for seed := range int64(300) {
		random := rand.New(rand.NewSource(seed))
		var out Viewers
		limit := 1 + random.Intn(200)
		v := out.Attach(limit)
		var input []byte
		var lines []string
		for i := range 200 {
			line := fmt.Sprintf("%d:%s\n", i, strings.Repeat("y", random.Intn(40)))
			lines = append(lines, line)
			input = append(input, line...)
		}
		at := 0
		check := func(batch Batch) {
			at += int(batch.Skipped)
			if len(batch.Lines) > limit {
				t.Fatalf("seed %d: batch of %d bytes, limit %d", seed, len(batch.Lines), limit)
			}
			for line := range bytes.Lines(batch.Lines) {
				if at >= len(lines) || string(line) != lines[at] {
					t.Fatalf("seed %d: got %q as line %d", seed, line, at)
				}
				at++
			}
		}
		for len(input) > 0 {
			n := min(1+random.Intn(300), len(input))
			out.Write(input[:n])
			input = input[n:]
			if random.Intn(3) == 0 {
				if batch, ok, _ := v.take(); ok {
					check(batch)
				}
			}
		}
		out.Close()
		for {
			batch, ok, _ := v.take()
			if !ok {
				break
			}
			check(batch)
		}
		if at != len(lines) {
			t.Fatalf("seed %d: %d of %d lines accounted for", seed, at, len(lines))
		}
	}
}

func TestViewMemoryStaysNearItsLimit(t *testing.T) {
	const limit = 1 << 20
	for name, line := range map[string]string{
		"empty lines": "\n",
		"short lines": "abc\n",
		"no newline":  "x",
	} {
		var out Viewers
		v := out.Attach(limit)
		piece := []byte(strings.Repeat(line, 32<<10/len(line)))
		for range 1024 {
			out.Write(piece)
		}
		if got := cap(v.buf); got > 3*limit {
			t.Errorf("%s: buffer grew to %d bytes with a limit of %d", name, got, limit)
		}
	}
}

func TestClientsAtDifferentSpeeds(t *testing.T) {
	const total = 50_000
	var out Viewers
	fast, slow := out.Attach(1<<20), out.Attach(1<<10)
	type count struct{ delivered, skipped int64 }
	read := func(v *View, pause time.Duration) <-chan count {
		done := make(chan count, 1)
		go func() {
			var c count
			for {
				batch, err := v.Next(context.Background())
				if err != nil {
					done <- c
					return
				}
				c.skipped += batch.Skipped
				c.delivered += int64(bytes.Count(batch.Lines, []byte{'\n'}))
				time.Sleep(pause)
			}
		}()
		return done
	}
	fastDone, slowDone := read(fast, 0), read(slow, 20*time.Millisecond)
	for i := range total {
		fmt.Fprintf(&out, "line %d\n", i)
	}
	out.Close()
	f, s := <-fastDone, <-slowDone
	if f.delivered+f.skipped != total || s.delivered+s.skipped != total {
		t.Fatalf("fast %+v and slow %+v do not each add up to %d", f, s, total)
	}
	if s.skipped == 0 || s.delivered >= f.delivered {
		t.Fatalf("fast %+v, slow %+v: the slow client should have skipped lines and the fast one more of them", f, s)
	}
}

func TestAttachAndDetachWhileOutputRuns(t *testing.T) {
	var out Viewers
	fmt.Fprint(&out, "before\nhalf")
	v := out.Attach(0)
	other := out.Attach(0)
	fmt.Fprint(&out, " line\nnext\n")
	wantBatch(t, v, 0, "next\n") // never the end of a line it did not see begin

	waiting := make(chan error, 1)
	go func() {
		_, err := v.Next(context.Background())
		waiting <- err
	}()
	v.Detach()
	if err := <-waiting; err != io.EOF {
		t.Fatalf("Next after Detach = %v, want io.EOF", err)
	}
	fmt.Fprint(&out, "more\n")
	wantEOF(t, v)
	if len(out.views) != 1 {
		t.Fatalf("%d clients still attached, want 1", len(out.views))
	}
	wantBatch(t, other, 0, "next\nmore\n")

	out.Close()
	wantEOF(t, other)
	wantEOF(t, out.Attach(0))
	if n, err := out.Write([]byte("late\n")); n != 5 || err != nil {
		t.Fatalf("Write after Close = %d, %v", n, err)
	}
}

func TestNextStopsWithItsContext(t *testing.T) {
	var out Viewers
	v := out.Attach(0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.Next(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Next = %v, want context.Canceled", err)
	}
}
