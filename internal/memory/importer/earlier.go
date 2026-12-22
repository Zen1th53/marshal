package importer

import "strings"

// When another provider goes on with a conversation, Marshal puts what was said
// before in front of the first message it sends. The provider then keeps that as
// a part of the message, although nobody wrote it there. The marks tell the two
// apart again, wherever a provider's own history is read.
const (
	earlierBegin = "<marshal-earlier-conversation>"
	earlierEnd   = "</marshal-earlier-conversation>"
)

// WithEarlier puts what was said before in front of a message.
func WithEarlier(earlier, message string) string {
	// Only the two real marks may look like marks.
	earlier = strings.NewReplacer(earlierBegin, "[marshal-earlier-conversation]", earlierEnd, "[/marshal-earlier-conversation]").Replace(earlier)
	return earlierBegin + "\n" + strings.TrimSpace(earlier) + "\n" + earlierEnd + "\n\n" + message
}

// WithoutEarlier is the message as it was written. A text that was cut off
// inside of what came before has nothing left.
func WithoutEarlier(message string) string {
	rest, ok := strings.CutPrefix(strings.TrimLeft(message, " \r\n\t"), earlierBegin)
	if !ok {
		return message
	}
	_, rest, _ = strings.Cut(rest, earlierEnd)
	return strings.TrimLeft(rest, "\r\n")
}

// written is the content of a message by its role: only a user's can have
// something in front of it.
func written(role, content string) string {
	if role == "user" {
		return WithoutEarlier(content)
	}
	return content
}
