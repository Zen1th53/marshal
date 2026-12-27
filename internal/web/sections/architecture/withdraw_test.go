package architecture

import "testing"

func TestWithdrawQuestion(t *testing.T) {
	d := &drawing{state: "running"}
	p := &Page{drawing: d}
	d.take(Event{Kind: Asked, Question: Question{ID: "open"}}, "card")
	withdraw := func(id string) {
		d.take(Event{Kind: Asked, Question: Question{ID: id, Withdrawn: true}}, "")
	}
	withdraw("older")
	if d.question == nil || d.question.ID != "open" {
		t.Fatal("lost current question")
	}
	withdraw("open")
	if d.question != nil {
		t.Fatal("question still visible")
	}
	if got := p.answer("card", "yes").(map[string]any); got["status"] != "refused" || got["text"] != "This question is no longer open." {
		t.Fatal(got)
	}
}
