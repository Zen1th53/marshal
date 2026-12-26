package voice

import (
	"strings"
	"testing"
)

// The rule about the language stands right before each message, and names the
// message's script only when there is one.
func TestLanguageRuleStandsBeforeEveryMessage(t *testing.T) {
	const label = "\n\nThe user's message:\n\n"
	for _, c := range []struct{ message, script string }{
		{"Run the tests, please!", " The message is written in the Latin script."},
		{"Запусти тесты.", " The message is written in the Cyrillic script."},
		{"Create a file named файл", ""},
		{"1 + 1 = ?", ""},
	} {
		first := Introduce("Known.", "Earlier.", "About.", c.message)
		if want := "About.\n\n" + languageFirst + c.script + label + c.message; !strings.HasSuffix(first, want) {
			t.Errorf("first message:\n%s", first)
		}
		if got, want := Say("", c.message), languageLater+c.script+label+c.message; got != want {
			t.Errorf("later message:\n%s", got)
		}
	}
	if got := Say("", ""); got != "" {
		t.Errorf("only files: %q", got)
	}
}
