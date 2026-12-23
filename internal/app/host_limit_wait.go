package app

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/usage"
)

// When a provider refuses a turn because its limit is reached, the messages
// behind it would meet the same refusal one after the other, and each of them
// would count as delivered. So they stay in the queue until the reset and then
// go out in their order, once: the queue and its receipts see to that.
//
// The refused message itself is not sent again, because the provider had it.
// The owner's "send now" always tries at once, and a turn that ends well ends
// the wait. Marshal changes no account, model or setting here.

// hostLimitSpare is added to the reset. A message that comes a moment too early
// is refused again, and then it is gone.
const hostLimitSpare = 10 * time.Second

// HostLimit is a limit that the provider of a conversation has reached.
type HostLimit struct {
	Reached time.Time `json:"reached"`
	// Until is the reset. It is zero when the provider did not say when; then
	// what waits needs the owner's word.
	Until time.Time `json:"until,omitzero"`
}

func (l *HostLimit) over(now time.Time) bool {
	return l == nil || !l.Until.IsZero() && !now.Before(l.Until.Add(hostLimitSpare))
}

// limit is what is known about the conversation's limit, or nil.
func (s *HostSessions) limit(id string) *HostLimit {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit := s.known[id].Limit; !limit.over(s.now()) {
		return limit
	}
	return nil
}

func (s *HostSessions) isOpen(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open[id] != nil
}

// setLimit changes the known limit if the present one is right for that. The
// next host reads it from the journal.
func (c *HostSession) setLimit(limit *HostLimit, right func(now *HostLimit) bool) bool {
	s := c.sessions
	s.mu.Lock()
	conversation, known := s.known[c.id]
	if !known || !right(conversation.Limit) {
		s.mu.Unlock()
		return false
	}
	conversation.Limit = limit
	s.known[c.id] = conversation
	s.mu.Unlock()
	c.save(func(ctx context.Context) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.noteLocked(ctx, s.known[c.id])
	})
	return true
}

// followLimit looks at the end of a turn. It has to run before the receipt is
// closed: from then on the next message can go out.
func (c *HostSession) followLimit(seen chattransport.Observation) {
	switch {
	case !seen.Event.IsError:
		if c.setLimit(nil, func(now *HostLimit) bool { return now != nil }) {
			c.armLimit(nil)
		}
	case seen.Event.Text != "interrupted":
		c.limitRefused(seen.Event.Text)
	}
}

// limitRefused notes the limit if a refusal is about one.
func (c *HostSession) limitRefused(reason string) {
	now := c.sessions.now()
	until, limited := c.limitReset(reason, now)
	if !limited {
		return
	}
	if until.IsZero() {
		if known := c.sessions.limit(c.id); known != nil && !known.Until.IsZero() {
			return // the reset is known from an earlier refusal
		}
		// Nothing would end this wait but the owner, so there must be something
		// that waits. Otherwise the next message is the owner's own try.
		open, err := c.queue.Open(c.ctx)
		waits := false
		for _, m := range open {
			waits = waits || m.State == hostlog.MessageIntent && !m.Held
		}
		if err != nil {
			return
		}
		if !waits {
			// An earlier wait of this kind has nothing left to hold.
			c.setLimit(nil, func(now *HostLimit) bool { return now != nil && now.Until.IsZero() })
			return
		}
	}
	limit := &HostLimit{Reached: now.Round(0), Until: until}
	if c.setLimit(limit, func(*HostLimit) bool { return true }) {
		c.armLimit(limit)
	}
}

// rxLimitReached is wording that can only mean the account's limit. A provider
// that is merely asked too often says something else, "rate limit reached" for
// example, and that passes by itself.
var rxLimitReached = regexp.MustCompile(`(?i)(?:\d+-hour|daily|weekly|monthly|session|opus|sonnet) limit reached|individual quota|usage limit|hit your [^.]*limit|free messages|out of (?:extra )?(?:usage|credits)|insufficient credits`)

// NamesProviderLimit reports whether a provider's refusal can only mean that a
// limit of the account is reached.
func NamesProviderLimit(reason string) bool {
	return !isProviderAuthFailure(reason) && (providerLimitReason([]byte(reason)) != "" || rxLimitReached.MatchString(reason))
}

// limitReset reports whether a refusal is about a limit, and its reset, which
// is zero when it is not known.
func (c *HostSession) limitReset(reason string, now time.Time) (until time.Time, limited bool) {
	lower := strings.ToLower(reason)
	named := providerLimitReason([]byte(reason)) != "" || rxLimitReached.MatchString(reason)
	if isProviderAuthFailure(reason) || !named && !strings.Contains(lower, "limit") && !strings.Contains(lower, "usage") {
		return time.Time{}, false
	}
	ctx, cancel := context.WithTimeout(c.ctx, time.Second)
	defer cancel()
	if quota, err := c.driver.Limits(ctx); err == nil {
		if until = spentUntil(quota, c.State().Facts.Model.Current, now); !until.IsZero() {
			return until, true
		}
	}
	if !named {
		return time.Time{}, false
	}
	// "Resets in 100h11m27s" is a time in every edition here: a conversation
	// that waits moves to no other provider.
	if wait, found := parseCompoundResetsIn(reason); found {
		return now.Add(wait).Round(0), true
	}
	if wait, found := parseCooldownFound(reason, now); found {
		return now.Add(wait - clockJustPassed(reason, wait, now)).Round(0), true
	}
	return time.Time{}, rxLimitReached.MatchString(reason)
}

// clockJustPassed is what to take off a wait until a time of day which the clock
// has only just reached. A provider tells its reset to the minute: "resets 1:48",
// read at 1:48:40, is this minute and not tomorrow.
func clockJustPassed(reason string, wait time.Duration, now time.Time) time.Duration {
	const day, minute = 24 * time.Hour, time.Minute
	clock, found := parseClockReset(reason, now)
	if !found || clock != wait || wait <= day-2*minute {
		return 0
	}
	return day - minute // the reset is at the end of that minute at the latest
}

// spentUntil is when every spent window that counts for the model has reset, or
// zero. The provider refuses until the last of them.
func spentUntil(q usage.Quota, model string, now time.Time) (until time.Time) {
	if !q.Known {
		return until
	}
	windows, matched := q.ModelWindows(usage.UsedModel(q.Provider, model))
	if !matched {
		windows = q.Windows
	}
	for _, w := range windows {
		if !matched && w.LimitID != "" || !w.Known() || w.ResetPassed(now) || w.UsedShown() < 100 {
			continue
		}
		if w.ResetsAt.After(until) {
			until = w.ResetsAt.Round(0)
		}
	}
	return until
}

// armLimit makes the conversation look again after the reset of limit, and
// forgets the wait before it. The sender itself decides whether it may send, so
// a wake that comes twice or late does no harm.
func (c *HostSession) armLimit(limit *HostLimit) {
	ctx, cancel := context.WithCancel(c.ctx)
	c.mu.Lock()
	before := c.limitWait
	c.limitWait = cancel
	c.mu.Unlock()
	if before != nil {
		before()
	}
	if limit == nil || limit.Until.IsZero() {
		cancel()
		return
	}
	go func() {
		defer cancel()
		AwaitQuotaResume(ctx, limit.Until.Add(hostLimitSpare), c.sessions.now, c.sessions.limitWait, nil, func(context.Context) {
			if !c.setLimit(nil, func(now *HostLimit) bool { return now == limit }) {
				return
			}
			// The owner's messages were the wish to go on, so a provider that
			// ended meanwhile may be started once.
			c.want(true)
			c.publish()
		})
	}()
}
