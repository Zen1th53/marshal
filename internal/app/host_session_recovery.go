package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

// After a crash of the host a conversation is recovered in two steps.
//
// The first host that opens the journal settles what the dead one left, before
// any client can join: the message under way is uncertain, the requests of its
// provider can no longer be answered, and its turn is closed in the transcript.
// It sends nothing and starts nothing.
//
// Then Recover continues each conversation whose provider ran at the crash, once.
// The attempt is saved before it is made. If the host dies during it, or the
// provider refuses, Marshal does not try again by itself: the owner does, or
// starts a new conversation.

// ErrNotContinued means that Marshal did not continue a conversation. What was
// said in it and what waits in it stay as they are. The owner can ask to try
// again (HostSessionStart.Again) or start a new conversation.
var ErrNotContinued = errors.New("this conversation was not continued; its history stays readable, and you can try again or start a new conversation")

// HostRecoveryState says whether a conversation can go on.
type HostRecoveryState string

const (
	// HostRecoveryNone: nothing is wrong. It runs, or it can be opened.
	HostRecoveryNone HostRecoveryState = ""
	// HostRecoveryLost: the host died while the provider ran, and nobody has
	// continued the conversation yet.
	HostRecoveryLost HostRecoveryState = "lost"
	// HostRecoveryCutOff: the host died while it started the provider. Nobody
	// knows how far that got.
	HostRecoveryCutOff HostRecoveryState = "cut-off"
	// HostRecoveryRefused: the provider did not continue the conversation.
	HostRecoveryRefused HostRecoveryState = "refused"
	// HostRecoveryUnreadable: what the dead host left could not be settled.
	HostRecoveryUnreadable HostRecoveryState = "unreadable"
)

// HostRecovery is what the owner has to know about a conversation after a crash
// or after a refused attempt to continue it.
type HostRecovery struct {
	State  HostRecoveryState
	Reason string // masked, or empty
}

// Stopped reports that only the owner can let the conversation go on. A surface
// then offers to try again and to start a new conversation.
func (r HostRecovery) Stopped() bool {
	return r.State == HostRecoveryCutOff || r.State == HostRecoveryRefused
}

func (r HostRecovery) err() error {
	err := fmt.Errorf("%w: %w", model.ErrUnavailable, ErrNotContinued)
	if r.Reason != "" {
		err = fmt.Errorf("%w. The reason: %s", err, r.Reason)
	}
	return err
}

func recoveryOf(c hostlog.Checkpoint) HostRecovery {
	switch c.State {
	case hostlog.CheckpointLost:
		return HostRecovery{HostRecoveryLost, c.Reason}
	case hostlog.CheckpointCutOff:
		return HostRecovery{HostRecoveryCutOff, c.Reason}
	case hostlog.CheckpointRefused:
		return HostRecovery{HostRecoveryRefused, c.Reason}
	}
	return HostRecovery{}
}

// Recover continues every conversation whose provider ran when the last host
// died. start says how a provider is launched; the ID, the provider and its
// session are filled in here. Call it once the host serves. Calling it again
// tries nothing twice.
//
// One conversation that cannot go on does not keep the others back. When start
// returns an error, for example because the provider is signed out, nothing was
// tried and the conversation can still be recovered later.
func (s *HostSessions) Recover(ctx context.Context, start func(HostConversation) (HostSessionStart, error)) error {
	if s == nil {
		return nil
	}
	var errs []error
	for _, c := range s.Conversations() {
		if c.Recovery.State != HostRecoveryLost {
			continue
		}
		how, err := start(c)
		if err == nil {
			how.ID, how.Provider, how.Session.SessionID, how.Again = c.ID, c.Provider, "", false
			_, err = s.Open(ctx, how)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("conversation %s: %w", c.ID, err))
		}
	}
	return errors.Join(errs...)
}

