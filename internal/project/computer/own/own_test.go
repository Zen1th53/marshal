package own

import "testing"

func TestBelow(t *testing.T) {
	m, known := below(10, "  1 0 100\n 10 1 200\n 11 10 300\n 12 11 400\n 13 1 500\n 0 0 7\nodd line\n")
	if !known || m != (Memory{Bytes: 900 << 10, Programs: 3}) {
		t.Errorf("%+v, %v", m, known)
	}
	if _, known = below(99, "1 0 100\n"); known {
		t.Error("a program that is not there")
	}
}
