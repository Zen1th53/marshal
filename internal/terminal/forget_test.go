package terminal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/terminal/actions"
)

// The question before Forget says where the words can still be, as it is now, also when
// an answer is late, or blank.
func TestForgetSaysWhereTheWordsStay(t *testing.T) {
	const alone = "files that the engines keep on this computer"
	_, needs := joined()
	frame(needs, 100, 40, func(w *window) {
		w.ctx = context.Background()
		asks := make(chan chan string, 4)
		w.needs.Memory.Forget = func(string, string, time.Time) error { return nil }
		w.needs.Memory.Stays = func() string { say := make(chan string); asks <- say; return <-say }
		shown := func() string {
			var all []string
			for _, r := range w.page.view(w, actions.Now{}).Rows {
				all = append(all, r.Label)
			}
			return strings.Join(all, " ")
		}
		press := func(label string) {
			t.Helper()
			for i, r := range w.page.view(w, actions.Now{}).Rows {
				if r.Label == label {
					w.page.do[i]()
					return
				}
			}
			t.Fatalf("no %q in %s", label, shown())
		}
		comes := func(say chan string, text string) { say <- text; (<-w.posts)() }
		says := func(want, not string) {
			t.Helper()
			if got := shown(); !strings.Contains(got, want) || not != "" && strings.Contains(got, not) {
				t.Errorf("want %q and not %q in: %s", want, not, got)
			}
		}

		w.openMemory(Remembered{ID: "m", Title: "Water at dusk"})
		press("Forget it")
		comes(<-asks, " \n ")
		says(alone, "")

		press("Keep it")
		press("Forget it")
		old := <-asks
		press("Keep it")
		press("Forget it")
		comes(<-asks, "3 saved copies still have it.")
		comes(old, "9 saved copies still have it.")
		says("3 saved copies", "9 saved copies")

		press("Keep it")
		press("Forget it") // the copies are counted anew
		says(alone, "3 saved copies")
		late := <-asks
		press("Keep it")
		w.moved = time.Time{}
		comes(late, "4 saved copies still have it.")
		if !w.moved.IsZero() {
			t.Error("an answer to a question that is gone holds back a click")
		}

		press("Forget it")
		late = <-asks
		w.page = nil // closed
		w.moved = time.Time{}
		comes(late, "5 saved copies still have it.")
		if !w.moved.IsZero() {
			t.Error("an answer for a page that was left holds back a click")
		}
	})
}
