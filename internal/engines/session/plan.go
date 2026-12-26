package session

import (
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/engines/session/mask"
)

// plan is the plan that a call asks a yes for, as the engine wrote it: Markdown, line by
// line. Where its file lies is left out.
func (o *tool) plan(shown []change) string {
	text := o.text("plan")
	for _, c := range shown {
		text = first(text, c.text())
	}
	return strings.TrimSpace(visible(mask.Secrets(text)))
}

// planRequest is the question for a yes to a plan. Under its first line stands the plan
// in plain lines, for a window that does not draw Markdown.
func planRequest(engine, plan string) string {
	if plan == "" {
		return engine + " has finished its plan and wants to begin. It does not show the plan here."
	}
	return engine + " wants to go on with this plan:\n" + withoutMarks(plan)
}

var (
	heading = regexp.MustCompile(`^#{1,6}\s+(.*?)(\s+#+)?$`)
	bullet  = regexp.MustCompile(`^(\s*)[-*+]\s+`)
	strong  = regexp.MustCompile(`(^|[\s(])\*\*(\S|\S[^*]*\S)\*\*`)
	code    = regexp.MustCompile("`([^`]+)`")
)

// withoutMarks takes the marks of Markdown out of a text. Its words, its lines and what
// stands in blocks of code stay as they are.
func withoutMarks(text string) string {
	var out []string
	block := false
	for line := range strings.SplitSeq(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			block = !block
			continue
		}
		if !block {
			if found := heading.FindStringSubmatch(line); found != nil {
				line = found[1]
			}
			line = bullet.ReplaceAllString(line, "$1• ")
			line = strong.ReplaceAllString(line, "$1$2")
			line = code.ReplaceAllString(line, "$1")
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}
