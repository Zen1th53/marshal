package discussion

import (
	"strings"
	"testing"
)

// play carries a discussion on with what is written for each round, and returns the steps.
// "works+" is a round of the lead in which files were changed, and "works0" one with which it came
// to an end and nothing was done.
func play(written string, change func(n int, s *State)) string {
	results := map[string]Result{"guides": Guided, "nothing": Nothing, "answers": Answered, "agrees": Agreed,
		"objects": Objected, "says": Said, "gone": NotReached, "stopped": Stopped, "asks": Asked, "works": WentOn, "against": Against, "adds": Adds}
	var s State
	var steps []string
	for n, word := range append(strings.Fields(written), "") {
		if change != nil {
			change(n, &s)
		}
		step := Next(s)
		if step == Way || step == Order {
			steps = append(steps, string(step))
			if step == Way {
				s.Decided = true
			} else {
				s.Settle(s.Aside)
			}
			step = Next(s)
		}
		steps = append(steps, string(step))
		if step == Over || word == "" {
			break
		}
		if strings.HasPrefix(word, "works") {
			s.Idle = strings.HasSuffix(word, "0")
		}
		if word == "works0" {
			word, s.Done = "works", s.Warned() && !s.Undone()
		} else if strings.HasSuffix(word, "+") {
			s.Done = true
			word = strings.TrimSuffix(word, "+")
		}
		s.Rounds = append(s.Rounds, Round{Kind: step, Result: results[word]})
	}
	return strings.Join(steps, " ")
}

func TestTheCourseOfADiscussion(t *testing.T) {
	for name, c := range map[string]struct{ written, steps string }{
		"a question":                                {"guides works", "guidance work over"},
		"nothing to add":                            {"nothing works", "guidance work over"},
		"work and agreed":                           {"guides works+ agrees", "guidance work look over"},
		"no verdict is no objection":                {"says works+ says", "guidance work look over"},
		"nothing to add at the look":                {"guides works+ nothing", "guidance work look over"},
		"work, an objection, repaired":              {"guides works+ objects works agrees", "guidance work look repair second-look over"},
		"agreed, with one thing more":               {"guides works+ adds works", "guidance work look addition over"},
		"still an objection":                        {"guides works+ objects works objects", "guidance work look repair second-look over"},
		"the lead asks and the adviser yields":      {"guides asks agrees works+ agrees", "guidance work answer work look over"},
		"twice, and the adviser yields":             {"guides asks objects asks agrees works", "guidance work answer work answer last-word over"},
		"not agreed, so the user decides":           {"guides asks answers asks objects works+ agrees", "guidance work answer work answer way last-word look over"},
		"no verdict leaves nothing to decide":       {"guides asks objects asks says works", "guidance work answer work answer last-word over"},
		"it asks each time":                         {"guides asks objects asks objects asks+ objects asks objects", "guidance work answer work answer way last-word look repair second-look over"},
		"not reached":                               {"gone works+", "guidance work over"},
		"not reached, and the lead asks from habit": {"gone asks works+", "guidance work last-word over"},
		"it falls out in the discussion":            {"guides asks gone works+", "guidance work answer last-word over"},
		"it falls out in the second answer":         {"guides asks objects asks stopped works+", "guidance work answer work answer last-word over"},
		"it falls out at the look":                  {"guides works+ gone", "guidance work look over"},
		"it asks, but has changed files already":    {"guides asks+ objects works agrees", "guidance work look repair second-look over"},
	} {
		if got := play(c.written, nil); got != c.steps {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, c.steps)
		}
	}
}

// The user asked for a discussion, so the lead answers before it works.
func TestTheCourseOfADiscussionThatWasAskedFor(t *testing.T) {
	for name, c := range map[string]struct{ written, steps string }{
		"agreed":                     {"guides asks agrees works+ agrees", "guidance stand answer work look over"},
		"nothing to add":             {"nothing asks answers works", "guidance stand answer work over"},
		"the lead yields":            {"guides asks objects asks agrees works", "guidance stand answer stand answer last-word over"},
		"not agreed":                 {"guides asks objects asks objects works+ objects works agrees", "guidance stand answer stand answer way last-word look repair second-look over"},
		"the lead asks once more":    {"guides asks answers asks objects works", "guidance stand answer work answer way last-word over"},
		"no verdict is no objection": {"guides asks says works", "guidance stand answer work over"},
		"not reached":                {"gone works", "guidance work over"},
		"it falls out":               {"guides asks gone works+", "guidance stand answer last-word over"},
		"the lead has begun already": {"guides asks+ agrees", "guidance stand look over"},
	} {
		if got := play(c.written, func(_ int, s *State) { s.Discuss = true }); got != c.steps {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, c.steps)
		}
	}
}

