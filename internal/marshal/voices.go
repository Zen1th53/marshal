package marshal

import (
	"context"
	"slices"

	"github.com/Zen1th53/marshal/internal/conversation"
	"github.com/Zen1th53/marshal/internal/engines"
)

// Two models in one conversation, as both windows need it.

// keepVoices keeps which models answer from the next message on.
func (r *root) keepVoices(id string, lead conversation.Voice, second *conversation.Voice) error {
	if isEarlier(id) { // the first message makes a new conversation of it and brings them
		return nil
	}
	r.leadChosen(id, lead)
	return r.conversation.SetVoices(id, lead, second)
}

// goesOn is what the next message of a conversation goes out with, when that is known.
func (r *root) goesOn(id string) (conversation.Settings, bool) {
	if isEarlier(id) {
		return conversation.Settings{}, false
	}
	now, err := r.conversation.GoesOn(id)
	return now, err == nil && now.Engine != ""
}

// advising is what the user should know before an engine becomes the second, the same in
// both windows. The conversation branch decides, by what the engines branch says of it.
func (r *root) advising(engine string) conversation.Advising {
	may := r.conversation.Advising(engine) // it refuses an engine that cannot be kept from changing files
	if a := r.adviceOf(engine); !may.Possible && !a.Can && a.Line != "" {
		may.Text = a.Line
	}
	return may
}

func (r *root) adviceOf(engine string) engines.Advice {
	for _, e := range r.engines.Engines() {
		if e.Name == engine {
			return e.Advice
		}
	}
	return engines.Advice{}
}

// asksBoth reports whether two models are to answer a message.
func asksBoth(m conversation.Message) bool {
	return m.Second != nil && m.Second.Engine != "" && m.Who == ""
}

// eachEnd gives a reply to a window, for which each of two models ends with its own
// Finished or Failed and nothing comes after. The conversation branch tells those ends as
// VoiceEnded, and then the end of the whole turn. With one model nothing is changed. both
// says that two were asked: a message that fails before they begin fails for each. The
// reader reads to the end or ends ctx.
func (r *root) eachEnd(ctx context.Context, in <-chan conversation.Event, both bool) <-chan conversation.Event {
	out := make(chan conversation.Event)
	go func() {
		defer close(out)
		give := func(e conversation.Event) {
			select {
			case out <- e:
			case <-ctx.Done():
			}
		}
		paired := false     // two models are chosen
		var failed []string // why those that failed did
		for e := range in {
			switch e.Kind {
			case conversation.VoiceStarted:
				paired = true
				continue
			case conversation.VoiceEnded:
				e.Kind = conversation.Finished
				if e.Text != "" {
					e.Kind, failed = conversation.Failed, append(failed, e.Text)
				}
			case conversation.Finished, conversation.Failed:
				if paired {
					if e.Kind == conversation.Failed && !slices.Contains(failed, e.Text) { // the turn could not be saved
						r.before.tell(e.Text)
					}
					continue
				}
				if both && e.Kind == conversation.Failed {
					give(e)
					e.Voice = conversation.SeatSecond
				}
			}
			give(e)
		}
	}()
	return out
}
