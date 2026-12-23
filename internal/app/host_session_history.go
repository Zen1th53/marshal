package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// This file is the list of the project's conversations and what the owner does
// with an entry of it: continue it, start a new one, copy it, or go back to an
// earlier message. The list has the conversations of the journal and those that
// the provider kept from this project before.

const (
	// hostListLimit is how many conversations a client gets when it names no
	// number.
	hostListLimit = 200
	// hostTitleRecords is how far from the start a first message is looked for.
	hostTitleRecords = 50
	// earlierPrefix starts the ID of a conversation that only the provider has.
	// Its provider and a digest follow; the provider's own ID stays in the host.
	earlierPrefix = "earlier-"
)

func init() {
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, _ control.SessionCommand, op control.ListSessions) (control.SessionReply, error) {
		list, err := h.listConversations(ctx, op.Limit)
		if err != nil {
			return control.SessionReply{}, hostSessionError(err)
		}
		return control.SessionReply{Sessions: list}, nil
	})
	reply := func(entry *control.SessionEntry, err error) (control.SessionReply, error) {
		if err != nil {
			return control.SessionReply{}, hostSessionError(err)
		}
		return control.SessionReply{Session: entry}, nil
	}
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.LabelSession) (control.SessionReply, error) {
		if err := h.labelConversation(ctx, c.Session, op); err != nil {
			return control.SessionReply{}, hostSessionError(err)
		}
		return control.SessionReply{}, nil
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.NewSession) (control.SessionReply, error) {
		return reply(h.newConversation(ctx, c.RequestID, op))
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, _ control.ResumeSession) (control.SessionReply, error) {
		return reply(h.continueConversation(ctx, c.Session))
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, _ control.CopySession) (control.SessionReply, error) {
		return reply(h.copyConversation(ctx, c.RequestID, c.Session, ""))
	})
	registerSessionOperation(func(ctx context.Context, h *ExecutionHost, c control.SessionCommand, op control.RewindSession) (control.SessionReply, error) {
		return reply(h.copyConversation(ctx, c.RequestID, c.Session, op.Turn))
	})
}

// conversations are those of this host, also before its chat was opened.
func (h *ExecutionHost) conversations(ctx context.Context) (*HostSessions, error) {
	return h.nativeTransport.conversations(ctx, h)
}

func (s *HostSessions) conversation(id string) (HostConversation, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.known[id]
	return c, ok
}

func earlierID(c NativeConversation) string {
	return earlierPrefix + providerspec.Canonical(c.Provider) + "-" + decisionInputDigest([]byte("earlier conversation"), []byte(c.ID))[:32]
}

// EarlierConversation finds a conversation of the list. The ID is empty for one
// that only the provider has. One that is gone is model.ErrNotFound.
func (h *ExecutionHost) EarlierConversation(ctx context.Context, id string) (HostConversation, error) {
	sessions, err := h.conversations(ctx)
	if err != nil {
		return HostConversation{}, err
	}
	if c, ok := sessions.conversation(id); ok {
		return c, nil
	}
	if rest, ok := strings.CutPrefix(id, earlierPrefix); ok {
		provider, _, _ := strings.Cut(rest, "-")
		inventory, err := h.runtime.nativeSessions(ctx, provider)
		if err != nil {
			return HostConversation{}, err
		}
		for _, n := range inventory.Native {
			if earlierID(n) != id {
				continue
			}
			found := HostConversation{Provider: providerspec.Canonical(n.Provider), ProviderSession: n.SourceID, Title: n.Title, At: n.UpdatedAt}
			for _, c := range sessions.Conversations() {
				if c.Provider == found.Provider && c.ProviderSession == found.ProviderSession {
					return c, nil // it was continued here since the list was read
				}
			}
			return found, nil
		}
	}
	return HostConversation{}, fmt.Errorf("%w: there is no such conversation in this project; it may have been deleted", model.ErrNotFound)
}

