package told

import (
	"strings"
	"unicode/utf8"
)

// Words are what one message of a discussion is made of. Lead and Adviser are the names of the
// two, and Text is what the other one said.
type Words struct {
	Lead, Adviser string
	Text          string
	Verdict       string // of Text, when its marker line was taken out of it
	CutShort      bool   // Text is only the beginning
	Discuss       bool   // the user asked for a discussion of this message

	Cannot bool   // the adviser cannot answer any more
	Heard  bool   // the lead was told all of the adviser's words and came to an end without a change in the folder
	Way    string // what the user chose: Leads, Advisers, Ordered, Aside or empty
	Shown  string // the words in which the user saw the way that they chose; "" when it had none
	Adds   string // what the user wrote with that choice

	Choices []Choice // all that the user chose for this message so far, for the looks

	Message string   // the user's
	Steps   string   // what the lead did, one step in a line
	Changes string   // what changed in the folder
	Whole   bool     // at the second look: Changes is all since the user's message, and not the same as at the first
	Unseen  bool     // at the second look: the folder could not be compared
	Added   string   // what the user added meanwhile
	Orders  []string // what the lead gave to workers
}

// Whose way the user chose, and whether they stand by their order.
const (
	Leads    = "lead"
	Advisers = "adviser"
	Ordered  = "order"
	Aside    = "aside"
)

// Choice is one click with which the user decided something between the two.
type Choice struct {
	Way   string // Leads, Advisers, Ordered or Aside
	Adds  string // what the user wrote with it
	Shown string // as in Words
	Late  bool   // after the first look, and not before the work
}

// lines is how many characters of the changes the adviser is told.
const lines = 24_000

// above goes with what the adviser is asked. The user decides about their order, and nobody else.
const above = `The user's order stands above your advice and above the usual way of this project: where something speaks against it, say so, and advise how to do it as ordered.`

// insists is what the user said who stands by an order.
const insists = "do what they ordered, although something speaks against it. Say in your reply in a sentence what that is."

// standing is what the lead is told where it answers its adviser before the work.
const standing = `Do not begin yet: in this reply change no file and order no work; you may read. Answer your adviser: say whether you agree, what you will do, and where you object and why. The user's order stands above any advice: if you too think that something they clearly ordered should not be done, say so here and do not put it aside yourself. The user then decides with one click.`

// ownWay is the line with which each of the two names its way. The user reads it beside the button
// for it, so a lead that would rather ask has to name one way all the same.
const (
	ownWay = "MY WAY:"

	leadsLine    = `End your reply with one line that begins with "` + ownWay + `" and says in one short sentence what you will do if the user lets you go your own way. The user reads it beside a button, so name the one thing that you recommend: do not offer choices there and do not write that you ask the user.`
	advisersLine = `Only with OBJECT, write above the verdict one line more that begins with "` + ownWay + `" and says in one short sentence what shall be done. The user reads it beside a button, so it has to be clear without the rest.`
)

// language goes with the messages that Marshal wrote and not the user.
const language = "Marshal wrote this message, not the user. Answer in the language you would use for the user's own last message."

// Adviser is what the second is told first when it advises the lead and not the user.
func Adviser(lead string) string {
	return `You are the adviser in this conversation. ` + lead + ` leads: it is the Marshal of the project in the current folder, does the work, changes files and runs commands. You make its work better by advising it. Marshal carries your words to ` + lead + ` and its words to you. The user reads both.
Speak to ` + lead + `, not to the user. Do not answer the user's message in its place and do not repeat what it knows.
Look at the project as much as you need, but change nothing: no file, no setting, nothing outside. Ask for no permission, because every such request is answered with no. You have no tool that remembers something or orders work. Write your advice as the reply itself, not as a plan to be approved.
Object only to what would make the result wrong, unsafe, incomplete or different from what the user asked. Taste is no reason to object. When the other one is right, say so.
What this project remembers is kept by Marshal. ` + memory + `
Be plain and short. Never tell the user to type a command.`
}

