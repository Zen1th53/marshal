package session

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// An engine that loses the stream of its model asks again. What it has told of the message
// until then is lost for it, but the user has read it, and now the whole message comes once
// more in other words. The protocol has no word for that.

// coming is the message whose text comes, while nothing else follows it.
type coming struct {
	text  strings.Builder // as it was told
	first bool            // it began the answer
	last  time.Time       // when the last piece came
	again bool            // the engine has said since then that it tries again
}

func (c *coming) add(text string, first bool) {
	if c.text.Len() == 0 {
		c.first = first
	}
	c.text.WriteString(text)
	c.last, c.again = time.Now(), false
}

// whole says that the message is whole, or that nobody can tell any more.
func (c *coming) whole() { c.text.Reset() }

// after takes in what is told. An engine that goes on to something else has finished its
// message, and so has one whose context has grown: it counts a message when it has it whole.
// Only a thought can also be the beginning of another try.
func (c *coming) after(told Kind, silence time.Duration) {
	switch told {
	case Text, Waits:
	case Retry:
		c.again = true
	case Thinking:
		if c.again = c.again || time.Since(c.last) >= silence; !c.again {
			c.whole()
		}
	default:
		c.whole()
	}
}

// anew takes the message that was coming back when the engine has given it up, before
// another one begins. In doubt it stays: words that stand there twice are better than lost
// ones. So it has to break off, and the engine has to say that it tries again or to have been
// silent for as long as it waits.
func (s *Session) anew(t *turn) {
	lost := t.coming.text.String()
	gaveUp := t.coming.again || time.Since(t.coming.last) >= s.kind.silence
	t.coming.whole()
	if lost != "" && gaveUp && breaksOff(lost) {
		t.wrote = !t.coming.first
		t.tell(Event{Kind: Anew, Text: lost})
	}
}

// breaksOff reports whether a text ends in the middle of a sentence.
func breaksOff(text string) bool {
	last, _ := utf8.DecodeLastRuneInString(strings.TrimRightFunc(text, unicode.IsSpace))
	return last == ',' || unicode.IsLetter(last) || unicode.IsMark(last) || unicode.IsDigit(last)
}