// The user's order is theirs: whatever the two say to it, they are asked once and nobody else
// decides.
func TestTheCourseWhereTheAdviceIsAgainstTheOrder(t *testing.T) {
	for name, c := range map[string]struct {
		written        string
		aside, discuss bool
		steps          string
	}{
		"it is done all the same":             {"against works+ agrees", false, false, "guidance work look over"},
		"left out, the user stands by it":     {"against works+ against works agrees", false, false, "guidance work look order repair second-look over"},
		"left out, the user lets go of it":    {"against works+ against", true, false, "guidance work look order over"},
		"left out without a word before":      {"guides works+ against works agrees", false, false, "guidance work look order repair second-look over"},
		"the lead asks first":                 {"against asks against works+ agrees", false, false, "guidance work answer order last-word look over"},
		"asked before, and still not done":    {"against asks against works+ against works agrees", false, false, "guidance work answer order last-word look repair second-look over"},
		"let go before, and rightly not done": {"against asks against works+ against", true, false, "guidance work answer order last-word look over"},
		"the adviser yields":                  {"against asks agrees works+ agrees", false, false, "guidance work answer work look over"},
		"the user chose a way before":         {"guides asks objects asks objects works+ against works agrees", false, false, "guidance work answer work answer way last-word look order repair second-look over"},
		"in a discussion that was asked for":  {"against asks against works+ agrees", false, true, "guidance stand answer order last-word look over"},
	} {
		got := play(c.written, func(_ int, s *State) { s.Discuss, s.Aside = c.discuss, c.aside })
		if got != c.steps {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, c.steps)
		}
	}
	for _, s := range []State{{Rounds: []Round{{Guidance, Against}, {Work, WentOn}}}, {Rounds: []Round{{Guidance, Guided}, {Work, WentOn}}}} {
		if s.Warned() != (s.Rounds[0].Result == Against) {
			t.Errorf("%+v", s)
		}
	}
}

// The lead came to an end and nothing was done.
func TestTheCourseWhereNothingWasDone(t *testing.T) {
	for name, c := range map[string]struct {
		written string
		set     State
		steps   string
	}{
		"they agree to leave it":                            {"guides asks agrees works0 works+ agrees", State{}, "guidance work answer work order last-word look over"},
		"the adviser only answers":                          {"guides asks answers works0 works+ agrees", State{}, "guidance work answer work order last-word look over"},
		"after two answers":                                 {"guides asks objects asks agrees works0 works+ agrees", State{}, "guidance work answer work answer last-word order last-word look over"},
		"undone once more":                                  {"guides asks agrees works0 works0 against works agrees", State{}, "guidance work answer work order last-word look repair second-look over"},
		"undone once more, and rightly":                     {"guides asks agrees works0 works0 agrees", State{}, "guidance work answer work order last-word look over"},
		"the user lets go of it":                            {"guides asks agrees works0 works0", State{Aside: true}, "guidance work answer work order last-word over"},
		"it held back only because it was told to":          {"guides asks agrees works0", State{Discuss: true}, "guidance stand answer work over"},
		"so, and they agree only at last":                   {"guides asks objects asks agrees works0", State{Discuss: true}, "guidance stand answer stand answer last-word over"},
		"told to, and an objection is only answered":        {"guides asks objects asks answers works0 works+ agrees", State{Discuss: true}, "guidance stand answer stand answer last-word order last-word look over"},
		"told to, and an objection gets no verdict":         {"guides asks objects asks says works0 works+ agrees", State{Discuss: true}, "guidance stand answer stand answer last-word order last-word look over"},
		"told to, and once more by itself":                  {"guides asks agrees asks agrees works0 works+ agrees", State{Discuss: true}, "guidance stand answer work answer last-word order last-word look over"},
		"told to, and the advice was against the order":     {"against asks agrees works0 works+ agrees", State{Discuss: true}, "guidance stand answer work order last-word look over"},
		"the user chose a way":                              {"guides asks objects asks objects works0", State{}, "guidance work answer work answer way last-word over"},
		"the lead never held back":                          {"guides works0", State{}, "guidance work over"},
		"the adviser was against it and agrees at the look": {"against works0 agrees works agrees", State{}, "guidance work look order repair second-look over"},
		"the adviser falls out":                             {"guides asks gone works0", State{}, "guidance work answer last-word over"},
	} {
		got := play(c.written, func(_ int, s *State) { s.Discuss, s.Aside = c.set.Discuss, c.set.Aside })
		if got != c.steps {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, c.steps)
		}
	}
}