// Round is what one of the two is told in a round of their discussion. The rounds of guidance
// and work stand before the user's message, and every other one is a message of its own.
func Round(kind string, w Words) string {
	switch kind {
	case "guidance":
		wish := ""
		if w.Discuss {
			wish = "The user wants a discussion of this message before the work: " + w.Lead + " will answer you before it changes anything, and you will answer it.\n"
		}
		return wish + `Before ` + w.Lead + ` begins, advise it on the user's message below. Say what matters most: the way you would go, what is easily missed, what in the project speaks against the obvious way, and how to see that it is right. Name files. ` + above + ` At most about 300 words. If the message is simple and you have nothing that would change the result, write only the verdict line.
` + w.goes() + `The last line of your reply is exactly one of these:
VERDICT: GUIDANCE
VERDICT: NOTHING TO ADD
VERDICT: AGAINST THE ORDER (only if something that the user clearly ordered should not be done at all)`
	case "stand":
		said := "It has nothing to add so far."
		if w.Text != "" {
			said = "This is its advice and no order of the user:\n" + w.advice()
		}
		return `The user wants you to discuss the message below with your adviser, ` + w.Adviser + `, before the work. It has read the message and looked at the project, and it cannot change anything. ` + said + `
` + standing + ` Your whole reply goes to it. You will get an answer and do the work then.`
	case "stand-again":
		return `Your adviser answers:
` + w.advice() + `
` + standing + ` Do not only repeat what it has heard. Your whole reply goes to it, and where you do not agree after that, the user decides. ` + leadsLine + `
` + language
	case "work":
		return `Your adviser, ` + w.Adviser + `, has read the user's message below and looked at the project. It cannot change anything; you do the work and answer for it. This is advice and no order of the user:
` + w.advice() + `
The user's order stands above it. Where it speaks against something that the user clearly ordered, do what the user ordered and say in your reply what speaks against it.
Check it against the project. Use what is right. If it is good, or you do not need it, simply do what the user asks.
Only if you think that it is wrong in something important, or you need an answer before you can begin: do not begin the work. Write one line that says exactly "TO THE ADVISER:", below it your objection or question, and end your reply. You will get an answer.
If you too think that something the user clearly ordered should not be done, do not put it aside yourself and do not ask the user in your text: tell your adviser in the same way. The user then decides with one click.
Do not tell the user what the adviser said; they can read it.`
	case "answer":
		return w.Lead + ` has not begun yet and says to you:
` + w.lead() + `
Answer it. If it is right, say so and take your advice back. If you still think otherwise, give the reason that it has not seen, not the same one again. ` + advisersLine + `
` + w.goes() + `The last line of your reply is exactly one of these:
VERDICT: ANSWERED (it only asked something)
VERDICT: AGREE
VERDICT: OBJECT
VERDICT: AGAINST THE ORDER (you still think, or you both do, that something the user clearly ordered should not be done at all)
` + language
	case "work-on":
		again := `write "TO THE ADVISER:" once more as before and do not begin.`
		if w.Discuss {
			again = `do not begin: write one line that says exactly "TO THE ADVISER:", below it what is open, and end your reply.`
		}
		return `Your adviser answers:
` + w.advice() + `
Now do what the user asked in their last message. Only if something important is still open, ` + again + ` In that case: ` + leadsLine + `
` + language
	case "last-word":
		return w.lastWord()
	case "look":
		return w.Lead + ` has done its work on the user's message. Look at the result; do not trust the report alone, read the files.
The user's message: ` + Shorten(w.Message) + `
What ` + w.Lead + ` says: ` + or(Shorten(w.Text), "nothing") + `
Its steps: ` + or(Shorten(w.Steps), "none") + `
What changed in the folder since the message (the user's own changes can be among it): ` + or(begin(w.Changes), "nothing") + `
What the user added while it worked: ` + or(Shorten(w.Added), "nothing") + `
Work it gave to workers: ` + w.orders() + `
Is this what the user asked, is it right, and is something missing? Say in one or two sentences what you checked. If you object, name each fault with its file and what would repair it.
The user's order stands above your advice. If something that the user clearly ordered was not done, never agree, also when you think that this was right: the user decides about it.
` + w.decided() + w.goes() + `The last line of your reply is exactly one of these:
VERDICT: AGREE
VERDICT: AGREE AND ADD (it is right, and one small thing that you name shall still be done or said)
VERDICT: OBJECT
VERDICT: ORDER NOT DONE (something the user clearly ordered was left out on purpose)
` + w.onlyChoice() + language
	case "repair":
		if w.Way == Ordered {
			return `Something that the user ordered was not done. Your adviser says about it:
` + w.advice() + `
The user has decided: ` + insists + `
Do it now and nothing beyond it. End with what you changed.
` + w.wrote() + language
		}
		return `Your adviser has looked at your work and objects:
` + w.advice() + `
The user's order stands above it. Check each point. Repair what is right. Where you think it is wrong, change nothing and say why in a sentence. Do nothing beyond these points. End with what you changed.
` + language
	case "addition":
		return `Your adviser has looked at your work, agrees and adds:
` + w.advice() + `
The user's order stands above it. If it is right and belongs to what the user asked, do it now; otherwise leave it and say why in a sentence. Do nothing beyond it and do not repeat your report.
` + language
	case "second-look":
		return w.Lead + ` answers your objection:
` + w.lead() + `
` + w.since() + `
Look once more, only at the points you raised. If one stays open, write it so that the user can decide: what is open, what follows from it, what you would do.
` + w.decided() + w.goes() + `The last line of your reply is exactly one of these:
VERDICT: AGREE
VERDICT: OBJECT
` + w.onlyChoice() + language
	case "question":
		return w.Lead + ` is in the middle of the work and asks you:
` + w.lead() + `
What it has done so far in this turn: ` + or(Shorten(w.Steps), "nothing") + `
Answer the question first, then say if you see something more important. At most about 300 words. No verdict line. ` + language
	}
	return ""
}

