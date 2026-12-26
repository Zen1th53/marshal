package signals

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPlainTitleAndNotice(t *testing.T) {
	for _, encode := range []func(string) string{Title, Notice} {
		text := encode("Ўзбекча\u202e\x1b\a Привет " + strings.Repeat("🙂", 100))
		if !utf8.ValidString(text) || !strings.HasSuffix(text, "\a") || strings.ContainsAny(text[1:len(text)-1], "\a\x1b\u202e") || !strings.Contains(text, "Ўзбекча Привет") {
			t.Fatal("unsafe terminal message")
		}
	}
}
