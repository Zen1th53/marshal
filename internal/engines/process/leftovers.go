//go:build linux || darwin

package process

import (
	"os"

	"github.com/Zen1th53/marshal/internal/engines/process/left"
)

func bookIn(folder string) left.Book {
	me, _, _ := identify(os.Getpid())
	return left.Book{Folder: folder, Boot: bootID(), Owner: me.mark()}
}

func (id identity) mark() left.Mark { return left.Mark{PID: id.pid, Start: id.start} }

func runs(m left.Mark) (bool, error) {
	now, alive, err := identify(m.PID)
	return alive && now.start == m.Start, err
}

// EndLeft ends what programs with this Order.Book left behind because their Marshal
// crashed or was killed, and returns how many processes that were. Only a process that
// is proven to be the one that was written down is ended, with what it started.
func EndLeft(book string) (ended int) {
	bookIn(book).Left(runs, func(members []left.Mark, forget func()) {
		f := newFamily(identity{})
		for _, m := range members {
			f.known[identity{m.PID, m.Start}] = true
		}
		p := &Process{family: f}
		count, err := p.look()
		if err != nil {
			return
		}
		if p.clear(insist) == nil {
			ended += count
			forget()
		}
	})
	return ended
}