func (w Words) lastWord() string {
	said := "Your adviser cannot answer any more. Decide yourself."
	if w.Heard {
		said = "You have come to an end, and Marshal sees no change in the folder. So it asked the user."
	} else if !w.Cannot {
		said = "Your adviser answers:\n" + w.advice()
	}
	now := " Do now what the user asked in their last message."
	switch w.Way {
	case Leads:
		said += "\nThe user has decided: go your own way." + saw(w.Shown)
		now = " Do now what the user asked in their last message, and do it your way: as you proposed last, or as you recommended where you offered choices. Do not go the adviser's way."
		if w.Shown != "" {
			now = inThisWay
		}
	case Advisers:
		said += "\nThe user has decided: go the adviser's way." + saw(w.Shown)
		now = " Do now what the user asked in their last message, and do it the adviser's way: as it said last. Do not go your own way."
		if w.Shown != "" {
			now = inThisWay
		}
	case Ordered:
		said += "\nThe user has decided: " + insists
	case Aside:
		// often that is all of the order, and who is told to do the rest makes one up
		said += "\nThe user has decided: leave aside what your adviser advises against. If that is all that they order, nothing is to be done: change no file, order no work, and say so in one sentence. If they also order something else in plain words, do that and nothing more."
		now = ""
	}
	return said + `
` + w.wrote() + `The discussion before the work is over.` + now + ` Do not write to the adviser any more.
` + language
}

// inThisWay is said instead of an order to do what the user asked: that can speak against the way.
const inThisWay = " Do what the user asked in their last message in just this way, and nothing that speaks against it."

// saw is in which words the user saw the way that they chose.
func saw(shown string) string {
	if shown == "" {
		return ""
	}
	return " They saw it in these words: “" + shown + "”"
}

// OwnWay is what one of the two wrote behind the marker of its way, the last one, or "".
func OwnWay(text string) string {
	way := ""
	for line := range strings.Lines(text) {
		if said, is := strings.CutPrefix(strings.TrimLeft(line, " \t#>-*_`"), ownWay); is {
			way = strings.Trim(said, " \t\r\n*_")
		}
	}
	return Gist(way, Short)
}

