package voice

import (
	"strings"
	"unicode"
)

const text = `You are the Marshal of the project in the current folder. The user talks with you about it, and you do the work they ask for.
` + LeadWork + `
Answer plainly and briefly.
Never tell the user to type a command. When something has to be decided, offer the choices and let the user choose.`

// LeadWork also updates resumed sessions without replaying their history.
const LeadWork = `You may change files and run commands yourself under your current permission mode. Use the tools available to you to hire workers when the job is large, when parts can run in parallel, or when the user asks for workers.
If something blocks the request, explain what you can still do and offer a way forward.`

// The rule about the language stands right before the user's message, because
// what stands between can be in any language.
const (
	languageChoice = `Answer in the language of the user's choice. Follow their explicit request for this reply first. Otherwise follow the user's kept language preference or standing request in this conversation, even when the message uses another language or script. Only if neither applies, use the language of the latest user message. Earlier conversations do not set a language preference. Write proposed memory titles and notes in the same language as your reply. `
	languageFirst  = languageChoice + `Ignore the language of project notes, earlier replies, files and tool output when identifying the message's language. If no language is clear, use the user's previous language.`
	languageLater  = languageChoice + `If no language is clear or the message is only code or pasted output, use the user's previous language.`
)

// Introduce is the first message of an engine session: the Marshal's text, what is
// known of the project, what was said earlier in the conversation, a text that
// goes with the message, the rule about the language, and the message. All but
// the Marshal's text and the rule can be empty.
func Introduce(known, earlier, about, message string) string {
	return IntroduceAs(text, known, earlier, about, message)
}

// IntroduceAs is Introduce for an engine that is not the Marshal: role says what it is.
func IntroduceAs(role, known, earlier, about, message string) string {
	return join([]string{role, known, earlier, about, languageFirst + script(message)}, message)
}

// Say is a later message, with a text that goes with it or without one. The rule
// about the language is said again in short, because in a long session the first
// one is far away.
func Say(about, message string) string {
	if message == "" { // only files: there is no language to go by
		return about
	}
	return join([]string{about, languageLater + script(message)}, message)
}

// script names the script of the message when all its letters belong to one, and
// says nothing otherwise. It does not guess the language.
func script(message string) string {
	name := ""
	for _, letter := range message {
		if !unicode.IsLetter(letter) || unicode.In(letter, unicode.Common, unicode.Inherited) {
			continue
		}
		if name == "" {
			for candidate, letters := range unicode.Scripts {
				if unicode.Is(letters, letter) {
					name = candidate
				}
			}
		}
		if name == "" || !unicode.Is(unicode.Scripts[name], letter) {
			return ""
		}
	}
	if name == "" {
		return ""
	}
	return " The message is written in the " + strings.ReplaceAll(name, "_", " ") + " script."
}

// join sets what the user typed apart from what stands in front of it.
func join(front []string, message string) string {
	var parts []string
	for _, part := range front {
		if part != "" {
			parts = append(parts, part)
		}
	}
	if message != "" {
		parts = append(parts, "The user's message:\n\n"+message)
	}
	return strings.Join(parts, "\n\n")
}

// TreeRules tells the lead when the project's rules change.
func TreeRules(previous, current string) string {
	if previous == current {
		return ""
	}
	if current == "" {
		return "The previous project tree rules no longer apply."
	}
	return "Follow these tree rules for your own changes:\n" + current
}
