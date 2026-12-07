package usage

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// maskLongLocal is the shortest local part that keeps maskKeepLong
// characters; a shorter one keeps maskKeepShort.
const (
	maskLongLocal  = 5
	maskKeepLong   = 3
	maskKeepShort  = 1
	maskDomainCap  = 64
	planLabelRunes = 32
)

// MaskEmail is email half-masked for display: the first 3 characters of
// the local part (1 when the local part has 4 or fewer), "…", then the
// whole domain in lower case. Anything that is not exactly one non-empty
// local part, one "@" and a non-empty domain gives "" — never the input.
func MaskEmail(email string) string {
	email = strings.TrimSpace(email)
	if !utf8.ValidString(email) || strings.Count(email, "@") != 1 {
		return ""
	}
	local, domain, _ := strings.Cut(email, "@")
	local, domain = printable(strings.ToLower(local), 0), printable(strings.ToLower(domain), maskDomainCap)
	n := utf8.RuneCountInString(local)
	if n == 0 || domain == "" {
		return ""
	}
	keep := maskKeepShort
	if n >= maskLongLocal {
		keep = maskKeepLong
	}
	return string([]rune(local)[:keep]) + "…@" + domain
}

// printable is s without control, format or space characters, at most max
// runes (no cap when max is 0).
func printable(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.IsSpace(r) {
			continue
		}
		if max > 0 && n >= max {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// PlanLabel is a provider's raw plan value as a display label: only
// letters, digits, spaces and dashes kept, "_" read as a space, at most 32
// runes, the first letter upper case ("team" is "Team",
// "self_serve_business_prolite" is "Self serve business prolite"). A Claude
// organizationType loses its "claude_" prefix ("claude_max" is "Max"). No
// value is looked up or guessed; "" and "unknown" give "".
func PlanLabel(provider, raw string) string {
	raw = strings.TrimSpace(raw)
	if provider == "claude" && len(raw) > len("claude_") && strings.EqualFold(raw[:len("claude_")], "claude_") {
		raw = raw[len("claude_"):]
	}
	label := sanitizePlan(raw)
	if label == "" || strings.EqualFold(label, "unknown") {
		return ""
	}
	r, size := utf8.DecodeRuneInString(label)
	return string(unicode.ToUpper(r)) + label[size:]
}

// sanitizePlan keeps [A-Za-z0-9 _-] of raw, reads "_" as a space, collapses
// spaces and caps the result at 32 runes.
func sanitizePlan(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-':
			b.WriteRune(r)
		case r == '_' || r == ' ':
			b.WriteByte(' ')
		}
	}
	label := strings.Join(strings.Fields(b.String()), " ")
	if len(label) > planLabelRunes {
		label = strings.TrimSpace(label[:planLabelRunes])
	}
	return label
}

// planCand is one source's plan and when that source was written. A
// candidate with a date but no plan still counts: it says the plan an older
// source named is no longer current (an expired id_token).
type planCand struct {
	plan string
	at   time.Time
}

// pickPlan is the plan of the newest-dated candidate; of equal dates the
// first given wins. A candidate with neither plan nor date is skipped.
func pickPlan(cands ...planCand) (string, time.Time) {
	var best planCand
	found := false
	for _, c := range cands {
		if c.plan == "" && c.at.IsZero() {
			continue
		}
		if !found || c.at.After(best.at) {
			best, found = c, true
		}
	}
	if best.plan == "" {
		return "", time.Time{}
	}
	return best.plan, best.at
}

// DispatchQuota is provider's quota for the account its workers use: the
// one with Account "", else the first for provider.
func DispatchQuota(qs []Quota, provider string) (Quota, bool) {
	var first Quota
	found := false
	for _, q := range qs {
		if q.Provider != provider {
			continue
		}
		if q.Account == "" {
			return q, true
		}
		if !found {
			first, found = q, true
		}
	}
	return first, found
}

// DispatchQuotas is qs without the extra accounts (Account != ""): the
// accounts dispatch runs with. A provider with no "" account keeps its
// first one.
func DispatchQuotas(qs []Quota) []Quota {
	var out []Quota
	seen := map[string]bool{}
	for _, q := range qs {
		if seen[q.Provider] {
			continue
		}
		d, _ := DispatchQuota(qs, q.Provider)
		seen[q.Provider] = true
		out = append(out, d)
	}
	return out
}
