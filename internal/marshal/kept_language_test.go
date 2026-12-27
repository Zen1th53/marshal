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

// A worker, its reviewer and the one who plans are told the same wish, although their orders are in
// another language and speak of something else.
func TestKeptLanguageReachesTheWork(t *testing.T) {
	w := keptAsTree(t)
	const wish = "Отвечай по-русски и заканчивай словом «готово»."
	propose := func(kind, title, body string) {
		w.p.do("memory", "propose", map[string]any{"title": title, "body": body, "kind": kind})
		one := w.p.shows("the proposal", func(f frame) bool { return len(f.Places.Memory.Waiting) == 1 }).Places.Memory.Waiting[0]
		w.p.do("memory", "choose", map[string]any{"id": one.ID, "choice": one.Choices[0].ID})
		w.p.shows("the decision", func(f frame) bool { return len(f.Places.Memory.Waiting) == 0 })
	}
	propose("preference", "Ответы: коротко", wish)
	propose("fact", "The till", "Harbour opens at noon.")
	order := w.at("screens")
	order["action"], order["words"] = "order", "Add a counter"
	if got := w.p.ask("/api/do", order); got["status"] != "done" {
		t.Fatalf("%v", got)
	}
	k := w.run("the work", "counter", finished)
	w.reviewed(k)
	w.p.do("work", "plan", map[string]any{"text": "Add a card payment"})
	for _, words := range []string{"The task:", "You review the work of somebody else.", "You plan work."} {
		text := ""
		soonTrue(t, "the message with "+words, func() bool { text = w.heard.message(words); return text != "" })
		if !strings.Contains(text, wish) || strings.Contains(text, "Write to the user in English") {
			t.Errorf("%s does not tell the wish: %q", words, text)
		}
		if strings.Contains(text, "wishes of the user: “The till") {
			t.Errorf("%s calls a fact a wish: %q", words, text)
		}
	}
}