// A provider-only conversation acquires a journal ID when first continued.
// Keep using its earlier label if the owner gave it one before that.
func (h *ExecutionHost) labelKey(c HostConversation, names hostlog.SessionNames) string {
	if len(names) > 0 && c.ProviderSession != "" {
		previous := earlierID(NativeConversation{Provider: c.Provider, ID: NativeConversationID(sessionProvider(c.Provider), h.runtime.ProjectRoot(), c.ProviderSession)})
		if _, ok := names[previous]; ok {
			return previous
		}
	}
	return c.ID
}

func (h *ExecutionHost) labelConversation(ctx context.Context, id string, op control.LabelSession) error {
	c, err := h.EarlierConversation(ctx, id)
	if err != nil {
		return err
	}
	s := h.Sessions()
	journal, err := s.openJournal(ctx, true)
	if err != nil {
		return err
	}
	if c.ID != "" {
		names := hostlog.SessionNames{}
		if err := eachHostRecord(ctx, journal, hostSessionIndex, names.Apply); err != nil {
			return err
		}
		id = h.labelKey(c, names)
	}
	var entry hostlog.Entry
	if op.OwnName != nil {
		name := strings.TrimSpace(*op.OwnName)
		// Apply the conversation's masks before writing the label, including
		// when its index key predates its local conversation ID.
		masked := s.messageOnWire(c.ID, hostlog.QueuedMessage{Text: hostlog.Payload(name)})
		if masked.Masked || redaction.RedactAll(name) != name {
			return fmt.Errorf("%w: choose a name without private information", model.ErrPolicyDenied)
		}
		entry = hostlog.NameSession(id, hostlog.Payload(name))
	} else {
		entry = hostlog.PinSession(id, *op.Pinned)
	}
	_, err = journal.Append(ctx, hostSessionIndex, entry)
	return err
}

func (h *ExecutionHost) listConversations(ctx context.Context, limit int) (*control.SessionList, error) {
	if limit == 0 {
		limit = hostListLimit
	}
	sessions, err := h.conversations(ctx)
	if err != nil {
		return nil, err
	}
	names := hostlog.SessionNames{}
	journal, err := sessions.Journal(ctx)
	if err == nil {
		err = eachHostRecord(ctx, journal, hostSessionIndex, names.Apply)
	}
	if err != nil && !errors.Is(err, model.ErrNotFound) {
		return nil, err
	}
	inventory, err := h.runtime.nativeSessions(ctx, "")
	if err != nil {
		return nil, err
	}
	type source struct{ provider, session string }
	kept := map[source]NativeConversation{}
	for _, n := range inventory.Native {
		kept[source{providerspec.Canonical(n.Provider), n.SourceID}] = n
	}
	list := &control.SessionList{Sessions: []control.SessionEntry{}}
	for _, u := range inventory.Unread {
		name, why := u.Provider, "could not be read"
		if spec, ok := providerspec.Lookup(name); ok {
			name = spec.Name
		}
		if u.NoGrant {
			why = "may not be read yet. To allow it for this project: /permission read allow " + u.Folder
		}
		list.Notes = append(list.Notes, control.Text(name+" history "+why))
	}
	for _, c := range sessions.Conversations() {
		entry, said, err := sessions.entry(ctx, c)
		if err != nil {
			return nil, err
		}
		label := names[h.labelKey(c, names)]
		entry.Pinned, entry.OwnName = label.Pinned, control.Text(label.Name)
		from := source{c.Provider, c.ProviderSession}
		if n, ok := kept[from]; ok && c.ProviderSession != "" {
			delete(kept, from)
			if entry.Title == "" {
				entry.Title = control.Text(n.Title)
			}
			if !said {
				said, entry.UpdatedAt = true, n.UpdatedAt
			}
		}
		// Keep a blank conversation only if it is open, needs recovery or was marked by the owner.
		if said || *entry.Open || entry.Recovery.State != "" || entry.Pinned || entry.OwnName != "" {
			list.Sessions = append(list.Sessions, entry)
		}
	}
	for from, n := range kept {
		id := earlierID(n)
		label := names[id]
		list.Sessions = append(list.Sessions, control.SessionEntry{Session: control.Ref(id), Pinned: label.Pinned, OwnName: control.Text(label.Name), Provider: control.Ref(from.provider),
			Title: control.Text(n.Title), UpdatedAt: n.UpdatedAt})
	}
	list.Sessions = slices.DeleteFunc(list.Sessions, func(e control.SessionEntry) bool { return !e.Session.Valid() || !e.Provider.Valid() })
	slices.SortFunc(list.Sessions, func(a, b control.SessionEntry) int {
		if a.Pinned != b.Pinned {
			if a.Pinned {
				return -1
			}
			return 1
		}
		return cmp.Or(b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.Session, b.Session))
	})
	if len(list.Sessions) > limit {
		list.Sessions, list.More = list.Sessions[:limit], true
	}
	return list, nil
}

