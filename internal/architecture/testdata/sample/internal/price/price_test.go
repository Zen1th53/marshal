package price

import "testing"

func TestTotal(t *testing.T) {
	if got := Total([]int{100}); got != 112 {
		t.Fatal(got)
	}
}
