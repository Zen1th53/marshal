package screen

import (
	"strings"
	"testing"
	"time"
)

// While a text is written out, every row is a part of the row that it is to become: no mark
// is seen before its end has come, and no word changes its row or its look.
func TestWrittenOutRowsAreTheFinalOnes(t *testing.T) {
	blocks := []string{
		"Here is **what I found** in [the price list](file:///home/garden/price/price.go#L12), with a long line that is broken into rows:\n\n- one item with `code in it` and [a page](https://example.org/a/long/address)\n- another item\n",
		"\n```go\nfunc Total(all []int) int {\n\treturn 0 // nothing yet, and a long remark behind it that needs another row\n}\n```\n\n| Name | Price |\n|---|---:|\n| **Rose** | 12 |\n| Tulip 🌷 | 3 |\n\n## The end\n\nDone: *all* of it.",
	}
	s := &Screen{}
	at := time.Date(2026, 1, 5, 14, 2, 0, 0, time.UTC)
	e := Entry{Key: 1, Kind: Reply, At: "14:02"}
	show := func(arrives bool) []line {
		return s.conversation(View{Cols: 64, Rows: 40, Entries: []Entry{e}, Now: at, Arrives: arrives})
	}
	for _, block := range blocks {
		e.Text += block
		e.Rev++
		whole := (&Screen{}).conversation(View{Cols: 64, Rows: 40, Entries: []Entry{e}})
		steps, before := 0, -1
		for range 30 {
			part := show(true)
			part = part[:len(part)-1] // the free line at the end
			letters := 0
			for y, l := range part {
				letters += l.letters()
				if !strings.HasPrefix(whole[y].text(), l.text()) {
					t.Fatalf("row %d is %q and becomes %q", y, l.text(), whole[y].text())
				}
				for i, p := range l {
					if w := whole[y][i]; p.style != w.style || p.click != w.click {
						t.Fatalf("%q looks different from %q", p.text, w.text)
					}
				}
				if y < len(part)-1 && l.text() != whole[y].text() {
					t.Fatalf("row %d is not whole, but another one stands below it", y)
				}
			}
			if letters < before {
				t.Fatalf("%d letters after %d", letters, before)
			}
			if letters > before {
				steps++
			}
			before, at = letters, at.Add(16*time.Millisecond)
		}
		if steps < 10 || s.hides || len(show(true)) != len(whole) {
			t.Errorf("%d steps; still hidden: %v", steps, s.hides)
		}
	}
}
