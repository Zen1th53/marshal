package link

import (
	"strings"
	"testing"
)

func TestKeyOfALink(t *testing.T) {
	key := strings.Repeat("aB3_-", 9)[:43]
	whole := "http://127.0.0.1:8080/?t=" + key
	for text, want := range map[string]string{
		"open " + whole + " now\nnext":         "open http://127.0.0.1:8080/?t=[removed] now\nnext",
		"cut http://localhost:1/?t=" + key[:9]: "cut http://localhost:1/?t=[removed]",
		"/?t=" + key:                           "/?t=[removed]",
		"https://example.test/?t=12 and a?\nb": "https://example.test/?t=12 and a?\nb",
		"one\n" + whole + "\n\ntwo\nthree":     "one\nhttp://127.0.0.1:8080/?t=[removed]\n\ntwo\nthree",
	} {
		if got := Text(text, "[removed]"); got != want {
			t.Errorf("%q became %q", text, got)
		}
	}
	for at := 1; at < len(whole); at++ {
		for _, end := range []string{"\n", "  │\n│ ", `\n`} {
			got := Text("a\n"+whole[:at]+end+whole[at:]+" b\nc", "[removed]")
			if !strings.HasPrefix(got, "a\n") || !strings.HasSuffix(got, " b\nc") || strings.Contains(got, key[33:]) || strings.Contains(got, key[:10]) {
				t.Errorf("broken at %d: %q", at, got)
			}
		}
	}
}
