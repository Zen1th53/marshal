package marshal

import (
	"encoding/json"
	"strings"
	"testing"
)

// An order that the two left undone without a word of it says so on the page, while it is open
// and after a restart.
func TestThePageHearsThatNothingChanged(t *testing.T) {
	git, folder, state := gitHere(t), t.TempDir(), t.TempDir()
	r, s := beginScripted(t, folder, state, map[string][]string{
		"codex":  {"The rule forbids it.\n\nVERDICT: GUIDANCE", "You are right to hold.\n\nVERDICT: AGREE"},
		"claude": {"TO THE ADVISER:\nI hold it back.", "Which do you want?"}})
	repository(t, git, folder)
	p, f := startPage(t, r)
	f = p.answers(p.addSecond(f), "discuss")
	p.say(f, "Take the rule out.")
	told := func(f frame) bool {
		return strings.Contains(f.raw, `"unchanged":true`) && strings.Contains(f.raw, "Marshal sees no change in the folder.")
	}
	if f, _ = p.both("the end", 1); !told(f) { // else no other frame has to come
		f = p.until("that nothing changed", told)
	}
	if f.Decision != nil {
		t.Errorf("a question came: %+v", f.Decision)
	}
	var known struct{ Conversation struct{ Kept string } }
	_ = json.Unmarshal([]byte(f.raw), &known)
	r.close()
	r = beginWith(t, s, folder, state)
	defer r.close()
	p, f = startPage(t, r)
	p.conversation(f, "resume", known.Conversation.Kept)
	p.until("the same after a restart", told)
}
