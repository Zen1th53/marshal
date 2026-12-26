package queue

import "testing"

func TestLine(t *testing.T) {
	var l Line[string]
	for _, m := range []string{"a", "b", "c"} {
		l.Add("", m)
	}
	l.Add("other", "x")
	l.Name("one")
	l.Earlier(l.Of("one")[2].ID)
	l.Earlier(l.Of("other")[0].ID) // nothing of its own is before it
	l.Set(l.Of("one")[0].ID, "A")
	if _, ok := l.Take(l.Of("one")[2].ID); !ok {
		t.Fatal("not there")
	}
	got := ""
	for _, i := range l.Of("one") {
		got += i.Message
	}
	if got != "Ac" || l.Len() != 3 {
		t.Fatalf("%q waits, %d in all", got, l.Len())
	}
	if _, ok := l.Take("here-9"); ok {
		t.Fatal("took what is not there")
	}
}
