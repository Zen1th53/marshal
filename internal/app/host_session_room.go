package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
)

// The journal has a size limit. When it is nearly full, the oldest conversations
// that are over give up their saved text, until there is room again. Never one
// that is open, the newest one, or one in which something still waits: a message,
// an answer of the owner, or the word about a crash. The conversation itself stays
// in the list and goes on from the provider's own history.

const (
	// Room is made from 7/8 of the limit on, down to 3/4 of it.
	hostRoomStart, hostRoomStop = 0.875, 0.75
	// Turns of an earlier conversation are repeated up to 15/16 of the limit, so that
	// there is room for the message that comes after them.
	hostRoomCarried = 0.9375
	// hostRoomTime bounds one search for room. A cut that was begun is whole or
	// absent.
	hostRoomTime = 2 * time.Minute
	// hostRoomTitles is how many removed conversations the owner's line names.
	hostRoomTitles = 3
)

// hostJournalBytes is the size limit of a journal; zero means the usual one.
// Tests lower it.
var hostJournalBytes int64

// errJournalFull is hostlog.ErrFull with what the owner can do.
var errJournalFull = errors.New("the saved conversations of this project are full, and what is left is open or still waits for you; " +
	"type /sessions new to begin a new conversation, so that Marshal can remove the saved text of an old one")

// hostCutSnapshot stands in the journal for the removed records of a
// conversation.
type hostCutSnapshot struct {
	Title string        `json:"title,omitempty"` // masked, as the records were
	Last  time.Time     `json:"last"`            // when it was last said something
	Notes []hostCutNote `json:"notes,omitempty"`
}

// hostCutNote is a record that the host itself needs to go on, such as what the
// conversation was opened for.
type hostCutNote struct {
	Generation uint64          `json:"generation,omitempty"`
	Kind       string          `json:"kind"`
	Payload    json.RawMessage `json:"payload"`
}

func readCutSnapshot(payload hostlog.Payload) (snapshot hostCutSnapshot, err error) {
	if len(payload) == 0 {
		return snapshot, nil
	}
	if err := json.Unmarshal(payload, &snapshot); err != nil {
		return hostCutSnapshot{}, fmt.Errorf("%w: what is left of a removed history cannot be read", hostlog.ErrDamaged)
	}
	return snapshot, nil
}

// cutSnapshot is what is left of the removed part of a conversation.
func cutSnapshot(ctx context.Context, journal *hostlog.Store, id string) (hostCutSnapshot, error) {
	page, err := journal.Read(ctx, hostlog.Cursor{Session: id}, 1)
	if err != nil {
		return hostCutSnapshot{}, err
	}
	return readCutSnapshot(page.Snapshot)
}

// tryMakeRoom is makeRoom for a caller that does not hold launch. While a
// conversation is being opened it does nothing: opening makes room itself.
func (s *HostSessions) tryMakeRoom(ctx context.Context) {
	if !s.launch.TryLock() {
		return
	}
	defer s.launch.Unlock()
	s.makeRoom(ctx, "", "")
}

// makeRoom removes saved text if the journal is nearly full. opening is the
// conversation that is being opened, or empty, and follows the one that it goes on
// with, whose text it still needs. The caller holds launch, so no other one is
// opened meanwhile. A failure is told and holds nothing up: the
// journal refuses by itself what does not fit.
func (s *HostSessions) makeRoom(ctx context.Context, opening, follows string) {
	s.mu.Lock()
	journal, closed := s.journal, s.closed
	s.mu.Unlock()
	if journal == nil || closed {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), hostRoomTime)
	defer cancel()
	used, limit, err := journal.Room(ctx)
	if err != nil || float64(used) < hostRoomStart*float64(limit) {
		return
	}
	over, err := s.over(ctx, journal, opening, follows)
	var cut []HostConversation
	for _, c := range over {
		if err != nil || float64(used) < hostRoomStop*float64(limit) {
			break
		}
		var title string
		if title, err = cutConversation(ctx, journal, c); errors.Is(err, hostlog.ErrUnsettled) {
			err = nil
			continue
		}
		if err != nil {
			break
		}
		c.Title = cmp.Or(c.Title, title)
		cut = append(cut, c.HostConversation)
		used, _, err = journal.Room(ctx)
	}
	if len(cut) > 0 {
		s.tell(cutLine(cut))
		for _, c := range cut {
			s.host.hub.Publish(c.ID, 0)
		}
	}
	if err != nil {
		s.tell("Marshal could not make room in the saved conversations of this project: " + boundedRedacted(redactWorkerDiagnostic(err.Error()), outboxReason))
	}
}

