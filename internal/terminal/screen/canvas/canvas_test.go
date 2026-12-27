package canvas

import "testing"

func TestCoveredEmojiLeavesNoClick(t *testing.T) {
	for x := range 2 {
		c := New(2, 1)
		c.Put(0, 0, "👩🏽‍💻", Press, "answer")
		if c.At(x, 0) != "answer" {
			t.Fatal("missing click on visible emoji")
		}
		c.Clear(x, 0, 1, 1, "overlay")
		if c.Painted(None)[0] != "  " || c.At(1-x, 0) != "" || c.At(x, 0) != "overlay" {
			t.Errorf("clearing column %d left a hidden button", x)
		}
	}
}

func TestCleanDirectionMarks(t *testing.T) {
	if got := Clean("\u061cЎзбекча\u200e Привет\u200f\u2066!\u2069"); got != "Ўзбекча Привет!" {
		t.Errorf("unexpected controls in %q", got)
	}
}
