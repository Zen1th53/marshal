package own

import "testing"

func TestBelow(t *testing.T) {
	bytes, known := below(10, "  1 0 100\n 10 1 200\n 11 10 300\n 12 11 400\n 13 1 500\n 0 0 7\nodd line\n")
	if !known || bytes != 900<<10 {
		t.Errorf("%d, %v", bytes, known)
	}
	if _, known = below(99, "1 0 100\n"); known {
		t.Error("a program that is not there")
	}
}
