package conversation

import (
	"os"
	"testing"
)

func TestParallelQuestions(t *testing.T) {
	c := New(Needs{Answer: func(_, id, choice string) error {
		if id != "one" || choice != "yes" {
			t.Error("wrong question")
		}
		return nil
	}})
	defer c.Close()
	c.changed = func() {}
	chat, r := c.open, &turn{}
	for _, id := range []string{"one", "two", "three", "two"} {
		c.take(chat, r, Event{Kind: Asked, Question: Question{ID: id, Text: "Proceed?", Choices: []Choice{{ID: "yes", Label: "Yes"}}}})
	}
	if chat.asked.ID != "one" {
		t.Fatal("first question hidden")
	}
	c.take(chat, r, Event{Kind: Answered, Question: Question{ID: "three", Answer: "yes"}})
	if why := c.answer(chat.asked.card, "ask:0", ""); why != "" || chat.asked == nil || chat.asked.ID != "two" {
		t.Fatal("second question hidden", why)
	}
	c.take(chat, r, Event{Kind: Answered, Question: Question{ID: "two", Withdrawn: true}})
	if chat.asked != nil {
		t.Fatal("retired question still open")
	}
	c.take(chat, r, Event{Kind: Answered, Question: Question{ID: "one"}})
	if chat.asked == nil || chat.asked.ID != "one" {
		t.Fatal("retry missing")
	}
}

func TestProjectChangeWakesThePage(t *testing.T) {
	c := New(Needs{Project: func() (Project, error) { return Project{Branch: "next"}, nil }})
	defer c.Close()
	calls := 0
	c.changed = func() { calls++ }
	c.askProject()
	c.askProject()
	if calls != 1 || c.project.Branch != "next" {
		t.Fatal("expected one redraw", calls)
	}
}

func TestWaitingFileSurvivesClose(t *testing.T) {
	dir := t.TempDir()
	needs := Needs{Uploads: func() (string, []string, error) { return dir, []string{}, nil }}
	c := New(needs)
	id := c.Attach(c.open.page, "request", "", "plan.txt", []byte("plan")).(reply).File
	file := c.attached[id]
	c.Close()
	needs.Uploads = func() (string, []string, error) { return dir, []string{file.Path}, nil }
	reopened := New(needs)
	defer reopened.Close()
	if data, err := os.ReadFile(file.Path); err != nil || string(data) != "plan" {
		t.Fatal("missing upload", err)
	}
}
