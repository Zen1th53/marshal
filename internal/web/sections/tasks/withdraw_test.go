package tasks

import "testing"

func TestWithdrawQuestion(t *testing.T) {
	j := &job{id: "job", state: "running"}
	p := New(Needs{}, nil)
	p.jobs = []*job{j}
	j.take(Event{Kind: Asked, Question: Question{ID: "open"}}, "card")
	withdraw := func(id string) {
		j.take(Event{Kind: Asked, Question: Question{ID: id, Withdrawn: true}}, "")
	}
	withdraw("older")
	if j.question == nil || j.question.ID != "open" {
		t.Fatal("lost current question")
	}
	withdraw("open")
	if j.question != nil {
		t.Fatal("question still visible")
	}
	if got := p.answer(request{ID: "job", Question: "card"}).(map[string]any); got["status"] != "refused" || got["text"] != "This question is no longer open." {
		t.Fatal(got)
	}
}
