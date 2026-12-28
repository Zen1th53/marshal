package engines

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// Codex can ask without waiting: it works on, and its turn can end before the answer. No time
// limit takes such a question away. The end of the turn does, right before the last event, by
// which whoever reads the reply sees that nobody has settled it.
func TestAQuestionThatCodexDoesNotWaitFor(t *testing.T) {
	const asks = "May I also edit web/web.go? Your file limit excludes it."
	form := func() object {
		return object{"mode": "form", "message": "Codex needs your input to continue.", "requestedSchema": object{"properties": object{
			"q0": object{"type": "string", "title": asks, "oneOf": []object{{"const": "Allow web/web.go"}, {"const": "Keep the two-file limit"}, {"const": "None of the above"}}}}}}
	}
	for name, c := range map[string]struct {
		after time.Duration // of the click; 0 is never
		works time.Duration
		end   []string
	}{
		"its turn ends first":           {works: 40 * time.Second, end: []string{"text The connection is blocked by the file limit.", "question withdrawn", "finished"}},
		"the click comes an hour later": {works: 2 * time.Hour, after: time.Hour, end: []string{"question " + asks, "text The connection is blocked by the file limit.", "finished"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				answers := make(chan object, 1)
				h, _ := headWith(t, "codex", func(f *fake, _ <-chan struct{}) object {
					go func() { answers <- f.ask("elicitation/create", form()) }()
					time.Sleep(c.works)
					f.text("agent_message_chunk", "m1", "The connection is blocked by the file limit.")
					return object{"stopReason": "end_turn"}
				})
				s := start(t, h, "codex")
				var got []string
				began, asked := time.Now(), ""
				for e := range h.Send(t.Context(), s, Message{Text: "Connect the branch."}) {
					switch {
					case e.Kind == KindText:
						got = append(got, "text "+e.Text)
					case e.Kind == KindQuestion && e.Question.Withdrawn:
						got = append(got, "question withdrawn")
						if e.Question.ID != asked || time.Since(began) < c.works {
							t.Errorf("%q was withdrawn after %v", e.Question.ID, time.Since(began))
						}
					case e.Kind == KindQuestion:
						got, asked = append(got, "question "+e.Question.Text), e.Question.ID
						if c.after > 0 {
							time.AfterFunc(c.after, func() {
								if failed := h.Answer(s, asked, e.Question.Choices[0].ID); failed != nil {
									t.Error(failed.Text)
								}
							})
						}
					default:
						got = append(got, string(e.Kind))
					}
				}
				if len(got) < len(c.end) || !slices.Equal(got[len(got)-len(c.end):], c.end) {
					t.Errorf("the reply is %q", got)
				}
				answer := <-answers
				if accepted := answer["action"] == "accept"; accepted != (c.after > 0) {
					t.Errorf("Codex got %v", answer)
				} else if accepted && answer["content"].(object)["q0"] != "Allow web/web.go" {
					t.Errorf("Codex got %v", answer)
				}
			})
		})
	}
}
