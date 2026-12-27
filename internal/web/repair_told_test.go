package web_test

import (
	"context"
	"strings"
	"testing"
	"time"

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
	const takenOut = "Marshal sent this work back once: shop.js, line 1 points sideways to store. That is not in the work any more. If you ordered it, send the work back and say so."
	sent := make(chan string, 1)
	needs := talkedWithBoth()
	stays := orderedImport
	const finding = "src/basket/orders.js, line 2: basket points sideways to orders."
	stays.ID, stays.Task, stays.Why = "r5", web.Task{Do: "Leave the orders import"}, takenOut
	stays.Tree = &web.TreeCheck{Refused: true, First: finding, Findings: []web.TreeFinding{{Text: finding}}}
	needs.Work.FixTree = func(context.Context, string, string, string) <-chan web.WorkEvent { return nil }
	needs.Work.Decline = func(context.Context, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	needs.Work.Runs = func() ([]web.Run, error) {
		same := web.Run{ID: "r2", Task: web.Task{Do: "Add a reorder"}, State: web.RunFinished, Into: "main", Unchanged: true}
		out := web.Run{ID: "r3", Task: web.Task{Do: "Use the store"}, State: web.RunFinished, Into: "main", Why: takenOut, Report: orderedImport.Report}
		plain := web.Run{ID: "r4", Task: web.Task{Do: "Write the notes"}, State: web.RunFinished, Into: "main", Report: "Wrote the notes."}
		return []web.Run{orderedImport, same, out, plain, stays}, nil
	}
	needs.Work.Accept = func(context.Context, string, string, string) (web.Delivery, error) { return web.Delivery{}, nil }
	needs.Work.GoOn = func(ctx context.Context, run, note string, _ web.WorkWith) <-chan web.WorkEvent {
		sent <- run + " " + note
		end := make(chan web.WorkEvent)
		context.AfterFunc(ctx, func() { close(end) })
		return end
	}
	_, p := openWith(t, needs)
	p.shows("places.work.runs.3.id", "r4")
	p.tell(fields{"action": "resume", "target": "kept-1"})
	b, draw := drawn(t, p)
	draw()
	card := `[...document.querySelectorAll("#console-waits .cw-words")].find(n => n.textContent.includes(%s)).textContent`
	of := func(name string) string { return strings.Replace(card, "%s", `"`+name+`"`, 1) }
	got := b.says(of("Import the goods"), "After it was sent back the worker says:", "Removed the sideways import from src/basket/index.js.")
	for _, other := range []string{"Join:", "I kept the import"} {
		if strings.Contains(got, other) {
			t.Errorf("the card also says %q: %s", other, got)
		}
	}
	b.says(of("Add a reorder"), "It was sent back, and nothing was changed.")
	if got := b.says(of("Use the store"), takenOut); strings.Contains(got, "the worker says") {
		t.Errorf("it is told twice: %s", got)
	}
	b.says(of("Use the store")+` + "|" + [...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("Use the store")).textContent`, "Send it back")
	if got := b.says(of("Write the notes")); strings.Contains(got, "sent") {
		t.Errorf("work that nobody sent back says %s", got)
	}
	// What still breaks a rule is asked first and once: then the rest is short, and the worker's words stay in Tasks.
	got = b.says(of("Leave the orders import"), finding, takenOut)
	if strings.Count(got, finding) != 1 || strings.Index(got, finding) > strings.Index(got, takenOut) || strings.Contains(got, "the worker says") {
		t.Errorf("the card with the choices says %s", got)
	}
	b.says(`[...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("Leave the orders import")).textContent`, "Accept", "Fix again", "Decline")
	b.run(`globalThis.card = [...document.querySelectorAll("#console-waits li")].find(n => n.textContent.includes("Import the goods"));
	  card.querySelector("input").value = "Keep it, also when a check complains."; press(card, "Send it back, I ordered it")`)
	select {
	case got := <-sent:
		if got != "r1 I ordered what was taken out when this work was sent back. Put it back and leave it in. Keep it, also when a check complains." {
			t.Errorf("went back as %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Error("it was not sent back")
	}
	b.calm()
}
