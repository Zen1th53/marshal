package projectcontext

import (
	"strings"
	"unicode"
)

// SuggestedPrefix labels, on the Accept screen, an architecture rule that
// restates a memory record the owner has not confirmed.
const SuggestedPrefix = "Suggested (not confirmed): "

// Rule marks, as the Accept screen lists them: a confirmed rule restates a
// memory record the owner confirmed and binds through it; a binding rule is
// the architecture's own and restates no confirmed record; a suggested one
// restates a memory record the owner has not confirmed and does not bind.
const (
	RuleConfirmed = "confirmed"
	RuleBinding   = "binding"
	RuleSuggested = "suggested"
)

// ConfirmedRulesKey names, in an architecture built from a contract, the list
// of its rules that are confirmed (RuleConfirmed), each exactly as its
// constraint is written. It is absent when no rule is confirmed.
const ConfirmedRulesKey = "confirmed_constraints"

// RuleStatus reads one rule as a review lists it: the rule's own text and its
// mark. A rule that carries SuggestedPrefix is suggested; any other is
// confirmed when confirmed lists its text, and binding otherwise.
func RuleStatus(shown string, confirmed ...string) (text, status string) {
	if rest, ok := strings.CutPrefix(shown, SuggestedPrefix); ok {
		return rest, RuleSuggested
	}
	for _, rule := range confirmed {
		if rule == shown {
			return shown, RuleConfirmed
		}
	}
	return shown, RuleBinding
}

// UnconfirmedRule is a memory record an agent saved that the owner has not
// confirmed: a suggestion, never a project rule by itself. RestatedInvariants
// reads a confirmed record through the same shape.
type UnconfirmedRule struct {
	ID, Title, Body string
}

var ruleStopwords = map[string]bool{"the": true, "and": true, "are": true, "has": true, "have": true, "for": true, "with": true, "must": true, "should": true, "all": true, "any": true, "its": true, "this": true, "that": true}

func ruleWords(text string) map[string]bool {
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' }) {
		if len(w) >= 3 && !ruleStopwords[w] {
			words[w] = true
		}
	}
	return words
}

// SuggestedInvariants are the contract invariants, by index, that restate a
// memory record the owner has not confirmed, with that record's ID. A
// record is not binding just because it exists: such an invariant is carried
// as suggested, shown as such for review and not enforced by the final check,
// until the owner confirms the record. An invariant matches a record when at
// least 80% of its significant words (three or more) appear in the record.
func SuggestedInvariants(invariants []string, unconfirmed []UnconfirmedRule) map[int]string {
	return RestatedInvariants(invariants, unconfirmed)
}

// RestatedInvariants are the invariants, by index, that restate one of the
// given memory records, with that record's ID, by the match SuggestedInvariants
// describes. Given the records the owner confirmed, it names the rules a
// confirmation makes binding.
func RestatedInvariants(invariants []string, unconfirmed []UnconfirmedRule) map[int]string {
	out := map[int]string{}
	if len(unconfirmed) == 0 {
		return out
	}
	records := make([]map[string]bool, len(unconfirmed))
	for i, r := range unconfirmed {
		records[i] = ruleWords(r.Title + " " + r.Body)
	}
	for i, text := range invariants {
		words := ruleWords(text)
		if len(words) < 3 {
			continue
		}
		for j, record := range records {
			hit := 0
			for w := range words {
				if record[w] {
					hit++
				}
			}
			if hit*5 >= len(words)*4 {
				out[i] = unconfirmed[j].ID
				break
			}
		}
	}
	return out
}