// The adviser can be gone also between its own rounds: the user stopped it, or its words may
// not be passed on.
func TestTheAdviserGoesInAPause(t *testing.T) {
	gone := func(at int) func(int, *State) {
		return func(n int, s *State) { s.Gone = n >= at }
	}
	for name, c := range map[string]struct {
		written string
		at      int
		steps   string
	}{
		"while the lead works":       {"guides works+", 2, "guidance work over"},
		"while the lead writes":      {"guides asks works", 2, "guidance work last-word over"},
		"before the lead begins":     {"guides works+", 1, "guidance work over"},
		"while the user chooses":     {"guides asks objects asks objects works+", 5, "guidance work answer work answer last-word over"},
		"after its objection":        {"guides works+ objects", 3, "guidance work look over"},
		"while the lead repairs":     {"guides works+ objects works", 4, "guidance work look repair over"},
		"before it was asked at all": {"works+", 0, "work over"},
	} {
		if got := play(c.written, gone(c.at)); got != c.steps {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, c.steps)
		}
	}
}

func TestTheAdviserSpeaksFiveTimesAndTheLeadFour(t *testing.T) {
	adviser, lead := 0, 0
	for _, step := range strings.Fields(play("guides asks objects asks objects asks+ objects asks objects", nil)) {
		switch Kind(step) {
		case Guidance, Answer, Look, SecondLook:
			adviser++
		case Work, LastWord, Repair:
			lead++
		}
	}
	if adviser != 5 || lead != 4 {
		t.Fatalf("the adviser speaks %d times, the lead %d times", adviser, lead)
	}
}

// heard gives a text to a Hold in pieces of a size, and returns what is shown.
func heard(h *Hold, text string, size int) string {
	var shown strings.Builder
	for all := []rune(text); len(all) > 0; {
		n := min(size, len(all))
		shown.WriteString(h.Add(string(all[:n])))
		all = all[n:]
	}
	shown.WriteString(h.Flush())
	return shown.String()
}

func TestTheVerdictIsReadAndNotShown(t *testing.T) {
	for _, c := range []struct {
		says, shown string
		verdict     Result
	}{
		{"Use cents.\nVERDICT: GUIDANCE", "Use cents.", Guided},
		{"VERDICT: NOTHING TO ADD\n", "", Nothing},
		{"It is right.\n\n**Verdict: Agree.**", "It is right.", Agreed},
		{"a.go is wrong.\n> **VERDICT:** OBJECT \n", "a.go is wrong.", Objected},
		{"Yes.\n`verdict : answered (it only asked something)`", "Yes.", Answered},
		{"# Plan\n1. Look\n\nVERDICT: OBJECT\n\nI wait for your word.", "# Plan\n1. Look\n\nI wait for your word.", Objected},
		{"VERDICT: OBJECT\nOn second thought:\nVERDICT: AGREE", "On second thought:", Agreed},
		{"I agree.", "I agree.", Said},
		{"VERDICT: I do not know", "I do not know", Said},
		{"My VERDICT: AGREE", "My VERDICT: AGREE", Said},
		{"VERDICT: AGREE, but rename x", "AGREE, but rename x", Agreed},
		{"**VERDICT:** AGREE, but rename x", "AGREE, but rename x", Agreed},
		{"I withdraw my \"VERDICT: OBJECT\" from before.\nVERDICT: AGREE", "I withdraw my \"OBJECT\" from before.", Agreed},
		{"VERDICT: OBJECTION.", "", Objected},
		{"Name it.\nVERDICT: AGREE AND ADD (it is right, and one small thing that you name shall still be done or said)", "Name it.", Adds},
		{"It is forbidden.\nVERDICT: AGAINST THE ORDER", "It is forbidden.", Against},
		{"It is forbidden.\nVERDICT: AGAINST THE ORDER (only if something that the user clearly ordered should not be done at all)", "It is forbidden.", Against},
		{"No.\n**VERDICT: AGAINST THE ORDER (you still think, or you both do, that something the user clearly ordered should not be done at all)**", "No.", Against},
		{"It is missing.\nVERDICT: ORDER NOT DONE (something the user clearly ordered was left out on purpose)", "It is missing.", Against},
		{"Verdicts are for\njudges\n\n", "Verdicts are for\njudges\n\n", Said},
		{"", "", Said},
	} {
		for _, size := range []int{1, 3, 1000} {
			h := NewHold(false)
			if shown := heard(h, c.says, size); shown != c.shown || h.Verdict() != c.verdict {
				t.Errorf("%q in pieces of %d: shown %q, %s", c.says, size, shown, h.Verdict())
			}
		}
	}
}

