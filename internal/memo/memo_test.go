package memo

import (
	"strings"
	"testing"
)

func TestCacheForgetsTheOldestAndStaysUnderItsSize(t *testing.T) {
	c := New[string](3 * (100 + 128))
	put := func(name string) { c.Put(Of(name), name, 100) }
	has := func(name string) bool { v, ok := c.Get(Of(name)); return ok && v == name }
	put("one")
	put("two")
	put("three")
	if !has("one") { // it is used again, so "two" is now the oldest
		t.Fatal("a value that fits was forgotten")
	}
	put("four")
	if has("two") || !has("one") || !has("three") || !has("four") {
		t.Fatalf("kept one %v, two %v, three %v, four %v", has("one"), has("two"), has("three"), has("four"))
	}
	for i := range 50 {
		put(strings.Repeat("x", i+1))
		if c.size > c.limit || len(c.rows) != c.used.Len() || len(c.rows) > 3 {
			t.Fatalf("%d bytes in %d rows, the limit is %d", c.size, len(c.rows), c.limit)
		}
	}
}

func TestCacheRefusesWhatIsLargerThanItself(t *testing.T) {
	c := New[string](1000)
	c.Put(Of("small"), "small", 10)
	c.Put(Of("large"), "large", 1000)
	if _, ok := c.Get(Of("large")); ok {
		t.Fatal("a value over the limit was kept")
	}
	if _, ok := c.Get(Of("small")); !ok {
		t.Fatal("a value over the limit pushed out another one")
	}
	size := c.size
	c.Put(Of("small"), "other", 10)
	if v, _ := c.Get(Of("small")); v != "small" || c.size != size {
		t.Fatalf("the same key was kept twice: %q, %d bytes", v, c.size)
	}
}

// Parts that read the same when joined are different inputs.
func TestKeyKeepsThePartsApart(t *testing.T) {
	seen := map[Key][]string{}
	for _, parts := range [][]string{{"ab", "c"}, {"a", "bc"}, {"abc"}, {"abc", ""}, {"", "abc"}, {"", ""}, {""}, {}} {
		k := Of(parts...)
		if other, ok := seen[k]; ok {
			t.Errorf("%q and %q have one key", other, parts)
		}
		seen[k] = parts
	}
}
