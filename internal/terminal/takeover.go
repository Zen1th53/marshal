package terminal

import (
	"context"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/editor"
	"github.com/Zen1th53/marshal/internal/terminal/screen"
)

// The user goes on in a worker's own session after it has ended. It stays open for more words
// after each answer, until a click lets it finish.

func (w *window) openReopen(r Run, back func()) {
	text := &editor.Text{}
	start := func() {
		said := strings.TrimSpace(text.String())
		if said == "" {
			w.notice = "Write first what you have to say to it."
			return
		}
		j := job{what: "build", id: r.ID, title: "Build: " + r.name(), open: true}
		j.worker(r)
		w.beginJob(j, said, nil,
			func(ctx context.Context) <-chan Event { return w.needs.Work.Reopen(ctx, r.ID, said) })
	}
	w.openSheet(&sheet{title: "Go on in its own session", wide: true, back: back, field: text, label: "What do you say to the worker?", enter: start,
		rows: func(width int) []row {
			rows := words("If the engine still has the session, it knows all that was said and done there. After each answer it waits for more of your words, until you let it finish.", screen.Quiet, 0, width)
			return append(rows, gap(), push("Go on with it", start))
		}})
}

// letFinish ends a session that is kept open: at once when the worker waits for words, else
// after its answer.
func (w *window) letFinish(run string, then func()) {
	w.later(func() func() {
		err := w.needs.Work.LetFinish(run)
		return func() {
			if err != nil {
				w.notice = sentence(err)
			} else {
				w.notice = "The worker takes no more words and finishes."
				if k := w.withID(run); k != nil {
					k.job.open, w.moved = false, w.now()
				}
			}
			then()
		}
	})
}
