package projectcontext

import (
	"regexp"
	"strings"
)

// Older planners sometimes included Marshal's verification workflow in
// a project rule. Only recognize complete clauses with a known subject and
// action. A project's own runtime, sandbox or test requirements still bind.
var marshalCheckDescription = regexp.MustCompile(`(?i)(^|[.;]\s+)(?:the )?(?:` +
	`(?:marshal(?:'s)? )?runtime (?:provides|performs) independent (?:result )?review, clean[- ]sandbox verification(?:,? and integrated conformance)?` +
	`|marshal(?:'s)?(?: runtime)? (?:runs (?:the )?(?:assigned )?checks in a clean sandbox|(?:provides|performs) clean[- ]sandbox verification)` +
	`)(?:[.;](?:\s+|$)|$)`)

// ProjectInvariant returns the project portion for review. Keep the original
// text and index in the accepted contract and its context packet.
func ProjectInvariant(rule string) string {
	if !marshalCheckDescription.MatchString(rule) {
		return rule
	}
	return strings.TrimSpace(marshalCheckDescription.ReplaceAllString(rule, "$1"))
}
