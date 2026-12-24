package terminal

// call tells the terminal's tab what goes on, and calls a user who looks
// elsewhere when a question waits or something has ended.
func (w *window) call() {
	now := w.ended
	for _, k := range append([]*talk{w.main}, w.jobs...) {
		switch {
		case k.turn == nil:
		case k.asking() != nil:
			now.Asks++
		default:
			now.Working++
		}
	}
	for _, o := range w.others {
		switch {
		case o.id == w.main.conversation:
		case o.asks:
			now.Asks++
		default:
			now.Working++
		}
	}
	title, notice := w.presence.Tell(now, w.now())
	w.device.Title(title)
	if notice == "" || w.style.NoNotices || w.device.Notice(notice) {
		return
	}
	if w.needs.Notify == nil {
		w.device.Bell()
		return
	}
	w.later(func() func() {
		err := w.needs.Notify(w.ctx, notice)
		return func() {
			if err != nil {
				w.device.Bell()
			}
		}
	})
}

// count remembers that something has ended without a click of the user.
func (w *window) count(failed bool) {
	w.ended.Ended++
	if failed {
		w.ended.Failed++
	}
}