// settleCrashed settles every known conversation that a dead host left open. An
// error belongs to one conversation and is also in its Recovery.
func settleCrashed(ctx context.Context, journal *hostlog.Store, decisions *HostSessionDecisions, known map[string]HostConversation) error {
	saved, err := journal.Checkpoints(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range slices.Sorted(maps.Keys(known)) {
		c := known[id]
		checkpoint, ok := saved[id]
		if !ok || checkpoint.Unfinished(journal.HostEpoch()) {
			if checkpoint, err = settleConversation(ctx, journal, decisions, c); err != nil {
				reason := boundedRedacted(redactWorkerDiagnostic(err.Error()), outboxReason)
				c.Recovery = HostRecovery{HostRecoveryUnreadable, reason}
				known[id] = c
				errs = append(errs, fmt.Errorf("conversation %s: %w", id, err))
				continue
			}
		}
		c.Recovery = recoveryOf(checkpoint)
		known[id] = c
	}
	return errors.Join(errs...)
}

// settleConversation can be repeated: the checkpoint changes last, so a host that
// dies in here leaves the rest to the next one.
func settleConversation(ctx context.Context, journal *hostlog.Store, decisions *HostSessionDecisions, c HostConversation) (hostlog.Checkpoint, error) {
	outbox, err := OpenSessionOutbox(ctx, journal, c.ID, nil)
	if err != nil {
		return hostlog.Checkpoint{}, err
	}
	if _, err := OpenSessionQueue(ctx, outbox); err != nil {
		return hostlog.Checkpoint{}, err
	}
	if _, err := decisions.ProcessEnded(ctx, c.ID, 0); err != nil {
		return hostlog.Checkpoint{}, err
	}
	if err := closeLostTurns(ctx, journal, c.ID); err != nil {
		return hostlog.Checkpoint{}, err
	}
	checkpoint, saved, err := journal.LoseProcess(ctx, c.ID, "The Marshal host ended while this conversation was open.")
	if err != nil || saved {
		return checkpoint, err
	}
	// The host died before the first start was even noted, so there was none.
	checkpoint, _, err = journal.SaveCheckpoint(ctx, c.ID, max(c.Generation, 1), hostlog.CheckpointEnded, "")
	return checkpoint, err
}

// closeLostTurns closes the turns whose provider died with its host.
func closeLostTurns(ctx context.Context, journal *hostlog.Store, session string) error {
	ctx = hostlog.Settling(ctx)
	transcript, err := OpenSessionTranscript(ctx, journal, session, nil)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(transcript.turns)) {
		turn := transcript.turns[id]
		if turn.state != TranscriptRunning && turn.state != TranscriptQueued {
			continue
		}
		receipt, err := shownReceipt(ctx, journal, id)
		if err != nil && !errors.Is(err, hostlog.ErrNoMessage) {
			return err
		}
		if err == nil && turn.state == TranscriptRunning && receipt.State == hostlog.MessageCompleted {
			// The receipt is saved first. The turn did end, and the host died
			// before the transcript said so.
			_, err = transcript.Observe(ctx, chattransport.Observation{Generation: turn.generation, Turn: chattransport.TurnID(id),
				Event: &chattransport.Event{Kind: chattransport.EventResult, TurnID: id, IsError: receipt.Failed}})
		} else {
			_, err = transcript.RecordTurn(ctx, turn.generation, chattransport.Turn{ID: id, Owner: true}, TranscriptInterrupted)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// shownReceipt finds the message of a turn by its ID in the transcript, which
// can have the number of the attempt behind it; see beginTurn.
func shownReceipt(ctx context.Context, journal *hostlog.Store, id string) (hostlog.Receipt, error) {
	receipt, err := journal.Receipt(ctx, id)
	if at := strings.LastIndexByte(id, '~'); at > 0 && errors.Is(err, hostlog.ErrNoMessage) {
		if _, no := strconv.Atoi(id[at+1:]); no == nil {
			return journal.Receipt(ctx, id[:at])
		}
	}
	return receipt, err
}

// mark saves how far the provider process of a conversation got.
func (s *HostSessions) mark(ctx context.Context, id string, generation uint64, state hostlog.CheckpointState, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.journal == nil {
		return model.ErrUnavailable
	}
	checkpoint, _, err := s.journal.SaveCheckpoint(ctx, id, generation, state, reason)
	if err != nil {
		return err
	}
	if c, ok := s.known[id]; ok {
		c.Recovery = recoveryOf(checkpoint)
		s.known[id] = c
	}
	return nil
}

func (s *HostSessions) recovery(id string) HostRecovery {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.known[id].Recovery
}

// mayContinue decides whether a known conversation is started. The caller holds
// launch.
func (s *HostSessions) mayContinue(ctx context.Context, journal *hostlog.Store, c *HostConversation, again bool) error {
	if c.Recovery.State == HostRecoveryUnreadable {
		// It may have been the disk. Nothing starts before it is settled.
		checkpoint, err := settleConversation(ctx, journal, s.Decisions(), *c)
		if err != nil {
			return err
		}
		c.Recovery = recoveryOf(checkpoint)
		s.mu.Lock()
		s.known[c.ID] = *c
		s.mu.Unlock()
	}
	if c.Recovery.Stopped() && !again {
		return c.Recovery.err()
	}
	return nil
}

// continuing notes that a process is about to continue a session of the
// provider. Until it proves that it did, its end counts as a refusal.
func (c *HostSession) continuing(generation uint64) {
	c.mu.Lock()
	c.unproven = generation
	c.mu.Unlock()
}

// proves reports whether a step can only come from a provider that has the
// session. The start of a program alone says nothing: one of them opens the
// session with the first message.
func proves(seen chattransport.Observation) bool {
	if seen.Event == nil {
		return seen.Ask != nil
	}
	switch seen.Event.Kind {
	case chattransport.EventSession, chattransport.EventText, chattransport.EventTextDelta, chattransport.EventToolUse:
		return !seen.Event.IsError
	case chattransport.EventResult:
		return !seen.Event.IsError
	}
	return false
}

// notStarted saves that a process did not come to life, and why. It returns the
// error for the owner.
func (c *HostSession) notStarted(generation uint64, continued bool, cause error) error {
	err := c.outbox.maskError(cause)
	state, reason := hostlog.CheckpointEnded, ""
	// A host that ends takes back its own attempt; that is no refusal.
	if continued && c.ctx.Err() == nil && !errors.Is(cause, chattransport.ErrDriverClosed) {
		state, reason = hostlog.CheckpointRefused, c.reason(cause.Error())
		err = fmt.Errorf("%w: %w: %w", model.ErrUnavailable, ErrNotContinued, err)
	}
	c.save(func(ctx context.Context) error { return c.sessions.mark(ctx, c.id, generation, state, reason) })
	return err
}

func (c *HostSession) reason(text string) string {
	return boundedRedacted(c.outbox.mask(redactWorkerDiagnostic(text)), outboxReason)
}