func TestTheLeadSpeaksToItsAdviser(t *testing.T) {
	for _, c := range []struct {
		says, shown, words string
		asked              bool
	}{
		{"I looked.\n\nTO THE ADVISER:\nWhy cents?\nThe file says euros.", "I looked.\n\nWhy cents?\nThe file says euros.", "Why cents?\nThe file says euros.", true},
		{"**To the adviser:**\n\nWhy?", "Why?", "Why?", true},
		{"TO THE ADVISER: Why cents?", "Why cents?", "Why cents?", true},
		{"To the adviser: thanks. Done.", "To the adviser: thanks. Done.", "", false},
		{"I said it to the adviser:\nno", "I said it to the adviser:\nno", "", false},
		{"Done.", "Done.", "", false},
	} {
		for _, size := range []int{1, 4, 1000} {
			h := NewHold(true)
			shown := heard(h, c.says, size)
			words, asked := h.Asked()
			if strings.TrimSpace(shown) != c.shown || words != c.words || asked != c.asked {
				t.Errorf("%q in pieces of %d: shown %q, asked %v %q", c.says, size, shown, asked, words)
			}
		}
	}
	h := NewHold(true)
	heard(h, "TO THE ADVISER:\nWhy?", 5)
	h.Step()
	heard(h, "Never mind, it is done.", 5)
	if _, asked := h.Asked(); asked {
		t.Error("a line before the last step counts")
	}
	h = NewHold(true)
	heard(h, "TO THE ADVISER:", 5)
	if words, asked := h.Asked(); words != "" || !asked {
		t.Errorf("without words: %q %v", words, asked)
	}
}

// A real lead copied the marker line of its adviser, and another one quoted it in a sentence. The
// marker is not shown, no word beside it is lost, and it is no verdict and no word to the adviser.
func TestTheLeadsCopyOfAMarkerIsNotShown(t *testing.T) {
	for _, c := range []struct{ says, shown string }{
		{"The user ordered this design.\n\nVERDICT: OBJECTION TO THE ADVICE. Keep `VoucherPrice`.", "The user ordered this design.\n\nOBJECTION TO THE ADVICE. Keep `VoucherPrice`."},
		{"I'm not dropping the function.\n\nVERDICT: OBJECTION. Keep `VoucherPrice` with a doc comment stating it returns the discounted unit price before tax. The user decides.", "I'm not dropping the function.\n\nOBJECTION. Keep `VoucherPrice` with a doc comment stating it returns the discounted unit price before tax. The user decides."},
		{"I do not agree with \"VERDICT: AGAINST THE ORDER.\" The order is clear, and your objection is about where the rule lives.", "I do not agree with \"AGAINST THE ORDER.\" The order is clear, and your objection is about where the rule lives."},
		{"\"VERDICT: OBJECT\" is too much.", "\"OBJECT\" is too much."},
		{"I yield.\n**VERDICT: AGREE**\nI begin now.", "I yield.\nI begin now."},
		{"VERDICT: OBJECT, " + strings.Repeat("and once more ", 30) + "so.", "OBJECT, " + strings.Repeat("and once more ", 30) + "so."},
		{"**Verdict on the adviser's OBJECT:** I object to it.", "**Verdict on the adviser's OBJECT:** I object to it."},
		{"Verdict: it works.", "Verdict: it works."},
		{"The word \"VERDICT: maybe\" and a \"VER", "The word \"VERDICT: maybe\" and a \"VER"},
		{"It reads:\n```go\nif s == \"VERDICT: AGREE\" {\nVERDICT: AGREE\n```\nSo \"VERDICT: AGREE\" it is.", "It reads:\n```go\nif s == \"VERDICT: AGREE\" {\nVERDICT: AGREE\n```\nSo \"AGREE\" it is."},
	} {
		for _, size := range []int{1, 4, 1000} {
			h := NewHold(true)
			shown := heard(h, c.says, size)
			if _, asked := h.Asked(); shown != c.shown || asked || h.Verdict() != Said {
				t.Errorf("in pieces of %d, asked %v:\n%q\nwant\n%q", size, asked, shown, c.shown)
			}
		}
	}
	h := NewHold(true)
	heard(h, "TO THE ADVISER:\nI object.\nVERDICT: OBJECT\nWhy \"VERDICT: AGREE\"?", 3)
	if words, _ := h.Asked(); words != "I object.\nWhy \"AGREE\"?" {
		t.Errorf("the adviser is told %q", words)
	}
}

func TestWhatWasCutShortEndsWithAWholeSentence(t *testing.T) {
	for text, want := range map[string]string{
		"Use cents. Look at price.go. And then": "Use cents. Look at price.go.",
		"Use cents.":                            "Use cents.",
		"Look at price.go and":                  "",
		"- use cents\n- look at pri":            "- use cents",
		"Нархлар тийинда. Кейин":                "Нархлар тийинда.",
		"": "",
	} {
		if got := Whole(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}
