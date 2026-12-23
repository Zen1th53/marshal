package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

// hostFeedPage is how many records a client gets when it names no number.
const hostFeedPage = 500

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.ReadJournal) (control.SessionReply, error) {
		page, err := h.Sessions().feed(ctx, c.Session, op)
		if err != nil {
			return control.SessionReply{}, hostSessionError(err)
		}
		return control.SessionReply{Journal: &page}, nil
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, _ control.ListQueue) (control.SessionReply, error) {
		queue, err := h.Sessions().waiting(ctx, c.Session)
		if err != nil {
			return control.SessionReply{}, hostSessionError(err)
		}
		return control.SessionReply{Queue: queue}, nil
	})
}

// readable returns the journal for a conversation of this project, also for one
// that is not running. Anything else in the journal is no conversation, and a
// client is told so instead of getting an empty page.
func (s *HostSessions) readable(ctx context.Context, id string) (*hostlog.Store, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: this host has no conversations", model.ErrUnavailable)
	}
	journal, err := s.Journal(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	_, known := s.known[id]
	s.mu.Unlock()
	if !known || id == hostSessionIndex {
		return nil, fmt.Errorf("%w: there is no such conversation", model.ErrNotFound)
	}
	return journal, nil
}

// feed reads a page of a conversation and its waiting messages at one moment.
func (s *HostSessions) feed(ctx context.Context, id string, op control.ReadJournal) (control.JournalPage, error) {
	journal, err := s.readable(ctx, id)
	if err != nil {
		return control.JournalPage{}, err
	}
	limit := op.Limit
	if limit == 0 {
		limit = hostFeedPage
	}
	var stored hostlog.FeedPage
	if op.Before != 0 {
		stored, err = journal.ReadFeedBefore(ctx, id, op.Before, limit)
	} else {
		stored, err = journal.ReadFeed(ctx, hostlog.TranscriptCursor{Session: id, HostEpoch: op.After.HostEpoch, Seq: op.After.Seq}, limit)
	}
	page := control.JournalPage{Records: []control.JournalRecord{}, Next: control.JournalCursor{HostEpoch: journal.HostEpoch()}}
	s.mu.Lock()
	page.Generation = s.known[id].Generation
	s.mu.Unlock()
	if errors.Is(err, hostlog.ErrNoSession) {
		// Known, but nothing was said yet.
		if op.Before == 0 && op.After.HostEpoch != journal.HostEpoch() {
			page.Reset = control.JournalResetEpoch
		}
		page.Queue = s.queueOnWire(id, nil)
		return page, nil
	}
	if err != nil {
		return control.JournalPage{}, err
	}
	page.Reset, page.CutThrough = control.JournalReset(stored.Reset), stored.CutThrough
	page.Head, page.Next.Seq = stored.Head, stored.Next.Seq
	page.CutHere = op.Before != 0 && stored.CutThrough > 0 && (len(stored.Records) == 0 || stored.Records[0].TranscriptSeq == stored.CutThrough+1)
	page.Queue = s.queueOnWire(id, stored.Queue)
	records, err := transcriptRecords(stored.Records)
	if err != nil {
		return control.JournalPage{}, err
	}
	for _, r := range records {
		page.Records = append(page.Records, journalRecord(r))
	}
	return page, nil
}

func (s *HostSessions) waiting(ctx context.Context, id string) (*control.MessageQueue, error) {
	journal, err := s.readable(ctx, id)
	if err != nil {
		return nil, err
	}
	open, err := journal.OpenQueued(ctx, id)
	if err != nil {
		return nil, err
	}
	return s.queueOnWire(id, open), nil
}

// journalRecord gives a transcript record its wire form. Every record is sent,
// because a missing number would look like a loss.
func journalRecord(r SessionTranscriptRecord) control.JournalRecord {
	out := control.JournalRecord{Seq: r.Seq, Generation: r.Generation, At: r.At, State: string(r.State), CutBy: r.CutBy, Carried: r.Carried, Own: r.Own, Shortened: r.Shortened}
	if r.State != "" {
		out.Turn, out.Text, out.FromMarshal = journalRef(r.Turn.ID), control.Text(r.Turn.Text), !r.Turn.Owner
		return out
	}
	e := r.Event
	out.Kind, out.Turn, out.Message, out.Call = string(e.Kind), journalRef(e.TurnID), journalRef(e.MessageID), journalRef(e.ToolID)
	out.Tool, out.Text, out.Failed, out.OtherModel = e.ToolName, control.Text(e.Text), e.IsError, r.OtherModel
	out.Usage = usageReading(r.Usage, r.At)
	out.JournalNote = r.JournalNote
	out.Output = "" // asked for one at a time
	return out
}

// journalRef keeps an ID that can be sent. A provider chooses some of them, and
// one that looks like a path or an address becomes a stable other one, so that
// it neither leaves the host nor hides the conversation.
func journalRef(id string) control.Ref {
	if id == "" || control.Ref(id).Valid() {
		return control.Ref(id)
	}
	return control.Ref("ref-" + decisionInputDigest([]byte("journal reference"), []byte(id))[:32])
}

// queueOnWire masks the messages of a queue. The journal keeps their exact text,
// because it still has to be sent.
func (s *HostSessions) queueOnWire(id string, stored []hostlog.QueuedMessage) *control.MessageQueue {
	queue := &control.MessageQueue{Messages: []control.QueuedMessage{}}
	for _, m := range stored {
		queue.Messages = append(queue.Messages, s.messageOnWire(id, m))
	}
	// Only a conversation that runs sends by itself after the reset.
	if limit := s.limit(id); limit != nil && s.isOpen(id) {
		queue.Limit = &control.QueueLimit{}
		if !limit.Until.IsZero() {
			queue.Limit.Until = &limit.Until
		}
	}
	return queue
}

func (s *HostSessions) messageOnWire(id string, m hostlog.QueuedMessage) control.QueuedMessage {
	s.mu.Lock()
	open := s.open[id]
	s.mu.Unlock()
	text := maskDecisionText(string(m.Text))
	if open != nil {
		text = open.outbox.mask(text)
		text, _ = open.transcript.mask(text)
	}
	// The reply masks once more. It is done here already, so that Masked is
	// about exactly the text that the client gets.
	text = s.host.maskSessionText(text)
	return control.QueuedMessage{
		ID: journalRef(m.ID), Revision: m.Revision, State: string(m.State), Held: m.Held, FromMarshal: m.Notice,
		Turn: journalRef(m.Turn), Repeats: journalRef(m.Repeats), RepeatedBy: journalRef(m.RepeatedBy),
		Text: control.Text(text), Masked: text != string(m.Text),
	}
}