type overConversation struct {
	HostConversation
	through uint64
	last    time.Time
}

// over lists the conversations that may lose their saved text, oldest first.
// One that the provider never named stays: nobody else has its text.
func (s *HostSessions) over(ctx context.Context, journal *hostlog.Store, opening, follows string) ([]overConversation, error) {
	extents, err := journal.Extents(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var all []overConversation
	for _, e := range extents {
		if c, ok := s.known[e.Session]; ok && e.Head > e.Cut && e.Session != hostSessionIndex {
			all = append(all, overConversation{c, e.Head, e.Last})
		}
	}
	slices.SortFunc(all, func(a, b overConversation) int {
		return cmp.Or(a.last.Compare(b.last), strings.Compare(a.ID, b.ID))
	})
	// The one that is being opened is the newest from now on.
	if opening == "" && len(all) > 0 {
		all = all[:len(all)-1]
	}
	return slices.DeleteFunc(all, func(c overConversation) bool {
		return c.ID == opening || c.ID == follows || s.open[c.ID] != nil || c.ProviderSession == ""
	}), nil
}

// cutConversation removes the saved text of a conversation and returns the title
// that the list showed for it.
func cutConversation(ctx context.Context, journal *hostlog.Store, c overConversation) (string, error) {
	left, err := cutSnapshot(ctx, journal, c.ID)
	if err != nil {
		return "", err
	}
	notes := map[string]hostCutNote{}
	err = eachHostRecord(ctx, journal, c.ID, func(r hostlog.Record) error {
		switch r.Kind {
		case hostLaunchKind, hostChoicesKind:
			notes[r.Kind] = hostCutNote{Generation: r.Generation, Kind: r.Kind, Payload: json.RawMessage(r.Payload)}
		case transcriptTurnKind, transcriptEventKind:
			if r.At.After(left.Last) {
				left.Last = r.At
			}
			if left.Title != "" || r.Kind != transcriptTurnKind {
				return nil
			}
			var p transcriptPayload
			if err := json.Unmarshal(r.Payload, &p); err != nil {
				return fmt.Errorf("%w: a turn cannot be read", hostlog.ErrDamaged)
			}
			if !p.Own {
				left.Title = titleOfMessage(p.Text)
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	left.Notes = nil
	for _, kind := range []string{hostLaunchKind, hostChoicesKind} {
		if n, ok := notes[kind]; ok {
			left.Notes = append(left.Notes, n)
		}
	}
	snapshot, err := json.Marshal(left)
	if err != nil {
		return "", err
	}
	return left.Title, journal.CutSettled(ctx, c.ID, c.through, snapshot)
}

// cutLine says to the owner what was removed.
func cutLine(cut []HostConversation) string {
	var names []string
	for _, c := range cut {
		if c.Title != "" && len(names) < hostRoomTitles {
			names = append(names, `"`+chattransport.OneLine(c.Title, 40)+`"`)
		}
	}
	what, have := "an old conversation", "It stays in the list and can go on"
	if len(cut) > 1 {
		what, have = fmt.Sprintf("%d old conversations", len(cut)), "They stay in the list and can go on"
	}
	if len(names) > 0 {
		what += " (" + strings.Join(names, ", ")
		if more := len(cut) - len(names); more > 0 {
			what += fmt.Sprintf(" and %d more", more)
		}
		what += ")"
	}
	return "The saved conversations of this project were nearly full, so Marshal removed the saved text of " + what + ". " +
		have + " as long as the provider keeps its own history."
}

// tell says something to the owner on every surface.
func (s *HostSessions) tell(text string) { s.runtime.tellOwner(text) }

func (r *Runtime) tellOwner(text string) {
	if sink := r.activity.Load(); sink != nil {
		(*sink)(text)
	}
}

// SetActivitySink says where the runtime puts a line for the owner. A service
// from Marshal has no recorder of its own.
func (r *Runtime) SetActivitySink(sink func(string)) { r.activity.Store(&sink) }

// fullHelp adds to a refusal of a full journal what the owner can do.
func fullHelp(err error) error {
	if errors.Is(err, hostlog.ErrFull) {
		return fmt.Errorf("%w: %w (%w)", model.ErrUnavailable, errJournalFull, err)
	}
	return err
}
