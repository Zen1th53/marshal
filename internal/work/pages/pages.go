package pages

import "strings"

// Entry is one entry of a list. Key names it and does not change when the list grows.
type Entry struct{ Key, Text string }

// Most is how long a page gets, in bytes, unless its first entry alone is longer.
const Most = 32 << 10

// After is the page that follows the entry with the key last, or the first page when last is
// empty: at most most entries. next is the key to ask for the page after it, and left how
// many entries come there; next is empty when there are none. found is false when no
// entry has the key last.
func After(all []Entry, last string, most int) (text, next string, left int, found bool) {
	from := 0
	if last != "" {
		for from < len(all) && all[from].Key != last {
			from++
		}
		if from == len(all) {
			return "", "", 0, false
		}
		from++
	}
	var b strings.Builder
	at := from
	for ; at < len(all) && at-from < most; at++ {
		if at > from && b.Len()+len(all[at].Text) > Most {
			break
		}
		b.WriteString(all[at].Text)
	}
	if at < len(all) {
		next, left = all[at-1].Key, len(all)-at
	}
	return b.String(), next, left, true
}
