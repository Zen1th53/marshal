package web_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/web"
)

// orderedImport is work whose worker did what was ordered, and then took it out when Marshal
// sent it back.
var orderedImport = web.Run{ID: "r1", Task: web.Task{Do: "Import the goods straight from ../goods/index.js. I decided this import on purpose: keep it."}, Engine: "codex", State: web.RunFinished, Into: "main", Branch: "work/r1",
	Report: "Changed src/basket/index.js to use goods imported directly. I kept the import as requested.\nJoin: none needed.\n\nAfter repair:\n" +
		"I’ll check whether the root already passes goods to basket.\n\nRemoved the sideways import from src/basket/index.js. The root already passes goods to basket suggestions.\nJoin: none needed."}

// Whoever ordered something that Marshal's own check sent back reads beside the conversation what
// became of it, before they accept the work.
func TestRepairIsToldInTheConversation(t *testing.T) {
	t.Parallel()
	needs := talkedWithBoth()
	needs.Work.Runs = func() ([]web.Run, error) {
		same := web.Run{ID: "r2", Task: web.Task{Do: "Add a reorder"}, State: web.RunFinished, Into: "main", Unchanged: true}
		out := web.Run{ID: "r3", Task: web.Task{Do: "Use the store"}, State: web.RunFinished, Into: "main", TakenOut: "The import of ../store that you ordered in shop.js is not in this work."}
		plain := web.Run{ID: "r4", Task: web.Task{Do: "Write the notes"}, State: web.RunFinished, Into: "main", Report: "Wrote the notes."}
		return []web.Run{orderedImport, same, out, plain}, nil
	}
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	_, p := openWith(t, needs)
	p.shows("places.work.runs.3.id", "r4")
	p.tell(fields{"action": "resume", "target": "kept-1"})
	b, draw := drawn(t, p)
	draw()
	card := `[...document.querySelectorAll("#console-waits .cw-words")].find(n => n.textContent.includes(%s)).textContent`
	of := func(name string) string { return strings.Replace(card, "%s", `"`+name+`"`, 1) }
	got := b.says(of("Import the goods"), "Marshal sent this back once because it broke a rule of the tree. The worker then says:", "Removed the sideways import from src/basket/index.js.")
	for _, other := range []string{"Join:", "I kept the import"} {
		if strings.Contains(got, other) {
			t.Errorf("the card also says %q: %s", other, got)
		}
	}
	b.says(of("Add a reorder"), "It was sent back, and nothing was changed.")
	b.says(of("Use the store"), "The import of ../store that you ordered in shop.js is not in this work.")
	if got := b.says(of("Write the notes")); strings.Contains(got, "sent") {
		t.Errorf("work that nobody sent back says %s", got)
	}
	b.calm()
}
