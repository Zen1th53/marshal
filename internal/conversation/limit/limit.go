package limit

import (
	"context"
	"strings"
	"time"
)

// The ids of the choices. The one of another engine is engine and its id, and the
// account when there is one.
const (
	Wait   = "wait"
	Now    = "now"
	Stop   = "stop"
	engine = "engine:"
)

// Spare is added to a reset. A message that comes a moment too early is refused again.
const Spare = 10 * time.Second

// Engine is another engine, or another account of one, that can take the message.
type Engine struct {
	ID      string
	Title   string
	Account string // another account of an engine, or empty
}

func (e Engine) choice() string {
	if e.Account == "" {
		return engine + e.ID
	}
	return engine + e.ID + "/" + e.Account
}

// Choice is one possible answer.
type Choice struct {
	ID    string
	Label string
	No    bool
}

// Ask returns the question after a refusal. sentence says what the engine
// refused, and until is the reset, or zero when it is not known.
func Ask(sentence string, until, now time.Time, others []Engine) (text string, choices []Choice) {
	text = strings.TrimSpace(sentence + "\nWhat should happen with your message?")
	for _, e := range others {
		choices = append(choices, Choice{ID: e.choice(), Label: "Go on with " + e.Title})
	}
	if until.After(now) {
		choices = append(choices, Choice{ID: Wait, Label: "Wait until " + Clock(until, now)})
	} else if until.IsZero() {
		text += " It is not known when the limit is free again."
	}
	return text, append(choices, Choice{ID: Now, Label: "Try again now"}, Choice{ID: Stop, Label: "Stop", No: true})
}

// Instead returns the question where the engine or account is gone, which no waiting
// and no second try repairs. sentence says so.
func Instead(sentence string, others []Engine, accountGone bool) (text string, choices []Choice) {
	for _, e := range others {
		choices = append(choices, Choice{ID: e.choice(), Label: "Go on with " + e.Title})
	}
	question := "Which engine should answer your message instead?"
	if accountGone {
		question = "Which account or engine should answer your message instead?"
	}
	return strings.TrimSpace(sentence + "\n" + question),
		append(choices, Choice{ID: Stop, Label: "None", No: true})
}

// Chosen returns which of the offered engines a choice names.
func Chosen(choice string, others []Engine) (chosen Engine, ok bool) {
	for _, e := range others {
		if e.choice() == choice {
			return e, true
		}
	}
	return Engine{}, false
}

// Waiting is the line that is shown while the message waits.
func Waiting(until, now time.Time) string {
	return "Waiting for the limit until " + Clock(until, now) + ". Marshal will send your message then if it stays open."
}

// Over is the line that takes the place of Waiting when the reset has come.
const Over = "The limit should be free again. Your message goes out now."

// Clock writes a time for the user, with the day when it is not today.
func Clock(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	if at.Format(time.DateOnly) == now.Format(time.DateOnly) {
		return at.Format("15:04")
	}
	return at.Format("2 January, 15:04")
}

// Until waits for a time and reports whether it came before ctx ended. It looks
// at the clock again and again, because a timer stands still while the computer
// sleeps.
func Until(ctx context.Context, at time.Time) bool {
	for {
		left := at.Round(0).Sub(time.Now().Round(0))
		if left <= 0 {
			return ctx.Err() == nil
		}
		timer := time.NewTimer(min(left, 30*time.Second))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return false
		}
	}
}
