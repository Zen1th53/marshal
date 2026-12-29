package conversation

import (
	"context"
	"sync/atomic"
	"time"
)

// refusal is the no to one question of the adviser.
type refusal struct {
	gone   chan struct{} // closed when the question is taken back, or the reply is over
	failed atomic.Bool   // the engine did not take the no
}

// refusals are the questions of one reply, by id. Only the one that reads the reply uses it.
type refusals map[string]*refusal

func (all refusals) add(question string) *refusal {
	one := &refusal{gone: make(chan struct{})}
	all[question] = one
	return one
}

// takenBack notes that the engine does not wait for an answer to this question any more.
func (all refusals) takenBack(question string) {
	if one := all[question]; one != nil {
		close(one.gone)
		delete(all, question)
	}
}

// over is told before the end of the reply is passed on. An engine takes back what is still
// open before it ends, so a no that failed until then without that was not taken.
func (all refusals) over(end context.CancelCauseFunc) {
	for question, one := range all {
		if one.failed.Load() {
			end(notRefused())
		}
		all.takenBack(question)
	}
}

// wait is for a no that the engine did not take. An error does not tell why, and it can come
// before the news that the question was taken back, which alone shows that nothing was left
// to refuse. Without that news in time the reply is ended.
func (r *refusal) wait(within time.Duration, end context.CancelCauseFunc) {
	r.failed.Store(true)
	late := time.NewTimer(within)
	defer late.Stop()
	select {
	case <-r.gone:
	case <-late.C:
		end(notRefused())
	}
}

func notRefused() *leftRole {
	return &leftRole{sentence: "The second model asked for something that it may not do and could not be told no, so Marshal stopped its reply.", sure: true}
}
