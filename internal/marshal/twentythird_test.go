package marshal

import "testing"

// A file of the user that got in the way after the page was drawn is neither committed nor put
// aside by a click under the older list.
func TestOnlyFilesThatThePageShowedAreSettled(t *testing.T) {
	w := beginInTheWay(t, "mine\n2\n3\n4\n5\n6\n7\n")
	defer w.r.close()
	w.offers(true)
	needs := w.r.workOfWeb()
	for _, aside := range []bool{false, true} {
		if said, err := needs.Settle(t.Context(), w.run, []string{"other.txt"}, aside); said != "" || err != nil {
			t.Fatalf("it says %q %v", said, err)
		}
		if w.file("list.txt") != "mine\n2\n3\n4\n5\n6\n7\n" || w.file("other.txt") != "also mine\n" {
			t.Fatalf("the folder has %q and %q", w.file("list.txt"), w.file("other.txt"))
		}
		w.o.run("diff", "--cached", "--quiet")         // nothing is staged
		w.o.run("diff", "--quiet", "main", "worked~1") // nothing is committed
	}
	if said, err := needs.Settle(t.Context(), w.run, []string{"list.txt"}, false); said == "" || err != nil {
		t.Fatalf("not settled with the list of now: %q %v", said, err)
	}
}
