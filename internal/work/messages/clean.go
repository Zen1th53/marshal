package messages

import (
	"regexp"
	"strings"
)

// The names of tools that write code, each with the words that may follow it, such as
// those of a model.
const (
	tool = `(?:claude|anthropic|chatgpt|openai|codex|gpt|gemini|antigravity|(?:github )?copilot|cursor|devin|aider|opencode|windsurf|(?:an? )?(?:ai|llm))`
	who  = tool + `(?:[ \-]*(?:code|cli|ai|agent|assistant|assist|integration|connector|codex|chatgpt|haiku|sonnet|opus|fable|astra|pro|flash|mini|max|v?\d[\w.]*|\([^()]*\)))*(?:\[bot\])?`
)

var (
	// "Co-Authored-By: name <address>", and the like of it such as "Generated-by".
	trailer = regexp.MustCompile(`(?i)^[a-z][a-z-]*-by\s*:\s*(.*)$`)
	named   = regexp.MustCompile(`(?i)^` + who + `$`)
	// Names that people have too. Alone they count only without an address of a person.
	human  = regexp.MustCompile(`(?i)^(?:claude|devin)$`)
	vendor = regexp.MustCompile(`(?i)@(?:[\w-]+\.)*(?:anthropic\.com|claude\.ai|claude\.com|openai\.com|chatgpt\.com|google\.com|cursor\.com|cursor\.sh|devin\.ai|cognition\.ai)$`)
	nobody = regexp.MustCompile(`(?i)^(?:no-?reply|do-?not-?reply)\b`)

	made = `(?:(?:this (?:commit|change|code|message|pull request) )?(?:was |is )?|(?:partly |fully |automatically |auto-?))?(?:generated|created|made|written|authored|co-?authored|implemented|assisted|produced) (?:with|by|using|via) `
	// A whole line such as "Generated with Claude Code (address)".
	generated = regexp.MustCompile(`(?i)^` + made + `(?:the help of )?` + who + `(?: (?:and|via|on) .*)?(?:\s*[(<]?https?://\S+)?[\s.!*_)]*$`)
	byRobot   = regexp.MustCompile(`(?i)^` + made)

	// A whole line that is a link to a session or to the page of a tool.
	session = regexp.MustCompile(`(?i)^(?:[\w -]{1,40}:\s*)?[<(]?https?://(?:www\.)?(?:claude\.ai/|claude\.com/(?:claude-code|code|share)|chatgpt\.com/|chat\.openai\.com/|gemini\.google\.com/|app\.devin\.ai/)\S*$|` +
		`^(?:[a-z]+-)*session(?:-id)?\s*:\s*(?:session_\w+|[0-9a-f][0-9a-f-]{15,})$`)

	link = regexp.MustCompile(`\[([^\[\]]*)\]\([^()]*\)`)
)

const robot = "🤖"

// Clean takes out of a commit's message what says that a tool wrote it: a co-author that
// is a tool, "Generated with" and the like, the sign of a robot before a line, and a link
// to a session. Only whole lines go. A person among the authors stays. A message without
// such a thing comes back as it was, and one that has nothing else comes back empty.
func Clean(message string) string {
	var kept []string
	changed := false
	for _, line := range strings.Split(message, "\n") {
		text := strings.TrimSpace(line)
		signed := strings.HasPrefix(text, robot)
		if signed {
			text = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(text, robot), "\ufe0f"))
		}
		if says(text, signed) || signed && text == "" {
			changed = true
			// Nor does the empty line before it stay twice.
			for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
				kept = kept[:len(kept)-1]
			}
			kept = append(kept, "")
			continue
		}
		if signed {
			line, changed = text, true
		}
		if changed && text == "" && (len(kept) == 0 || kept[len(kept)-1] == "") {
			continue
		}
		kept = append(kept, line)
	}
	if !changed {
		return message
	}
	for len(kept) > 0 && strings.Trim(kept[len(kept)-1], "- \t\r") == "" { // also the rule over a footer
		kept = kept[:len(kept)-1]
	}
	for len(kept) > 0 && strings.TrimSpace(kept[0]) == "" {
		kept = kept[1:]
	}
	if len(kept) == 0 {
		return ""
	}
	clean := strings.Join(kept, "\n")
	if strings.HasSuffix(message, "\n") {
		clean += "\n"
	}
	return clean
}

// says reports whether a line says that a tool wrote the commit.
func says(line string, signed bool) bool {
	line = strings.Trim(link.ReplaceAllString(line, "$1"), "*_ ")
	if found := trailer.FindStringSubmatch(line); found != nil {
		return isTool(found[1])
	}
	return generated.MatchString(line) || signed && byRobot.MatchString(line) || session.MatchString(line)
}

// isTool reports whether "name <address>" is a tool and not a person.
func isTool(author string) bool {
	name, address, _ := strings.Cut(author, "<")
	name = strings.Trim(name, " \t\"'")
	address, _, _ = strings.Cut(address, ">")
	address = strings.TrimSpace(address)
	ofVendor := vendor.MatchString(address)
	switch {
	case ofVendor && nobody.MatchString(address):
		return true
	case !named.MatchString(name):
		return false
	}
	return ofVendor || address == "" || !human.MatchString(name)
}
