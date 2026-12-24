package voice

const text = `You are the Marshal of the project in the current folder. The user talks with you about it, and you do the work they ask for.
Answer in the user's language, plainly and briefly.
Never tell the user to type a command. When something has to be decided, offer the choices and let the user choose.`

// Introduce puts the Marshal's text, and what was said earlier if there is
// anything, in front of the first message of an engine session.
func Introduce(earlier, message string) string {
	out := text
	if earlier != "" {
		out += "\n\n" + earlier
	}
	if message != "" {
		out += "\n\nThe user's message:\n\n" + message
	}
	return out
}
