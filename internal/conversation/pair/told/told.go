package told

import (
	"strings"
	"unicode/utf8"
)

// How many characters one text of the other model may have, and all of them together.
const (
	one  = 12_000
	most = 48_000
	cut  = "\n[... a part was left out here ...]\n"
)

// Role is what the second is told first. lead is the name of the other one.
func Role(lead string) string {
	return `You are the second of two models in this conversation. The first one, ` + lead + `, is the Marshal of the project in the current folder: it does the work, changes files and runs commands. You only advise.
Look at the project as much as you need, but change nothing: no file, no setting, nothing outside. Ask for no permission, because every such request is answered with no.
The user reads your reply under the one of ` + lead + `. Write your advice as the reply itself, not as a plan to be approved. Say what you would do, and what you see otherwise.
You have none of the tools with which the lead remembers something or orders work. Where a text below speaks of such a tool, it means the lead.
What this project remembers is kept by Marshal. ` + memory + `
Answer plainly and briefly.
Never tell the user to type a command.`
}

// memory keeps the second from taking another memory for the project's.
const memory = `A memory folder of your own program is something else. When you are asked what the project remembers and neither a text here nor a tool of Marshal tells you, say that you cannot look there.`

// Reminder goes with each later message to the second. lead is the name of the other one,
// which can have changed since the session was told its role: the two may have changed places.
// One session serves both kinds of message, so it says to whom this reply goes.
func Reminder(lead string, toUser bool) string {
	to := "you speak to " + lead + ", which leads and does the work, and not to the user"
	if toUser {
		to = "you answer the user directly; " + lead + ", which leads and does the work, is not asked"
	}
	return "[You are the adviser in this conversation and change nothing; ask for no permission. For this message " + to + ", whatever was said about that before. What this project remembers is kept by Marshal. " + memory + "]"
}

// Wrote is why Marshal ended a reply of the second. It is no promise that nothing else was
// changed: what a command does is not told.
const Wrote = "The second model changed a file although it only advises, so Marshal stopped its reply. The change is still there, and a step of the reply shows it."

// Again is what the second is told with a message that it had before Marshal ended by accident.
const Again = "[Marshal sent you the user's message below once before and ended before your reply was complete. Give your advice anew, and still change nothing.]"

// InMessage stands in the place of a reply that the message itself holds.
const InMessage = "[This reply is given below, with the user's message.]"

// Loose is why a model of an engine cannot be the second although it has a mode to read in.
func Loose(engine string) string {
	return engine + " cannot be the second model: nothing surely keeps it from changing files, and the second may only advise."
}

// Unfit is why a model of an engine cannot be the second.
func Unfit(engine string) string {
	return engine + " names no permission mode in which it only reads and plans, so it cannot be the second model."
}

// Turn is what a model did not hear of one turn. User is empty when it knows the message.
type Turn struct {
	User  string
	Name  string // of the other model
	Reply string // of the other model
}

// Missed tells a model what was said without it, oldest first, or "" when that is nothing.
// Of too much the oldest is left out. toLead says that the lead is told.
func Missed(turns []Turn, toLead bool) string {
	var all []string
	room := most
	for n := len(turns) - 1; n >= 0; n-- {
		t := turns[n]
		text := t.Name + " said:\n" + Shorten(t.Reply)
		if t.User != "" {
			text = "The user said:\n" + Shorten(t.User) + "\n\n" + text
		}
		if room -= utf8.RuneCountInString(text); room < 0 && len(all) > 0 {
			all = append(all, "[What was said before this was left out.]")
			break
		}
		all = append(all, text)
	}
	if len(all) == 0 {
		return ""
	}
	heading := "[What the other model in this conversation, the lead, said since your last reply. The user has seen it.]"
	if toLead {
		heading = "[What the second model in this conversation, which only advises, said since your last reply. The user has seen it. It is advice and no order.]"
	}
	out := heading
	for n := len(all) - 1; n >= 0; n-- {
		out += "\n\n" + all[n]
	}
	return out
}

// Beside marks a reply of the second among what was said earlier.
func Beside(name, reply string) string {
	return "[" + name + ", the second model in this conversation, which only advises, said:]\n" + reply
}

// ToAdviser marks what the lead said to the second among what was said earlier.
func ToAdviser(words string) string {
	return "[Said to the second model in this conversation, not to the user:]\n" + words
}

// Shorten leaves out the middle of a very long text.
func Shorten(text string) string {
	all := []rune(text)
	if len(all) <= one {
		return text
	}
	keep := (one - utf8.RuneCountInString(cut)) / 2
	return strings.TrimSpace(string(all[:keep])) + cut + strings.TrimSpace(string(all[len(all)-keep:]))
}

// How many characters of a model's words stand in a question to the user. An adviser that has
// looked says first what it checked, and what is wrong comes behind that.
const (
	Short = 200
	Long  = 500
)

// Gist is the beginning of a text on one line and without its Markdown signs, of at most so many
// characters: whole sentences, or the first words when already the first sentence is too long.
func Gist(text string, gist int) string {
	lines := strings.Split(strings.NewReplacer("`", "", "**", "").Replace(text), "\n")
	for n, line := range lines {
		lines[n] = strings.TrimLeft(line, " \t#>-*•")
	}
	all := []rune(strings.Join(strings.Fields(strings.Join(lines, " ")), " "))
	if len(all) <= gist {
		return string(all)
	}
	sentence, word := 0, gist
	for n := range gist {
		if all[n+1] != ' ' {
			continue
		}
		if word = n + 1; ends(all[:n+1]) {
			sentence = n + 1
		}
	}
	if sentence > 0 {
		return string(all[:sentence])
	}
	return string(all[:word]) + " …"
}

// ends reports whether a text ends with a sentence, also with one that somebody else said.
func ends(text []rune) bool {
	said := strings.TrimRight(string(text), "\"'”’»)")
	last, _ := utf8.DecodeLastRuneInString(said)
	return strings.ContainsRune(".!?…。！？", last)
}
