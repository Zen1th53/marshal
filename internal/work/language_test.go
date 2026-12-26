//go:build external

package work

import (
	"context"
	"strings"
	"testing"
)

// Whoever works for an order is told its language, near the start and at the very
// end, also when the plan and an earlier report are in another one.
func TestLanguageOfTheOrder(t *testing.T) {
	b, ctx := newBench(t), context.Background()
	s := b.scripted(func(folder, text string, _ <-chan struct{}) string {
		switch {
		case strings.HasPrefix(text, "You plan"):
			return "Task: Добавь счёт\nHead: count\nDo: Добавь метод в магазин"
		case strings.HasPrefix(text, "You review"):
			return "No findings."
		}
		put(t, folder, "a.txt", text[:200])
		return "Готово."
	})
	b.needs.Known = func(string) string { return "что-то" }
	b.read(b.Plan(ctx, PlanOrder{Text: "Add a method that counts, with a test."}))
	tasks, _ := b.Tasks()
	if err := b.Arrange(tasks[0].ID, nil, []string{"a.txt"}); err != nil { // it keeps the language
		t.Fatal(err)
	}
	first := b.read(b.Build(ctx, BuildOrder{Task: tasks[0]})).Job
	b.read(b.Review(ctx, ReviewOrder{Run: first}))
	b.read(b.Rework(ctx, ReworkOrder{Run: first, Note: "Shorter"}))
	if len(s.told) != 4 {
		t.Fatalf("%d messages", len(s.told))
	}
	for _, text := range s.told {
		if !strings.Contains(text, "Write to the user in English, the language of the user's order.") || !strings.HasSuffix(text, "\n\n(Write to the user in English.)") {
			t.Errorf("the language is not named: %s", text)
		}
	}

	// A task that nobody planned speaks for itself, and is not named when that is not sure.
	b.read(b.Build(ctx, BuildOrder{Task: Task{Do: "Bitta fayl yoz. Tamom."}}))
	if last := s.told[4]; strings.Count(last, "the same language as") != 2 || !strings.HasSuffix(last, "“Bitta fayl yoz.”)") || strings.Contains(last, "English") {
		t.Errorf("%s", last)
	}
}
