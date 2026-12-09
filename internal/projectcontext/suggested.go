package projectcontext

import (
	"strings"
	"unicode"
)

// SuggestedPrefix labels, on the Accept screen, an architecture rule that
// restates a memory record the owner has not confirmed.
const SuggestedPrefix = "Suggested (not confirmed): "

// UnconfirmedRule is a memory record an agent saved that the owner has not
// confirmed: a suggestion, never a project rule by itself.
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
