package archconform

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// A coding declaration is only effective in a comment on the first two
// lines, with no code preceding it. UTF-8 is Python's default.
var pyCodingPattern = regexp.MustCompile("#.*?coding[=:][ \t]*([-_.a-zA-Z0-9]+)")

func pyCodingCookie(src string) string {
	for line := 0; line < 2 && src != ""; line++ {
		end := strings.IndexAny(src, "\r\n")
		if end < 0 {
			end = len(src)
		}
		part := strings.TrimLeft(src[:end], " \t\f")
		if part != "" && part[0] != '#' {
			break
		}
		if strings.Contains(part, "coding") {
			if match := pyCodingPattern.FindStringSubmatch(part); match != nil {
				return strings.ReplaceAll(strings.ToLower(match[1]), "_", "-")
			}
		}
		if end == len(src) {
			break
		}
		if src[end] == '\r' && end+1 < len(src) && src[end+1] == '\n' {
			end++
		}
		src = src[end+1:]
	}
	return ""
}

func pySourceText(file, src string) (string, *Finding) {
	begin := pySourceStart(src)
	encoding := pyCodingCookie(src[begin:])
	switch encoding {
	case "", "utf-8", "utf8", "utf-8-sig", "u8", "utf", "cp65001":
		return src, nil
	}
	if begin != 0 {
		return "", &Finding{Kind: KindUnparsed, File: file, Reason: "the Python encoding declaration conflicts with its UTF-8 signature"}
	}
	windows := false
	switch encoding {
	case "ascii", "us-ascii", "646", "ansi-x3.4-1968":
		for i := 0; i < len(src); i++ {
			if src[i] >= utf8.RuneSelf {
				return "", &Finding{Kind: KindUnparsed, File: file, Reason: "non-ASCII bytes in an ASCII Python source"}
			}
		}
		return src, nil
	case "latin-1", "latin1", "latin", "l1", "iso-8859-1", "iso8859-1", "iso88591", "iso-ir-100", "cp819":
	case "cp1252", "windows-1252":
		windows = true
	default:
		return "", &Finding{Kind: KindUnread, File: file, Reason: "unsupported Python source encoding " + pyShort(encoding)}
	}
	text, ok := pySingleByteSource(src, windows)
	if !ok {
		return "", &Finding{Kind: KindUnparsed, File: file, Reason: "an undefined Windows-1252 byte in Python source"}
	}
	return text, nil
}

var pyWindows1252 = [...]rune{
	'€', 0, '‚', 'ƒ', '„', '…', '†', '‡', 'ˆ', '‰', 'Š', '‹', 'Œ', 0, 'Ž', 0,
	0, '‘', '’', '“', '”', '•', '–', '—', '˜', '™', 'š', '›', 'œ', 0, 'ž', 'Ÿ',
}

func pySingleByteSource(src string, windows bool) (string, bool) {
	var out strings.Builder
	out.Grow(len(src))
	for i := 0; i < len(src); i++ {
		c := src[i]
		if c < utf8.RuneSelf {
			out.WriteByte(c)
		} else if windows && c < 0xa0 {
			r := pyWindows1252[c-0x80]
			if r == 0 {
				return "", false
			}
			out.WriteRune(r)
		} else {
			out.WriteRune(rune(c))
		}
	}
	return out.String(), true
}
