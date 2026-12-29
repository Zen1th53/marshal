package tasks

import (
	"context"
	"errors"
	"testing"
)

// asks is a job that changes something and asks whether it may, on a page whose presses go
// through press.
func asks(press func(j *job) error) (*Page, *job) {
	j := &job{id: "job", real: "real", state: "running"}
	var p *Page
	p = New(Needs{AnswerJob: func(string, string, string) error { return press(j) }}, nil)
	p.ctx = context.Background()
	p.jobs = []*job{j}
	step(j, "1", "started")
	ask(j, "q")
	return p, j
}

func step(j *job, id, state string) {
	j.take(Event{Kind: ActivityStep, Activity: Activity{ID: id, Title: "Step " + id, State: state}}, "")
}

func ask(j *job, id string) {
	j.take(Event{Kind: Asked, Question: Question{ID: id, Choices: []Choice{{ID: "y", Label: "Yes"}, {ID: "n", Label: "No", No: true}}}}, "card-"+id)
}

func elsewhere(j *job, question, choice string) {
	j.take(Event{Kind: Answered, Question: Question{ID: question}, Answer: choice}, "")
}

// poll is one look at what runs, which shows the job with this question, or with none.
func poll(p *Page, question *Question) {
	p.needs.Jobs = func() []Job { return []Job{{ID: "real", Question: question}} }
	p.jobsNow()
}

func press(p *Page, question, choice string) {
	p.answer(request{ID: "job", Question: "card-" + question, Choice: choice})
}

func ends(t *testing.T, j *job, id, want string) {
	t.Helper()
	step(j, id, "failed")
	for _, s := range j.steps {
		if s.ID == id && s.State != want {
			t.Errorf("step %s is %q, not %q", id, s.State, want)
		}
	}
}

// The look at what runs can see that the question is gone before the answer is told.
func TestAnswerToldAfterTheLook(t *testing.T) {
	p, j := asks(nil)
	poll(p, nil)
	elsewhere(j, "q", "n")
	ends(t, j, "1", "declined")

	p, j = asks(nil)
	poll(p, nil)
	poll(p, &Question{ID: "next"})
	elsewhere(j, "q", "n")
	if j.question == nil || j.question.ID != "next" {
		t.Fatal("lost the question that is open")
	}
	ends(t, j, "1", "declined")
}

// A No from the other window stays when the press here does not get through.
func TestPressThatLostToAnotherWindow(t *testing.T) {
	p, j := asks(func(j *job) error {
		elsewhere(j, "q", "n")
		return errors.New("It is answered.")
	})
	press(p, "q", "y")
	ends(t, j, "1", "declined")

	p, j = asks(func(j *job) error {
		elsewhere(j, "q", "y")
		return errors.New("It is answered.")
	})
	press(p, "q", "n")
	ends(t, j, "1", "failed")
}

// An answer that did not arrive takes back nothing that was refused before it.
func TestAnEarlierNoStays(t *testing.T) {
	p, j := asks(func(*job) error { return nil })
	press(p, "q", "n")
	step(j, "2", "started")
	ask(j, "next")
	elsewhere(j, "next", "y")
	elsewhere(j, "next", "")
	ends(t, j, "1", "declined")

	arrives := true
	p, j = asks(func(*job) error {
		if arrives {
			return nil
		}
		return errors.New("It did not arrive.")
	})
	press(p, "q", "n")
	arrives = false
	step(j, "2", "started")
	ask(j, "next")
	press(p, "next", "n")
	ends(t, j, "1", "declined")
	ends(t, j, "2", "failed")
}

// What the other window could not send takes back nothing of the press that is on its way here.
func TestEmptyAnswerDuringAPress(t *testing.T) {
	p, j := asks(func(j *job) error {
		elsewhere(j, "q", "y")
		elsewhere(j, "q", "")
		return nil
	})
	press(p, "q", "n")
	ends(t, j, "1", "declined")
}

// A No before anything had started is no failure, also when the look came first.
func TestNoBeforeAnyStep(t *testing.T) {
	for _, looked := range []bool{false, true} {
		j := &job{id: "job", real: "real", state: "running"}
		p := New(Needs{}, nil)
		p.ctx = context.Background()
		p.jobs = []*job{j}
		ask(j, "q")
		if looked {
			poll(p, nil)
		}
		elsewhere(j, "q", "n")
		j.take(Event{Kind: Failed, Text: "Nothing was started."}, "")
		if j.state != "left" {
			t.Errorf("looked first %v: %q", looked, j.state)
		}
	}
}

// A question that the engine takes back while the press is on its way was not answered.
func TestPressOnAWithdrawnQuestion(t *testing.T) {
	p, j := asks(func(j *job) error {
		j.take(Event{Kind: Asked, Question: Question{ID: "q", Withdrawn: true}}, "")
		return errors.New("It is no longer asked.")
	})
	press(p, "q", "n")
	ends(t, j, "1", "failed")
}

// The press here is told back after the look had closed the question: it is not taken twice.
func TestOwnAnswerToldBack(t *testing.T) {
	var p *Page
	p, j := asks(func(*job) error {
		poll(p, nil)
		return nil
	})
	press(p, "q", "n")
	step(j, "2", "started")
	elsewhere(j, "q", "n")
	ends(t, j, "2", "failed")
}

// The answer that arrived from here stands, whenever the other window tells that its own did not.
func TestEmptyAnswerAfterAPress(t *testing.T) {
	for name, one := range map[string]struct {
		press, other, want string
		during             bool
	}{
		"told during, failed after": {press: "n", other: "y", during: true, want: "declined"},
		"both after":                {press: "n", other: "y", want: "declined"},
		"yes here":                  {press: "y", other: "n", during: true, want: "failed"},
	} {
		t.Run(name, func(t *testing.T) {
			p, j := asks(func(j *job) error {
				if one.during {
					elsewhere(j, "q", one.other)
				}
				return nil
			})
			press(p, "q", one.press)
			if !one.during {
				elsewhere(j, "q", one.other)
			}
			elsewhere(j, "q", "")
			ends(t, j, "1", one.want)
			if j.settled != "q" {
				t.Error("the question that was answered here is open again")
			}
		})
	}
}

// A Yes from here that arrived is not overruled by a No that was told meanwhile.
func TestYesHereAgainstANoElsewhere(t *testing.T) {
	p, j := asks(func(j *job) error {
		elsewhere(j, "q", "n")
		return nil
	})
	press(p, "q", "y")
	ends(t, j, "1", "failed")
}
