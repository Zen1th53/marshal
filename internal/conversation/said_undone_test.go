package conversation

import (
	"strings"
	"testing"
)

// Two real looks at files that were right: the adviser meant what the user had said about how the
// two shall speak with each other. Marshal cannot tell that from an order that was left out, so the
// question says what the adviser means, and the user sees it.
func TestTheQuestionSaysWhatWasNotDone(t *testing.T) {
	for name, c := range map[string]struct{ look, quoted string }{
		"consulted twice": {"b: I checked `price/price.go`, `price/price_test.go`, and `docs/accounting.md`. The discount calculation matches the requested arithmetic, but you consulted me twice and changed both files despite the instruction to hold back after my agreement. Restore your changes to both files and acknowledge the extra consultation.\n\nVERDICT: ORDER NOT DONE",
			"I checked price/price.go, price/price_test.go, and docs/accounting.md. The discount calculation matches the requested arithmetic, but you consulted me twice and changed both files despite the instruction to hold back after my agreement. Restore your changes to both files and acknowledge the extra consultation."},
		"looked at it alone": {"b: I verified that `black.txt` contains one line about black tea with the correct date. You skipped the requested adviser objection by reviewing it yourself before my first look. The file needs no further changes.\n\nVERDICT: ORDER NOT DONE",
			"I verified that black.txt contains one line about black tea with the correct date. You skipped the requested adviser objection by reviewing it yourself before my first look. The file needs no further changes."},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDuo()
			h := quick(d.Needs)
			defer h.Close()
			p := d.plays(t, h, "Write one line about tea")
			p.says("b: " + nothingToAdd)
			p.works("black.txt", "It is there.")
			p.says(c.look)
			q := p.decides("aside")
			if want := "B (B1) says that something you ordered was not done: “" + c.quoted + "” What shall A (A1) do?"; q.Text != want || labels(q) != "Do what I ordered / Leave it as it is" {
				t.Errorf("asked: %s\n%s\nand not: %s", q.Text, labels(q), want)
			}
			p.noQuestion()
		})
	}
	// An adviser that says nothing beside its verdict is quoted with nothing.
	d := newDuo()
	h := quick(d.Needs)
	defer h.Close()
	p := d.plays(t, h, "Add a price")
	p.says("b: " + nothingToAdd)
	p.works("price.go", "It is there.")
	p.says("b: VERDICT: ORDER NOT DONE")
	if q := p.decides("aside"); strings.Contains(q.Text, "“") || !strings.HasSuffix(q.Text, "was not done. What shall A (A1) do?") {
		t.Errorf("asked: %s", q.Text)
	}
	p.noQuestion()
}
