package voice

import (
	"strings"
	"unicode"
)

const text = `You are the Marshal of the project in the current folder. The user talks with you about it, and you do the work they ask for.
Answer plainly and briefly.
Never tell the user to type a command. When something has to be decided, offer the choices and let the user choose.`

// The rule about the language stands right before the user's message, because
// what stands between can be in any language.
const (
	languageFirst = `Answer in the language of the user's latest message. See which language that message is written in, and write everything the user reads in that language. The language of the text above, of earlier replies, of files and of tool output does not count. If the user asks for another language, use that one. If the latest message shows no language, stay with the language the user wrote in before.`
	languageLater = `Answer in the language of this message, unless the user asked for another one. If it shows none, or is only code or pasted output, stay with the language the user wrote in before.`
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