// entry describes a conversation of the journal. said is false when nobody has
// written in it yet.
func (s *HostSessions) entry(ctx context.Context, c HostConversation) (entry control.SessionEntry, said bool, err error) {
	entry = control.SessionEntry{Session: control.Ref(c.ID), Provider: control.Ref(c.Provider), Title: control.Text(c.Title), UpdatedAt: c.At, Own: c.Role == HostRoleSession,
		Recovery: control.SessionRecovery{State: string(c.Recovery.State), Reason: control.Text(c.Recovery.Reason)}}
	s.mu.Lock()
	open := s.open[c.ID]
	s.mu.Unlock()
	running := open != nil
	entry.Open = &running
	if running {
		_, back := goesBack(open.driver)
		can := open.driver.Capabilities().Fork
		entry.Copy, entry.Rewind = &can, &back
	}
	journal, err := s.Journal(ctx)
	if err != nil {
		return entry, false, err
	}
	first, err := ReadSessionTranscript(ctx, journal, hostlog.TranscriptCursor{Session: c.ID, HostEpoch: journal.HostEpoch()}, hostTitleRecords)
	if errors.Is(err, hostlog.ErrNoSession) {
		return entry, false, nil
	}
	if err != nil {
		return entry, false, err
	}
	if first.CutThrough > 0 {
		left, err := cutSnapshot(ctx, journal, c.ID)
		if err != nil {
			return entry, false, err
		}
		if entry.Title == "" {
			entry.Title = control.Text(left.Title)
		}
		if !left.Last.IsZero() {
			entry.UpdatedAt = left.Last
		}
	}
	order := "" // the title when there is nothing but orders to Marshal
	for _, r := range first.Records {
		if r.State == "" || r.Carried {
			continue
		}
		said = true
		if r.Own {
			order = cmp.Or(order, titleOfMessage(r.Turn.Text))
		} else if entry.Title == "" {
			entry.Title = control.Text(titleOfMessage(r.Turn.Text))
		}
	}
	entry.Title = cmp.Or(entry.Title, control.Text(order))
	if said = said || first.CutThrough > 0 || first.Head > uint64(len(first.Records)); !said {
		return entry, false, nil
	}
	last, err := journal.ReadFeedBefore(ctx, c.ID, math.MaxInt64, 1)
	if err != nil {
		return entry, false, err
	}
	if len(last.Records) > 0 {
		entry.UpdatedAt = last.Records[len(last.Records)-1].At
	}
	return entry, true, nil
}

// opened is the entry of a conversation after an operation on it.
func (h *ExecutionHost) opened(ctx context.Context, id string) (*control.SessionEntry, error) {
	sessions, err := h.conversations(ctx)
	if err != nil {
		return nil, err
	}
	c, ok := sessions.conversation(id)
	if !ok {
		return nil, fmt.Errorf("%w: there is no such conversation", model.ErrNotFound)
	}
	entry, _, err := sessions.entry(ctx, c)
	return &entry, err
}

// requestedConversation is the ID of a conversation that a request makes. The
// same request after a restart of the host finds what it made before.
func requestedConversation(request string) string {
	return "chat-" + decisionInputDigest([]byte("conversation of a request"), []byte(request))[:32]
}

