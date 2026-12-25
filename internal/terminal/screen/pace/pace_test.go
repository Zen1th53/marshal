package pace

import (
	"testing"
	"time"
)

type piece struct {
	at      time.Duration
	letters int
}

// play looks every 16 ms and at every piece. It fails when a letter waits too long or goes
// away again, and returns what was shown at each look.
func play(t *testing.T, pieces []piece) []int {
	t.Helper()
	begin := time.Date(2026, 1, 5, 14, 2, 0, 0, time.UTC)
	p, total, before, next := From(0), 0, 0, 0
	came := map[int]time.Duration{} // when so many letters had come
	var all []int
	for at := time.Duration(0); at < 3*time.Second; at += time.Millisecond {
		arrived := false
		for next < len(pieces) && pieces[next].at <= at {
			total += pieces[next].letters
			came[total], arrived = at, true
			next++
		}
		if !arrived && at%(16*time.Millisecond) != 0 {
			continue
		}
		shown := p.Shown(begin.Add(at), total)
		if shown < before || shown > total {
			t.Fatalf("after %v: %d shown of %d, before %d", at, shown, total, before)
		}
		for letters, when := range came {
			if shown < letters && at-when > within+16*time.Millisecond {
				t.Fatalf("after %v: %d shown, %d had come at %v", at, shown, letters, when)
			}
		}
		all, before = append(all, shown), shown
	}
	if before != total {
		t.Fatalf("%d shown of %d", before, total)
	}
	return all
}

func largest(all []int) int {
	most, before := 0, 0
	for _, n := range all {
		most, before = max(most, n-before), n
	}
	return most
}

func TestBlocksAreSpread(t *testing.T) {
	var burst, trickle, even []piece
	for i := range 50 { // as Codex sends after a silence
		burst = append(burst, piece{time.Duration(i/5) * time.Millisecond, 5})
	}
	trickle = append(trickle, piece{0, 200})
	for i := range 100 {
		trickle = append(trickle, piece{time.Duration(10*i+10) * time.Millisecond, 5})
	}
	for i := range 40 { // as Claude Code sends
		even = append(even, piece{time.Duration(60*i) * time.Millisecond, 12 + i%3*10})
	}
	if n := largest(play(t, []piece{{0, 120}, {150 * time.Millisecond, 120}, {300 * time.Millisecond, 120}})); n > 25 {
		t.Errorf("blocks: a step of %d letters", n)
	}
	if n := largest(play(t, burst)); n > small {
		t.Errorf("a burst: a step of %d letters", n)
	}
	if n := largest(play(t, trickle)); n > small {
		t.Errorf("a block and small pieces behind it: a step of %d letters", n)
	}
	p, total := From(0), 0
	for _, one := range even {
		total += one.letters
		if n := p.Shown(time.Unix(0, 0).Add(one.at), total); n != total {
			t.Fatalf("small pieces: %d of %d shown when they came", n, total)
		}
	}
}
