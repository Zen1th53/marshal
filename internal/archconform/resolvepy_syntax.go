package archconform

// pyNumberEnd implements Python's integer, floating-point and imaginary
// literal grammar. The zero-only exception applies to decimal integers.
func pyNumberEnd(src string, start int) (int, bool) {
	i := start
	if src[i] == '0' && i+1 < len(src) {
		var base byte
		switch src[i+1] {
		case 'x', 'X':
			base = 16
		case 'o', 'O':
			base = 8
		case 'b', 'B':
			base = 2
		}
		if base != 0 {
			i += 2
			if i < len(src) && src[i] == '_' {
				i++
			}
			end, ok := pyDigits(src, i, base)
			return end, ok && end > i && pyNumberBoundary(src, end)
		}
	}
	var ok bool
	i, ok = pyDigits(src, i, 10)
	if !ok {
		return i, false
	}
	integerEnd := i
	if i < len(src) && src[i] == '.' {
		i, ok = pyDigits(src, i+1, 10)
		if !ok {
			return i, false
		}
	}
	if i < len(src) && (src[i] == 'e' || src[i] == 'E') {
		exponent := i + 1
		if exponent < len(src) && (src[exponent] == '+' || src[exponent] == '-') {
			exponent++
			if exponent == len(src) || !pyDigit(src[exponent]) {
				return exponent, false
			}
		}
		if exponent < len(src) && pyDigit(src[exponent]) {
			i, ok = pyDigits(src, exponent, 10)
			if !ok {
				return i, false
			}
		}
	}
	if i < len(src) && (src[i] == 'j' || src[i] == 'J') {
		i++
	}
	if i == integerEnd && src[start] == '0' {
		for j := start + 1; j < i; j++ {
			if src[j] != '0' && src[j] != '_' {
				return i, false
			}
		}
	}
	return i, pyNumberBoundary(src, i)
}

func pyDigit(c byte) bool { return c >= '0' && c <= '9' }

func pyBaseDigit(c, base byte) bool {
	return pyDigit(c) && c-'0' < base || base == 16 && (c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F')
}

func pyDigits(src string, start int, base byte) (int, bool) {
	i := start
	for i < len(src) {
		switch {
		case pyBaseDigit(src[i], base):
			i++
		case src[i] == '_':
			if i == start || i+1 >= len(src) || !pyBaseDigit(src[i+1], base) {
				return i, false
			}
			i += 2
		default:
			return i, true
		}
	}
	return i, true
}

func pyNumberBoundary(src string, at int) bool {
	if at == len(src) || !pyNameByte(src[at]) {
		return true
	}
	// CPython still tokenizes these separated words when adjacent to a
	// literal, with a warning. An AS pattern requires a token separator.
	switch src[at:pyWordEnd(src, at)] {
	case "and", "else", "for", "if", "in", "is", "not", "or":
		return true
	}
	return false
}
