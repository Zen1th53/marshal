package voice

import "strings"

const text = `You are the Marshal of the project in the current folder. The user talks with you about it, and you do the work they ask for.
Answer in the user's language, plainly and briefly.
Never tell the user to type a command. When something has to be decided, offer the choices and let the user choose.`

// Introduce is the first message of an engine session: the Marshal's text, what is
// known of the project, what was said earlier in the conversation, a text that
// goes with the message, and the message. All but the first can be empty.
func Introduce(known, earlier, about, message string) string {
	return join([]string{text, known, earlier, about}, message)
}

// Say is a later message, with a text that goes with it or without one.
func Say(about, message string) string {
	if about == "" {
		return message
	}
	return join([]string{about}, message)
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
