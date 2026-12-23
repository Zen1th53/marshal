package tui

import (
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	// chatSpeedReplies is how many of the last measured replies a speed covers.
	chatSpeedReplies = 10
	// chatSpeedLimit drops a provider's absurd timing.
	chatSpeedLimit = 1e6
)

// journalSpeed is what the host's journal says about the last replies of one
// provider process with one model. Another process or model starts again with
// nothing, so after a restart the speed is unknown until a reply was measured.
type journalSpeed struct {
	generation uint64
	replies    []replyUsage
}

type replyUsage struct {
	tokens int64
	took   time.Duration
}

func (s *journalSpeed) follow(r control.JournalRecord) {
	s.process(r.Generation)
	if r.Generation != s.generation {
		return // late output of an earlier process
	}
	switch chattransport.EventKind(r.Kind) {
	case chattransport.EventSession:
		if r.OtherModel {
			s.replies = nil
		}
	case chattransport.EventHandOver:
		s.replies = nil // the replies before this line are of another agent
	case chattransport.EventResult:
		u := r.Usage
		if r.Failed || u == nil || u.OutputTokens == nil || u.ModelTime == nil || *u.OutputTokens <= 0 || *u.ModelTime <= 0 {
			return // the provider did not report both
		}
		if float64(*u.OutputTokens)/u.ModelTime.Seconds() >= chatSpeedLimit {
			return // one absurd timing would spoil the average of the others
		}
		s.replies = append(s.replies, replyUsage{tokens: *u.OutputTokens, took: *u.ModelTime})
		s.replies = s.replies[max(0, len(s.replies)-chatSpeedReplies):]
	}
}

// process forgets the replies of an earlier provider process, and reports
// whether there were any.
func (s *journalSpeed) process(generation uint64) (forgot bool) {
	if generation <= s.generation {
		return false
	}
	forgot = len(s.replies) > 0
	*s = journalSpeed{generation: generation}
	return forgot
}

// rate divides the sums, so a long reply weighs more than a short one.
func (s *journalSpeed) rate() (rate float64, ok bool) {
	var tokens, seconds float64
	for _, r := range s.replies {
		tokens += float64(r.tokens)
		seconds += r.took.Seconds()
	}
	if seconds <= 0 {
		return 0, false
	}
	return tokens / seconds, true
}

// chatSpeed is the model speed of the open Marshal chat and how many replies it
// covers; nil when the provider does not report its model time.
func (w *Workspace) chatSpeed() (*float64, int) {
	log := w.followedThread()
	if log == nil {
		return nil, 0
	}
	log.mu.Lock()
	defer log.mu.Unlock()
	rate, ok := log.speed.rate()
	if !ok {
		return nil, 0
	}
	return &rate, len(log.speed.replies)
}
