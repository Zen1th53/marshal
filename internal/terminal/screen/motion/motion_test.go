package motion

import "testing"

// The light passes over every cell of a word of any width, and leaves none out.
func TestLit(t *testing.T) {
	for _, width := range []int{0, 1, 7, 40} {
		seen := map[int]bool{}
		for beat := range pass {
			from, to := Lit(beat, width)
			if from < 0 || to > width || from > to {
				t.Fatalf("width %d, beat %d: %d to %d", width, beat, from, to)
			}
			for i := from; i < to; i++ {
				seen[i] = true
			}
		}
		if len(seen) != width {
			t.Fatalf("width %d: only %d cells were lit", width, len(seen))
		}
	}
}
