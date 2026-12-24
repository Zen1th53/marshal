package webboard

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Marshal answers the engine's tool calls with lines and one object that are
// written for the engine. An engine sometimes repeats them in its reply. The
// page shows what they say in words: only the reason stays.
var (
	replyStates  = regexp.MustCompile(`(?s)[ \t]*Task states now: .{0,700}?(?:Do not state a task's merge state from memory\.)`)
	replyReceipt = regexp.MustCompile(`(?:Marshal's receipt:\s*)?(?:Proposal (?:applied|not applied|sent|received|saved)\b[^\n{]*?\s*)?\{\s*"occurrence_id"\s*:`)
	replyLead    = regexp.MustCompile(`Marshal's receipt:\s*Proposal applied\.\s*`)
	replyRefused = regexp.MustCompile(`"state"\s*:\s*"rejected"`)
	replyReason  = regexp.MustCompile(`"reason"\s*:\s*"((?:[^"\\]|\\.)*)`)
)

// plainReply is a reply without these parts. Any other text, also other JSON,
// stays as the engine wrote it.
func plainReply(text string) string {
	if !strings.Contains(text, `"occurrence_id"`) && !strings.Contains(text, "Do not state a task's merge state from memory.") {
		return text
	}
	text = replyStates.ReplaceAllString(text, " ")
	for {
		at := replyReceipt.FindStringIndex(text)
		if at == nil {
			break
		}
		from := at[0] + strings.LastIndex(text[at[0]:at[1]], "{")
		object, rest := text[from:], ""
		var whole json.RawMessage
		read := json.NewDecoder(strings.NewReader(object))
		if read.Decode(&whole) == nil {
			object, rest = object[:read.InputOffset()], object[read.InputOffset():]
		} else if line := strings.IndexByte(object, '\n'); line >= 0 { // it was cut off
			object, rest = object[:line], object[line:]
		}
		reason := receiptReason(object)
		// Half a sentence about work that was taken says nothing beside the
		// engine's own words. Why something was refused stays, also cut off.
		if strings.HasSuffix(reason, "…") && !replyRefused.MatchString(object) && strings.TrimSpace(text[:at[0]]+rest) != "" {
			reason = ""
		}
		text = joinWords(text[:at[0]], reason, rest)
	}
	return strings.TrimSpace(replyLead.ReplaceAllString(text, ""))
}

// receiptReason is why, as a sentence. A receipt that is cut off gives what is
// there of it.
func receiptReason(object string) string {
	m := replyReason.FindStringSubmatch(object)
	if m == nil || m[1] == "" {
		if replyRefused.MatchString(object) {
			return "It was not done."
		}
		return ""
	}
	var reason string
	if json.Unmarshal([]byte(`"`+m[1]+`"`), &reason) != nil {
		reason = m[1]
	}
	reason = strings.TrimSpace(reason)
	if reason != "" && !strings.HasSuffix(reason, ".") && !strings.HasSuffix(reason, "…") {
		reason += "."
	}
	return reason
}

func joinWords(parts ...string) string {
	out := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if out != "" && !strings.HasSuffix(out, "\n") && !strings.HasPrefix(p, "\n") {
			out = strings.TrimRight(out, " ") + " " + strings.TrimLeft(p, " ")
			continue
		}
		if strings.HasPrefix(p, "\n") {
			out = strings.TrimRight(out, " ")
		}
		out += p
	}
	return out
}
