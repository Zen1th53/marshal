package marshal

import (
	"strings"
	"testing"
)

// A kept wish about the language of the answers outranks Marshal's own rule about it: the engine
// is told the wish, and the rule that stands behind it says that such a wish comes first. This is
// so in a new conversation, in its later messages and for the second model.
func TestKeptLanguageOutranksTheRule(t *testing.T) {
	r, d := beginDuo(t, t.TempDir(), t.TempDir())
	defer r.close()
	p, f := startPage(t, r)
	const wish = "Отвечай пользователю по-русски и заканчивай словом «готово»."
	p.do("memory", "propose", map[string]any{"title": "Ответы: коротко, по-русски", "body": wish, "kind": "preference"})
	one := p.until("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
	p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
	f = p.until("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	f = p.addSecond(f)
	for turn := 1; turn <= 2; turn++ {
		p.say(f, "Which files are here?")
		f, _ = p.both("both replies", turn)
		for _, engine := range []string{"claude", "codex"} {
			text := d.last(t, engine).text
			at := strings.Index(text, wish)
			rule := strings.LastIndex(text, "Answer in the language")
			if turn == 1 && (at < 0 || at > rule) {
				t.Errorf("%s is not told the wish before the rule: %q", engine, text)
			}
			if rule < 0 || !strings.Contains(text[rule:], "kept language preference") || !strings.Contains(text[rule:], "even when the message uses another language") {
				t.Errorf("message %d to %s: the rule does not leave the wish its place: %q", turn, engine, text)
			}
		}
	}
}