// newConversation starts one. Without a provider it is the Marshal's, which the
// Board opens with its permissions and tools.
func (h *ExecutionHost) newConversation(ctx context.Context, request string, op control.NewSession) (_ *control.SessionEntry, failed error) {
	if op.Provider == "" {
		return h.openMarshalChat(ctx, "", op.Last)
	}
	launch := HostLaunch{ID: requestedConversation(request), Role: HostRoleSession, Provider: string(op.Provider), Folders: op.Folders, Settings: op.Settings}
	if op.Worker != "" {
		notOpened, err := h.takeOver(ctx, &launch, op)
		if err != nil {
			return nil, err
		}
		defer func() {
			if failed != nil {
				failed = errors.Join(failed, notOpened())
			}
		}()
	} else if op.From != "" {
		from, err := h.EarlierConversation(ctx, string(op.From))
		switch {
		case err != nil:
			return nil, err
		case from.Provider != providerspec.Canonical(launch.Provider):
			return nil, fmt.Errorf("%w: this conversation is with another provider", model.ErrInvalid)
		case from.ID != "" && from.Role != HostRoleSession:
			return nil, fmt.Errorf("%w: this is the Marshal's own conversation; /sessions opens it", model.ErrConflict)
		case from.ID != "" && len(op.Folders)+len(op.Settings) > 0:
			return nil, fmt.Errorf("%w: more folders and launch settings can be named only when a conversation is opened for the first time", model.ErrInvalid)
		case from.ID != "":
			return h.continueConversation(ctx, from.ID)
		}
		launch.ProviderSession = from.ProviderSession
	} else {
		var err error
		if launch.Model, err = h.ownModel(ctx, launch.Provider); err != nil {
			return nil, err
		}
	}
	sessions, err := h.conversations(ctx)
	if err != nil {
		return nil, err
	}
	c, err := sessions.Launch(ctx, launch)
	if err != nil {
		return nil, err
	}
	return h.opened(ctx, c.ID())
}

// ownModel is the model the owner has chosen for this provider in Marshal, or
// empty for the provider's own choice.
func (h *ExecutionHost) ownModel(ctx context.Context, provider string) (string, error) {
	var chosen model.ExecutionModelPreference
	var err error
	switch providerspec.Canonical(provider) {
	case "claude":
		chosen, err = h.runtime.ClaudeModelPreference(ctx)
	case "codex":
		chosen, err = h.runtime.CodexModelPreference(ctx)
	case "opencode":
		return h.runtime.OpenCodeModel(ctx), nil
	}
	if errors.Is(err, model.ErrNotFound) {
		err = nil
	}
	return chosen.Model, err
}

// EarlierConversationID names a conversation that a provider keeps, as the list
// of conversations does.
func EarlierConversationID(c NativeConversation) string { return earlierID(c) }

// OnlyProviderHas reports that a conversation of the list was never open in Marshal.
func OnlyProviderHas(id string) bool { return strings.HasPrefix(id, earlierPrefix) }

