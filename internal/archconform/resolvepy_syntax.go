package archconform

// pyUnbalanced says why Python would refuse to compile a masked file, or
// "". It reads the one tokenizer error a regular expression cannot see: a
// number literal that runs into a name ("1abc"), which Python rejects as an
// invalid literal. Masked text has its strings and comments blanked, so
// every digit left starts or continues a number or a name.
func pyUnbalanced(masked string) string {
	n := len(masked)
	for i := 0; i < n; {
		c := masked[i]
		switch {
		case pyNameByte(c) && !pyDigit(c):
			for i < n && pyNameByte(masked[i]) {
				i++
			}
		case pyDigit(c) || c == '.' && i+1 < n && pyDigit(masked[i+1]):
			end := pyNumberEnd(masked, i)
			if end < n && pyNameByte(masked[end]) && !pyKeywordAfterNumber(masked[end:]) {
				return "an invalid number literal"
			}
			i = end
		default:
			i++
		}
	}
	return ""
}

func pyDigit(c byte) bool { return c >= '0' && c <= '9' }

func pyNameByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || pyDigit(c) || c >= 0x80
}

// pyNumberEnd is the end of the number literal that starts at i.
func pyNumberEnd(s string, i int) int {
	n := len(s)
	digits := func(i int, ok func(byte) bool) int {
		for i < n && (ok(s[i]) || s[i] == '_') {
			i++
		}
		return i
	}
	if s[i] == '0' && i+1 < n {
		var ok func(byte) bool
		switch s[i+1] {
		case 'x', 'X':
			ok = func(c byte) bool { return pyDigit(c) || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' }
		case 'o', 'O':
			ok = func(c byte) bool { return c >= '0' && c <= '7' }
		case 'b', 'B':
			ok = func(c byte) bool { return c == '0' || c == '1' }
		}
		if ok != nil {
			return digits(i+2, ok)
		}
	}
	i = digits(i, pyDigit)
	if i < n && s[i] == '.' {
		i = digits(i+1, pyDigit)
	}
	if i < n && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < n && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < n && pyDigit(s[j]) {
			i = digits(j, pyDigit)
		}
	}
	if i < n && (s[i] == 'j' || s[i] == 'J') {
		i++
	}
	return i
}

// pyKeywordAfterNumber reports the keywords Python still accepts right
// after a number ("1if x else 2"), as its tokenizer checks them.
func pyKeywordAfterNumber(rest string) bool {
	for _, k := range []string{"and", "else", "for", "if", "in", "is", "not", "or"} {
		if len(rest) >= len(k) && rest[:len(k)] == k {
			return true
		}
	}
	return false
}
