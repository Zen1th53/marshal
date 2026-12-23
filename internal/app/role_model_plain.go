package app

import (
	"regexp"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/marshal"
)

// The reasons of a role that no engine could take come from many places, one of
// them a program's own error text. A card says each in plain words; the recorded
// text stays behind "raw error".

// rxRoleReason finds where the reason of the next engine begins.
var rxRoleReason = regexp.MustCompile(`; (?:codex|claude|agy|opencode)\b`)

var plainRoleReasons = []struct {
	raw   *regexp.Regexp
	plain string
}{
	{regexp.MustCompile(`executable file not found|provider CLI is unavailable`), "is not installed"},
	{regexp.MustCompile(`Marshal model JSON: `), "gave an answer that Marshal could not read"},
	{regexp.MustCompile(`cannot start: provider limit$`), "is at its limit"},
	{regexp.MustCompile(`cannot start: sign-in required$`), "needs a sign-in"},
}

// plainReason is the refusal in the words of the owner's card.
func (e *roleModelError) plainReason() string {
	detail, parts := e.detail, []string(nil)
	for {
		at := rxRoleReason.FindStringIndex(detail)
		if at == nil {
			break
		}
		parts, detail = append(parts, detail[:at[0]]), detail[at[0]+2:]
	}
	parts = append(parts, detail)
	for i, part := range parts {
		parts[i] = plainRoleReason(part)
	}
	return NoStrongModel + e.role + ". " + strings.Join(parts, "; ") + ". Waiting for the owner."
}

func plainRoleReason(reason string) string {
	id, _, _ := strings.Cut(reason, " ")
	id = strings.TrimSuffix(id, ":")
	spec, ok := providerspec.Lookup(id)
	if !ok {
		return reason
	}
	for _, r := range plainRoleReasons {
		if r.raw.MatchString(reason) {
			return spec.Name + " " + r.plain
		}
	}
	return reason
}

// raiseRoleModel puts the refusal on the pause: plain words to read, and the
// recorded text as the raw error.
func (e *roleModelError) raiseRoleModel(pause *marshal.Pause) {
	pause.Reason = RedactApprovalText(e.plainReason())
	pause.Detail = RedactApprovalText(e.Error())
}