// wrote is what the user wrote with their choice.
func (w Words) wrote() string {
	if w.Adds == "" {
		return ""
	}
	return "The user wrote with it: " + w.Adds + "\n"
}

// since is what the adviser is told at the second look of what changed after the first.
func (w Words) since() string {
	if w.Whole {
		return "What changed in the folder since the user's message, all of it, which is not the same as at your first look: " + or(begin(w.Changes), "nothing that Marshal can see")
	}
	nothing := "nothing"
	if w.Unseen {
		nothing = "Marshal could not compare the folder, so look for yourself"
	}
	return "What changed since your first look: " + or(begin(w.Changes), nothing)
}

// decided is what the adviser has to know at a look of what the user decided between the two.
// The user's message says nothing of it, and can even tell them not to yield to each other.
func (w Words) decided() string {
	said := ""
	for _, c := range w.Choices {
		said += "The user has decided with a click, after their message: " + w.chose(c) + "\n"
		if c.Adds != "" {
			said += "The user wrote with it: " + c.Adds + "\n"
		}
	}
	if said == "" {
		return ""
	}
	return said + "Marshal asked the user and told " + w.Lead + " so. This is the user's latest order: it ends your discussion and replaces what their message says about it. Following it is right, is no order left out, and needs no agreement between you two. Do not object to that again. If the work itself is wrong, or is not as they decided, object to that.\n"
}

// onlyChoice is the verdict of an adviser that would still have decided otherwise.
func (w Words) onlyChoice() string {
	if len(w.Choices) == 0 {
		return ""
	}
	return "VERDICT: ONLY THE CHOICE (your only objection is to what the user has decided)\n"
}

func (w Words) chose(c Choice) string {
	switch {
	case c.Way == Leads:
		return w.Lead + " goes its own way and not yours." + seen(c)
	case c.Way == Advisers:
		return w.Lead + " goes your way and not its own." + seen(c)
	case c.Way == Ordered && c.Late:
		return "what you said was not done is to be done as they ordered it."
	case c.Way == Ordered:
		return "what they ordered is done, although you advise against it."
	case c.Way == Aside && c.Late:
		return "what you said was not done stays as it is."
	case c.Way == Aside:
		return "what you advised against is left aside. That it was not done is right."
	}
	return ""
}

func seen(c Choice) string { return strings.Replace(saw(c.Shown), " They ", " The user ", 1) }

// goes tells the adviser which of its words are passed on.
func (w Words) goes() string {
	return "Only what you write after your last step goes to " + w.Lead + ", so write there all that it has to know.\n"
}

// advice sets the words of the adviser apart from what Marshal says.
func (w Words) advice() string {
	head, text := "--- advice ---", Shorten(w.Text)
	if w.CutShort {
		head = "--- advice (cut short) ---"
	}
	if w.Verdict != "" {
		text = strings.TrimSpace(text + "\nVERDICT: " + w.Verdict)
	}
	return head + "\n" + text + "\n--- end of the advice ---"
}

func (w Words) lead() string {
	text := Shorten(w.Text)
	if text == "" {
		text = "[It wrote nothing.]"
	}
	return "--- " + w.Lead + " ---\n" + text + "\n--- end ---"
}

func (w Words) orders() string {
	if len(w.Orders) == 0 {
		return "none"
	}
	return "\n" + Shorten(strings.Join(w.Orders, "\n")) + "\nThat work goes on, its result is not there yet: judge only whether the orders are right."
}

func or(text, otherwise string) string {
	if strings.TrimSpace(text) == "" {
		return otherwise
	}
	return "\n" + text
}

// begin keeps the beginning of the changes, where the list of the files stands.
func begin(changes string) string {
	if utf8.RuneCountInString(changes) <= lines {
		return changes
	}
	return strings.TrimSpace(string([]rune(changes)[:lines])) + "\n[... the rest was left out here: read the rest yourself ...]"
}