// continueConversation goes on with an earlier conversation. One that is open
// already stays as it is: a second terminal never starts a second provider.
func (h *ExecutionHost) continueConversation(ctx context.Context, id string) (*control.SessionEntry, error) {
	sessions, err := h.conversations(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := sessions.Session(id); err == nil {
		return h.opened(ctx, id)
	}
	if c, ok := sessions.conversation(id); ok {
		role, _, err := sessions.LaunchedAs(ctx, id)
		if err != nil {
			return nil, err
		}
		if role == HostRoleSession {
			start, err := sessions.StartAgain(c)
			if err != nil {
				return nil, err
			}
			start.Again = true // the owner asked
			if _, err := sessions.Open(ctx, start); err != nil {
				return nil, err
			}
			return h.opened(ctx, id)
		}
	}
	return h.openMarshalChat(ctx, id, false)
}

// turnForker is a driver whose provider can copy a conversation up to the turn
// before a message.
type turnForker interface {
	ForkBefore(ctx context.Context, ref chattransport.SessionRef, message string) (chattransport.SessionRef, error)
}

func goesBack(d chattransport.SessionDriver) (turnForker, bool) {
	if hosted, ok := d.(*hostedDriver); ok {
		d = hosted.SessionDriver
		if b := hosted.bridged(); b != nil {
			run, err := b.opened()
			if err != nil {
				return nil, false
			}
			d = run.SessionDriver
		}
	}
	back, ok := d.(turnForker)
	return back, ok
}

// copyConversation makes a new conversation with the same history and opens it.
// With a turn it has the history before that turn, which is how the owner goes
// back. The first conversation stays as it is, and no file is changed.
func (h *ExecutionHost) copyConversation(ctx context.Context, request, id string, before control.Ref) (*control.SessionEntry, error) {
	sessions, err := h.conversations(ctx)
	if err != nil {
		return nil, err
	}
	made := requestedConversation(request)
	if _, done := sessions.conversation(made); !done {
		if err := sessions.fork(ctx, id, made, before); err != nil {
			return nil, err
		}
	}
	entry, err := h.continueConversation(ctx, made)
	if err != nil {
		return nil, fmt.Errorf("the copy was made and is in the list of conversations, but it did not open: %w", err)
	}
	return entry, nil
}

func (s *HostSessions) fork(ctx context.Context, id, made string, before control.Ref) error {
	if _, ok := s.conversation(id); !ok {
		return fmt.Errorf("%w: there is no such conversation", model.ErrNotFound)
	}
	c, err := s.Session(id)
	if err != nil {
		return fmt.Errorf("%w: open this conversation first", model.ErrUnavailable)
	}
	name := c.provider
	if spec, ok := providerspec.Lookup(name); ok {
		name = spec.Name
	}
	back, can := goesBack(c.driver)
	if before == "" {
		can = c.driver.Capabilities().Fork
	}
	conversation := c.State().Conversation
	switch {
	case !can && before == "":
		return fmt.Errorf("%w: %s does not offer to copy this conversation", model.ErrUnavailable, name)
	case !can:
		return fmt.Errorf("%w: %s does not offer to go back to an earlier message in this conversation", model.ErrUnavailable, name)
	case c.busy():
		return fmt.Errorf("%w: the agent is still working on a message; wait for its answer or stop it first", model.ErrConflict)
	case conversation.ProviderSession == "":
		return fmt.Errorf("%w: nothing was said in this conversation yet", model.ErrUnavailable)
	}
	shown, err := s.shown(ctx, id)
	if err != nil {
		return err
	}
	ref := chattransport.SessionRef{ID: conversation.ProviderSession}
	if before == "" {
		ref, err = c.driver.Fork(ctx, ref)
	} else {
		var message string
		if shown, message, err = cutBefore(shown, before); err == nil {
			ref, err = back.ForkBefore(ctx, ref, message)
		}
	}
	if err != nil {
		switch {
		case errors.Is(err, chattransport.ErrTurnBusy):
			err = fmt.Errorf("%w: %w", model.ErrConflict, err)
		case errors.Is(err, chattransport.ErrRefused):
			// Otherwise a client takes the refusal for a lost answer and asks again.
			err = fmt.Errorf("%w: %s", model.ErrUnavailable, strings.TrimPrefix(err.Error(), chattransport.ErrRefused.Error()+": "))
		}
		return c.outbox.maskError(err)
	}
	as, err := s.launchedAs(ctx, id)
	if err != nil {
		return err
	}
	if err := s.show(ctx, made, shown); err != nil {
		return err
	}
	if as.Role != "" {
		if err := s.noteLaunch(ctx, made, as); err != nil {
			return err
		}
	}
	title := conversation.Title
	if title != "" {
		title += " (copy)"
	}
	// Last, so that a copy in the list is a whole one.
	if err := s.note(ctx, HostConversation{ID: made, Provider: conversation.Provider, ProviderSession: ref.ID, Generation: conversation.Generation, Title: title, Role: as.Role, Connection: conversation.Connection}); err != nil {
		return err
	}
	return s.mark(ctx, made, max(conversation.Generation, 1), hostlog.CheckpointEnded, "")
}

// shown reads the whole displayed transcript of a conversation. One whose old text
// was removed is refused: a copy would lack its beginning, while the provider's own
// copy has it.
func (s *HostSessions) shown(ctx context.Context, id string) ([]hostlog.TranscriptRecord, error) {
	all, cut, err := s.kept(ctx, id)
	if err == nil && cut {
		return nil, fmt.Errorf("%w: %w", model.ErrUnavailable, ErrTranscriptCut)
	}
	return all, err
}

// kept reads what is saved of the displayed transcript of a conversation. cut
// says that older text was removed to make room.
func (s *HostSessions) kept(ctx context.Context, id string) (all []hostlog.TranscriptRecord, cut bool, err error) {
	journal, err := s.Journal(ctx)
	if err != nil {
		return nil, false, err
	}
	cursor := hostlog.TranscriptCursor{Session: id, HostEpoch: journal.HostEpoch()}
	for {
		page, err := journal.ReadTranscript(ctx, cursor, 1000)
		if errors.Is(err, hostlog.ErrNoSession) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		cut = page.CutThrough > 0
		all = append(all, page.Records...)
		if cursor = page.Next; cursor.Seq >= page.Head || len(page.Records) == 0 {
			return all, cut, nil
		}
	}
}

// cutBefore leaves out a turn and everything after it. It also returns the ID
// under which the provider got the message of that turn; see beginTurn.
func cutBefore(shown []hostlog.TranscriptRecord, turn control.Ref) (kept []hostlog.TranscriptRecord, message string, err error) {
	earlier := map[string]bool{}
	for i, r := range shown {
		p, err := decodeTranscript(r)
		if err != nil {
			return nil, "", err
		}
		if p.State == "" {
			continue
		}
		if journalRef(p.Turn) != turn {
			earlier[p.Turn] = earlier[p.Turn] || !p.Carried && !p.Own
			continue
		}
		if p.Own {
			return nil, "", fmt.Errorf("%w: Marshal carried out this order itself; go back to a message that the agent got", model.ErrInvalid)
		}
		if p.Notice {
			return nil, "", fmt.Errorf("%w: Marshal itself asked the agent for this answer; go back to a message of yours", model.ErrInvalid)
		}
		if p.Carried {
			return nil, "", fmt.Errorf("%w: this message was sent before this agent took over; go back in the earlier conversation of /sessions", model.ErrInvalid)
		}
		if !slices.Contains(slices.Collect(maps.Values(earlier)), true) {
			return nil, "", fmt.Errorf("%w: this is the first message; start a new conversation instead", model.ErrInvalid)
		}
		message = p.Turn
		if at := strings.LastIndexByte(message, '~'); at > 0 && earlier[message[:at]] {
			if _, no := strconv.Atoi(message[at+1:]); no == nil {
				message = message[:at]
			}
		}
		return shown[:i], message, nil
	}
	return nil, "", fmt.Errorf("%w: there is no such message in this conversation", model.ErrNotFound)
}

// show writes a transcript into a new conversation. What an earlier attempt of
// the same request wrote is not written again.
func (s *HostSessions) show(ctx context.Context, id string, records []hostlog.TranscriptRecord) error {
	journal, err := s.Journal(ctx)
	if err != nil {
		return err
	}
	written, err := s.shown(ctx, id)
	if err != nil {
		return err
	}
	if len(written) > len(records) {
		return fmt.Errorf("%w: an earlier attempt at this copy did not end; ask for a new one", model.ErrConflict)
	}
	// Ten of the largest records fit into one append.
	for batch := range slices.Chunk(records[len(written):], 10) {
		entries := make([]hostlog.TranscriptEntry, len(batch))
		for i, r := range batch {
			payload, err := transcriptPayloadAt(r)
			if err != nil {
				return err
			}
			entries[i] = hostlog.TranscriptEntry{Shown: true, Entry: hostlog.Entry{Generation: r.Generation, Turn: r.Turn, Call: r.Call, Kind: r.Kind, Payload: payload}}
		}
		if _, err := journal.AppendTranscript(ctx, id, entries...); err != nil {
			return err
		}
	}
	return nil
}
