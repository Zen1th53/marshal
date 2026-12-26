package pages

import (
	"fmt"
	"strings"
	"testing"
)

// Page after page brings every entry once, also when new ones come to the front meanwhile
// and when some are very long.
func TestEveryEntryOnce(t *testing.T) {
	var all []Entry
	for i := range 23 {
		all = append(all, Entry{fmt.Sprint("k", i), fmt.Sprintf("<%d>%s", i, strings.Repeat("x", i%4*Most/3))})
	}
	seen, last := "", ""
	for page := 0; ; page++ {
		text, next, left, found := After(all, last, 5)
		if !found || text == "" || strings.Count(text, "<") > 5 || strings.Count(text, "<") > 1 && len(text) > Most {
			t.Fatalf("page %d: %d bytes, found %v", page, len(text), found)
		}
		seen += text
		if last = next; next == "" {
			if left != 0 {
				t.Errorf("%d are left", left)
			}
			break
		}
		all = append([]Entry{{fmt.Sprint("new", page), "<new>"}}, all...)
	}
	for i := range 23 {
		if strings.Count(seen, fmt.Sprintf("<%d>", i)) != 1 {
			t.Errorf("entry %d is not there once", i)
		}
	}
	if strings.Contains(seen, "new") {
		t.Error("a new one came between the old ones")
	}
	if _, _, _, found := After(all, "gone", 5); found {
		t.Error("a page after nothing")
	}
}
