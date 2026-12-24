package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
)

// /claude, /codex, /agy and /opencode open a conversation of the owner's own,
// beside the Marshal's. The Marshal host runs it like any other conversation, and
// this file draws it over the whole window: what is said, what the provider asks
// and its own commands, models and modes. Words typed here go to that provider
// only. They are never an order to the Marshal.

// handState is the conversation of the owner's own that this window has.
type handState struct {
	mu    sync.Mutex
	open  *handSession
	shown bool
}

type handSession struct {
	w        *Workspace
	id       string
	provider string
	name     string
	folders  []string
	client   journalClient
	cancel   context.CancelFunc

	mu     sync.Mutex
	view   chat.View
	box    composerState // the menus and the earlier messages of the message box
	cursor control.JournalCursor
	turn   control.Ref // the message the agent works on, or empty
	facts  *control.SessionFacts
	asks   []control.PermissionRequest
	// asked is the request that answers and picked belong to. told are the
	// requests that were mentioned on the Board while this was not shown.
	asked   control.Ref
	told    map[control.Ref]bool
	drawn   handCard // the card on the screen, since drawnAt
	drawnAt time.Time
	spots   []handSpot // what a click reaches in the drawn frame
	pick    handPick
	calls   map[string]*handCall
	printed []string    // calls that have ended since newOutputs
	cut     control.Ref // the turn that ended before its answer was complete
	earlier *control.SessionEntry
	answers []chattransport.Answer
	picked  []string // of the question that takes several answers
	heard   int      // entries already offered to the memory
	imports func(importer.SessionTranscript) error
	silent  bool // the host could not be read

	lost     *control.QueuedMessage // its outcome is not known; see hand_lost.go
	behind   int                    // messages that wait for the owner's word about it
	settling control.Ref            // the lost message that the owner has just answered for
}

// handCard is what a key answers: one request, one of its questions, or a lost
// message.
type handCard struct {
	ask      control.Ref
	lost     control.Ref
	question int
}

// handOpen is what the owner asked for.
type handOpen struct {
	from     string   // an earlier conversation of the list
	folders  []string // more folders
	settings []string // launch settings of the provider, such as search=on
	model    string
	text     string // the first message
	fresh    bool   // a new one, even when one is open
	copy     bool   // a copy of from
	worker   string // the attempt of a worker that has ended, to go on in its folder
	anew     bool   // with a new conversation there
}

const (
	// handCardSettles is how long a card is on the screen before a key answers
	// it. The key may have been meant for the message the owner was writing.
	handCardSettles = 500 * time.Millisecond
	handCardLines   = 12
)

// openHandSession opens a conversation with a provider, or comes back to the one
// that is open.
func (w *Workspace) openHandSession(ctx context.Context, provider string, want handOpen) (answer string, err error) {
	defer func() { err = inItsOwnWords(ctx, err) }()
	provider = canonicalNeutralProvider(provider)
	name := providerDisplayName(provider)
	if w.terminal == nil || !w.terminal.IsTerminal() {
		hint := fmt.Sprintf("use /%s exec for batch tasks", provider)
		if provider == "opencode" || provider == "agy" {
			hint = "open marshal tui in a terminal, then retry /" + provider
		}
		return "", fmt.Errorf("a conversation with %s requires an interactive terminal; %s", name, hint)
	}
	if commandSourceOf(ctx) == commandSourceWeb {
		return "", fmt.Errorf("a conversation with %s opens in Marshal's terminal; type the command there", name)
	}
	binary, err := project.FindBinary(provider)
	if err != nil {
		return "", fmt.Errorf("%w; Install %s and make %s available on PATH, then retry", err, name, provider)
	}
	session, op := "", control.SessionOperation(nil)
	var earlier *control.SessionEntry
	if want.from == "" && want.worker == "" && !want.fresh && len(want.folders)+len(want.settings) == 0 && want.model == "" {
		id, last, err := w.openOwnConversation(ctx, provider)
		if err != nil {
			return "", err
		}
		earlier = last
		if id != "" {
			session, op = id, control.ResumeSession{}
		}
	}
	if op == nil {
		if err := w.preflightProviderAuth(ctx, provider, binary, nil); err != nil {
			if in, _ := app.HostSignIn(provider); in != nil {
				return "", fmt.Errorf("%s is not signed in; /%s login signs in, in this terminal: %w", name, provider, err)
			}
			return "", err
		}
		op = control.NewSession{Provider: control.Ref(provider), From: control.Ref(want.from), Folders: want.folders, Settings: want.settings,
			Worker: control.Ref(want.worker), Anew: want.anew}
	}
	reply, err := w.sessionOperation(ctx, session, op)
	if err == nil && want.copy && reply.Session != nil {
		reply, err = w.sessionOperation(ctx, string(reply.Session.Session), control.CopySession{})
	}
	if err != nil {
		return "", err
	}
	if reply.Session == nil {
		return "", errors.New("the Marshal host did not say which conversation it opened")
	}
	s, err := w.showHandSession(ctx, *reply.Session, want.folders)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	s.earlier = earlier
	s.mu.Unlock()
	if want.model != "" {
		s.choose(ctx, control.ChooseModel{Model: control.Ref(want.model)}, "model", want.model)
	}
	if want.text != "" {
		s.say(ctx, want.text)
	}
	return fmt.Sprintf("Your own conversation with %s is open. F11 returns to Marshal and leaves it running; /%s comes back to it.", name, provider), nil
}

// openOwnConversation finds the owner's own conversation with this provider that
// runs in the host: of several the one that this window had last. Without one,
// earlier is the newest in which something was said.
func (w *Workspace) openOwnConversation(ctx context.Context, provider string) (open string, earlier *control.SessionEntry, err error) {
	reply, err := w.sessionOperation(ctx, "", control.ListSessions{})
	if err != nil || reply.Sessions == nil {
		return "", nil, err
	}
	last := ""
	w.hand.mu.Lock()
	if w.hand.open != nil {
		last = w.hand.open.id
	}
	w.hand.mu.Unlock()
	for _, s := range reply.Sessions.Sessions {
		if !s.Own || string(s.Provider) != provider {
			continue
		}
		if s.Open != nil && *s.Open {
			if open == "" || string(s.Session) == last {
				open = string(s.Session)
			}
			continue
		}
		if s.Title == "" && s.OwnName == "" {
			continue // nothing was said in it
		}
		if earlier == nil || s.UpdatedAt.After(earlier.UpdatedAt) {
			earlier = &s
		}
	}
	if open != "" {
		return open, nil, nil
	}
	return "", earlier, nil
}

// lastOwnConversation is the newest conversation with this provider that is not
// the Marshal's.
func (w *Workspace) lastOwnConversation(ctx context.Context, provider string) (string, error) {
	reply, err := w.sessionOperation(ctx, "", control.ListSessions{})
	if err != nil {
		return "", err
	}
	if reply.Sessions != nil {
		for _, s := range reply.Sessions.Sessions {
			if string(s.Provider) == provider && (s.Own || app.OnlyProviderHas(string(s.Session))) {
				return string(s.Session), nil
			}
		}
	}
	return "", fmt.Errorf("%w: there is no earlier conversation with %s here; /%s starts one", model.ErrNotFound, providerDisplayName(provider), provider)
}

// showHandSession draws a conversation that the host has open.
func (w *Workspace) showHandSession(ctx context.Context, entry control.SessionEntry, folders []string) (*handSession, error) {
	client := w.journalClient()
	if client == nil {
		return nil, errNoChatHost
	}
	id := string(entry.Session)
	w.hand.mu.Lock()
	if s := w.hand.open; s != nil && s.id == id {
		w.hand.shown = true
		w.hand.mu.Unlock()
		w.requestRepaint()
		return s, nil
	}
	s := &handSession{w: w, id: id, provider: string(entry.Provider), name: providerDisplayName(string(entry.Provider)), folders: folders,
		client: client, told: map[control.Ref]bool{}}
	s.view.SetFocused(true)
	if w.runtime != nil {
		imported := 0
		s.imports = w.nativeMemoryConsume(w.workers.context(), w.runtime, &imported)
	}
	var follow context.Context
	follow, s.cancel = context.WithCancel(w.workers.context())
	before := w.hand.open
	w.hand.open, w.hand.shown = s, true
	w.hand.mu.Unlock()
	if before != nil {
		before.cancel()
	}
	if !w.startBackground(follow, s.follow) {
		s.cancel()
		return nil, context.Canceled
	}
	w.requestRepaint()
	return s, nil
}

// handShown is the conversation that has the window now. A question of Marshal
// itself comes first; the conversation is back when it is answered.
func (w *Workspace) handShown() *handSession {
	w.hand.mu.Lock()
	s := w.hand.open
	if !w.hand.shown {
		s = nil
	}
	w.hand.mu.Unlock()
	if s == nil || w.splitHeld() {
		return nil
	}
	if asking, _ := w.quitAsking(); asking != 0 {
		return nil
	}
	return s
}

func (w *Workspace) hideHandSession() {
	w.hand.mu.Lock()
	w.hand.shown = false
	w.hand.mu.Unlock()
	w.requestRepaint()
}

// handNotDrawn is a frame without the conversation: hidden, or behind a question
// of the Board. Its card has to be read anew when it is back.
func (w *Workspace) handNotDrawn() {
	w.hand.mu.Lock()
	s := w.hand.open
	w.hand.mu.Unlock()
	if s != nil {
		s.mu.Lock()
		s.drawn = handCard{}
		s.mu.Unlock()
	}
}

// leaveHandSession is for a conversation that the owner has closed.
func (w *Workspace) leaveHandSession(s *handSession) {
	w.hand.mu.Lock()
	if w.hand.open == s {
		w.hand.open, w.hand.shown = nil, false
	}
	w.hand.mu.Unlock()
	s.cancel()
	w.RecordActivity(fmt.Sprintf("Your own conversation with %s is closed. /sessions still has it.", s.name))
	w.requestRepaint()
}

// follow reads what the host has about the conversation, and then all that is
// new, until this window shows another one or closes.
func (s *handSession) follow(ctx context.Context) {
	ctx = s.w.hostOwnerContext(ctx)
	for ctx.Err() == nil {
		events, err := s.client.Subscribe(ctx, control.Cursor{})
		if err == nil {
			// After the subscription, so that nothing falls between the two.
			s.refresh(ctx)
			for e := range events.Events() {
				news := s.concerns(e)
				for more := true; more; {
					select {
					case e, more = <-events.Events():
						news = news || more && s.concerns(e)
					default:
						more = false
					}
				}
				if news {
					s.refresh(ctx)
				}
			}
			events.Close()
		}
		select {
		case <-ctx.Done():
		case <-time.After(clientChatPause):
		}
	}
}

func (s *handSession) concerns(e control.Event) bool {
	return e.Kind == control.ResyncRequired || e.TargetID == s.id || e.TargetID == "permissions"
}

func (s *handSession) ask(ctx context.Context, op control.SessionOperation) (control.SessionReply, error) {
	return s.client.SessionOperation(ctx, control.SessionCommand{ProjectID: s.w.runtime.ProjectIdentity(), Session: s.id, Operation: op})
}

func (s *handSession) refresh(ctx context.Context) {
	err := s.readJournal(ctx)
	if errors.Is(err, model.ErrNotFound) {
		err = nil // nothing was said yet
	}
	if ctx.Err() != nil {
		return
	}
	s.newOutputs()
	facts, factsErr := s.ask(ctx, control.ReadFacts{})
	list, listErr := s.client.SessionOperation(ctx, control.SessionCommand{ProjectID: s.w.runtime.ProjectIdentity(), Operation: control.ListPermissions{}})
	if err == nil && errors.Is(factsErr, model.ErrUnavailable) && s.closedElsewhere(ctx) {
		s.w.leaveHandSession(s)
		return
	}
	if err == nil {
		s.readLost(ctx)
	}
	var tell []control.PermissionRequest
	shown := s.w.handShown() == s
	s.mu.Lock()
	if s.silent != (err != nil) {
		s.silent = err != nil
		if s.silent {
			s.noteLocked(chat.Error, "This conversation cannot be read from the Marshal host now. Marshal goes on trying.")
		}
	}
	if factsErr == nil && facts.Facts != nil {
		s.facts = facts.Facts
	}
	if listErr == nil && list.Permissions != nil {
		s.asks = slices.DeleteFunc(slices.Clone(list.Permissions.Requests), func(r control.PermissionRequest) bool { return string(r.Session) != s.id })
		s.firstAskLocked()
		for _, r := range s.asks {
			if !shown && !s.told[r.ID] {
				s.told[r.ID] = true
				tell = append(tell, r)
			}
		}
	}
	lost := s.lost != nil && !shown && !s.told[s.lost.ID]
	if lost {
		s.told[s.lost.ID] = true
	}
	learned := s.learnedLocked()
	s.mu.Unlock()
	if lost {
		s.w.RecordActivity(fmt.Sprintf("An answer of %s was cut off in your own conversation, and it waits for your choice. /%s shows it.", s.name, s.provider))
	}
	if len(tell) > 0 {
		s.w.RecordActivity(fmt.Sprintf("%s waits for your answer in your own conversation. /%s shows it.", s.name, s.provider))
	}
	if learned != nil {
		s.remember(*learned)
	}
	s.w.requestRepaint()
}

// closedElsewhere reports that the host lists the conversation as closed: the
// owner ended it in another window. A draft here keeps it on the screen, so that
// no text is lost.
func (s *handSession) closedElsewhere(ctx context.Context) bool {
	s.mu.Lock()
	had, draft := s.facts != nil, s.view.Text()
	s.mu.Unlock()
	if !had || strings.TrimSpace(draft) != "" {
		return false
	}
	reply, err := s.client.SessionOperation(ctx, control.SessionCommand{ProjectID: s.w.runtime.ProjectIdentity(), Operation: control.ListSessions{}})
	if err != nil || reply.Sessions == nil {
		return false
	}
	return slices.ContainsFunc(reply.Sessions.Sessions, func(e control.SessionEntry) bool {
		return string(e.Session) == s.id && e.Open != nil && !*e.Open
	})
}

// firstAskLocked follows a change of the request that waits first.
func (s *handSession) firstAskLocked() {
	first := control.Ref("")
	if len(s.asks) > 0 {
		first = s.asks[0].ID
	}
	if first == "" || first != s.asked {
		s.asked, s.answers, s.picked = first, nil, nil
	}
}

func (s *handSession) readJournal(ctx context.Context) error {
	for {
		s.mu.Lock()
		cursor := s.cursor
		s.mu.Unlock()
		reply, err := s.ask(ctx, control.ReadJournal{After: cursor})
		if err != nil {
			return err
		}
		if reply.Journal == nil {
			return model.ErrUnavailable
		}
		page := *reply.Journal
		s.mu.Lock()
		if page.Reset != control.JournalContinues && cursor != (control.JournalCursor{}) {
			// Another run of the host, or a cut: what is shown is read again.
			old := s.view
			s.view, s.cursor, s.turn, s.heard = chat.View{}, control.JournalCursor{}, "", 0
			s.calls, s.printed, s.cut = nil, nil, ""
			s.view.SetFocused(true)
			s.view.KeepDraft(&old)
			s.mu.Unlock()
			continue
		}
		for _, r := range page.Records {
			s.recordLocked(r)
		}
		s.cursor = page.Next
		s.mu.Unlock()
		if page.Next.Seq >= page.Head || page.Next == cursor {
			return nil
		}
	}
}

// recordLocked draws one record of the journal.
func (s *handSession) recordLocked(r control.JournalRecord) {
	v, at, text := &s.view, r.At.Local(), string(r.Text)
	switch r.State {
	case "queued", "running":
		drawn := slices.ContainsFunc(v.Entries(), func(e chat.Entry) bool {
			return e.MessageID != "" && (e.Role == chat.You || e.Role == chat.Note) && consoleTurnMessage(string(r.Turn), e.MessageID)
		})
		if !drawn {
			v.Append(chat.Entry{Role: chat.You, At: at, Text: text, MessageID: string(r.Turn)})
		}
		if r.State == "running" {
			s.turn = r.Turn
			v.SetThinking(true)
		}
		return
	case "refused", "interrupted":
		s.endLocked()
		if r.State == "refused" {
			s.noteAtLocked(chat.Error, at, s.name+" did not take this message.")
		} else {
			s.cutOffLocked(at, r)
		}
		return
	}
	switch kind := chattransport.EventKind(r.Kind); kind {
	case chattransport.EventTextDelta, chattransport.EventText:
		if r.ParentCall != "" || text == "" {
			return
		}
		if kind == chattransport.EventText {
			v.Final(at, string(r.Message), text)
		} else {
			v.Delta(at, string(r.Message), text)
		}
	case chattransport.EventToolUse:
		if text == "" {
			text = string(r.Detail)
		}
		v.ToolUse(at, string(r.Call), chattransport.OneLine(r.Tool, 100), chattransport.OneLine(text, 200))
		s.callLocked(r.Call, r.Seq)
	case chattransport.EventToolResult:
		failure := ""
		if r.Failed {
			failure = cmp.Or(chattransport.OneLine(text, 200), "failed")
		}
		v.ToolResult(string(r.Call), failure, r.Failed)
		if r.HasOutput {
			s.printedLocked(r.Call)
		}
	case chattransport.EventResult:
		s.endLocked()
		if r.Failed {
			switch {
			case r.Turn != "" && r.Turn == s.cut: // the turn has said so already
			case text == "interrupted":
				s.noteAtLocked(chat.Note, at, "Stopped.")
			default:
				s.noteAtLocked(chat.Error, at, cmp.Or(text, unsaidEnding(chattransport.Event{Kind: kind, IsError: true})))
			}
		}
	case chattransport.EventError, chattransport.EventSession:
		switch {
		case r.Note != "":
			s.noteAtLocked(chat.Note, at, string(r.Detail))
		case kind == chattransport.EventError:
			s.noteAtLocked(chat.Error, at, cmp.Or(text, unsaidEnding(chattransport.Event{Kind: kind})))
		}
	case chattransport.EventExit:
		s.endLocked()
		s.noteAtLocked(chat.Note, at, s.name+" has ended here. Your next message starts it again with this conversation.")
	}
}

// cutOffLocked says why an answer ends in the middle. A note that stands right
// before it, such as one about a refused step, has said it.
func (s *handSession) cutOffLocked(at time.Time, r control.JournalRecord) {
	s.cut = r.Turn
	line := vm.CutOffLine(r.CutBy)
	if entries := s.view.Entries(); line == "" && len(entries) > 0 && entries[len(entries)-1].Role != chat.Note {
		line = "This answer ended before it was complete."
	}
	if line != "" {
		s.noteAtLocked(chat.Note, at, line)
	}
}

func (s *handSession) endLocked() {
	s.turn = ""
	s.view.EndTurn()
	s.view.SetThinking(false)
}

func (s *handSession) noteAtLocked(role chat.Role, at time.Time, text string) {
	s.view.Append(chat.Entry{Role: role, At: at, Text: redactChatText(cleanBoard(text), s.w.consoleThreadSecrets())})
}

func (s *handSession) noteLocked(role chat.Role, text string) { s.noteAtLocked(role, time.Now(), text) }

func (s *handSession) note(role chat.Role, text string) {
	s.mu.Lock()
	s.noteLocked(role, text)
	s.mu.Unlock()
	s.w.requestRepaint()
}

// learnedLocked is the conversation as it is after a finished answer, for the
// project's memory and the channel, or nil when there is nothing new.
func (s *handSession) learnedLocked() *importer.SessionTranscript {
	entries := s.view.Entries()
	if s.turn != "" || len(entries) == s.heard || s.facts == nil || s.facts.ConversationID == "" {
		return nil
	}
	s.heard = len(entries)
	tr := importer.SessionTranscript{SessionID: string(s.facts.ConversationID), Provider: s.provider, CWD: s.w.providerRoot()}
	for _, e := range entries {
		role := ""
		switch e.Role {
		case chat.You:
			role = "user"
		case chat.Marshal:
			role = "assistant"
		default:
			continue
		}
		tr.Messages = append(tr.Messages, importer.Message{Role: role, Content: e.Text, Timestamp: e.At})
		tr.Timestamp = e.At
	}
	if len(tr.Messages) == 0 {
		return nil
	}
	return &tr
}

// remember offers the conversation to the memory as candidates for the owner's
// review, and to the channel that the other agents read.
func (s *handSession) remember(tr importer.SessionTranscript) {
	var failed error
	if s.imports != nil {
		failed = s.imports(tr)
	}
	root := s.w.providerRoot()
	provider := s.provider
	if provider == "agy" {
		provider = "antigravity"
	}
	if channel, _ := loadChannelConfig(root); channel.joins(provider) {
		stream, err := openStream(root)
		if err == nil {
			err = publishNativeTranscript(stream, provider, tr)
		}
		failed = errors.Join(failed, err)
	}
	if failed != nil {
		s.w.logTUIError("remember a conversation", failed)
	}
}

// say sends a message of the owner. The journal has it when the host took it.
func (s *handSession) say(ctx context.Context, text string) {
	turn := chattransport.NewTurn(text)
	turn.Owner = true
	s.mu.Lock()
	s.view.ScrollEnd()
	s.view.Append(chat.Entry{Role: chat.You, At: time.Now(), Text: text, MessageID: turn.ID})
	s.view.SetThinking(s.lost == nil)
	s.mu.Unlock()
	s.w.requestRepaint()
	s.w.startBackground(s.w.workers.context(), func(ctx context.Context) {
		ctx = s.w.hostOwnerContext(ctx)
		sender := newClientChat(s.w.executionClient, s.client, s.w.runtime.ProjectIdentity(), s.id, s.provider)
		defer sender.Close()
		err := sender.Send(ctx, turn)
		if err == nil || ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		if s.turn == "" {
			s.view.SetThinking(false)
		}
		if errors.Is(err, chattransport.ErrRefused) {
			if s.view.Text() == "" {
				s.view.SetDraft(text, len([]rune(text)))
			}
			s.noteLocked(chat.Error, "Not sent: "+chattransport.OneLine(err.Error(), 300))
		} else {
			s.noteLocked(chat.Error, "It is not known whether this message arrived: "+chattransport.OneLine(err.Error(), 300)+". Look at the conversation before you send it again.")
		}
		s.mu.Unlock()
		s.w.requestRepaint()
	})
}

// do carries out an operation of this conversation and says when it is refused.
func (s *handSession) do(op control.SessionOperation, then func(control.SessionReply)) {
	s.w.startBackground(s.w.workers.context(), func(ctx context.Context) {
		reply, err := s.w.sessionOperation(ctx, s.id, op)
		if err != nil {
			s.note(chat.Error, err.Error())
			return
		}
		if then != nil {
			then(reply)
		}
		s.w.requestRepaint()
	})
}

func (s *handSession) choose(_ context.Context, op control.SessionOperation, what, value string) {
	s.do(op, func(reply control.SessionReply) {
		s.mu.Lock()
		if reply.Facts != nil {
			s.facts = reply.Facts
		}
		s.noteLocked(chat.Note, fmt.Sprintf("The %s is set to %s for this conversation.", what, value))
		s.mu.Unlock()
	})
}

// order carries out a line that starts with "/". The provider's commands come
// first here; a command that only Marshal has is given to Marshal.
func (s *handSession) order(ctx context.Context, line string) {
	word, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
	name, rest := strings.TrimPrefix(word, "/"), strings.TrimSpace(rest)
	s.mu.Lock()
	facts := s.facts
	s.mu.Unlock()
	if facts == nil {
		facts = &control.SessionFacts{}
	}
	command := strings.ToLower(name)
	if command == "level" {
		command = "effort"
	}
	for _, c := range handSettings(facts) {
		if c.command != command {
			continue
		}
		if rest == "" {
			s.mu.Lock()
			s.listLocked(c.what)
			s.mu.Unlock()
			return
		}
		value := control.Ref(rest)
		for _, o := range c.choices.Options {
			if strings.EqualFold(o.Name, rest) || strings.EqualFold(string(o.ID), rest) {
				value = o.ID
			}
		}
		s.choose(ctx, c.op(value), c.what, rest)
		return
	}
	switch command {
	case "help":
		s.note(chat.Note, s.help(facts))
		return
	case "end":
		s.do(control.EndSession{}, func(control.SessionReply) { s.w.leaveHandSession(s) })
		return
	}
	if slices.ContainsFunc(facts.Commands, func(c control.ProviderCommand) bool { return string(c.Name) == name }) {
		s.mu.Lock()
		s.view.ScrollEnd()
		s.view.SetThinking(true)
		s.mu.Unlock()
		s.do(control.RunProviderCommand{Command: control.Ref(name), Arguments: rest}, nil)
		return
	}
	if s.w.marshalOwns(word) {
		s.w.hideHandSession()
		s.w.runCommand(ctx, line)
		return
	}
	s.w.mu.RLock()
	names := slices.Concat([]string{"/model", "/effort", "/level", "/mode", "/help", "/end"}, s.w.commandNames, marshalAliases)
	s.w.mu.RUnlock()
	for _, c := range facts.Commands {
		names = append(names, "/"+string(c.Name))
	}
	if near := nearestCommand(word, names); near != "" {
		s.note(chat.Error, fmt.Sprintf("Neither %s nor Marshal has a command %s here. Did you mean %s? Nothing was sent.", s.name, word, near))
		return
	}
	s.note(chat.Error, fmt.Sprintf("Neither %s nor Marshal has a command %s here. /help lists what %s offers.", s.name, word, s.name))
}

func handChoices(provider, command, what string, c control.Choices) string {
	if c.Options == nil {
		return fmt.Sprintf("Not known yet: %s has not said which %ss it has.", provider, what)
	}
	if len(c.Options) == 0 {
		return fmt.Sprintf("%s does not offer a choice of %ss here.", provider, what)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "/%s <name> sets the %s of this conversation:", command, what)
	for _, o := range c.Options {
		mark := " "
		if o.ID == c.Current {
			mark = "*"
		}
		fmt.Fprintf(&b, "\n%s %s", mark, o.ID)
		if o.Name != "" && o.Name != string(o.ID) {
			b.WriteString("  " + o.Name)
		}
		if o.Forbidden != "" {
			b.WriteString("  (" + o.Forbidden + ")")
		}
	}
	return b.String()
}

func (s *handSession) help(facts *control.SessionFacts) string {
	var b strings.Builder
	b.WriteString("Enter sends, Esc stops the answer, Ctrl+G opens your message in your editor, Ctrl+Y copies the last answer, the up arrow brings back an earlier message, @ names a project file, F11 returns to Marshal.\nA click answers a question. A click on the model, the thinking level or the mode in the first line shows what else there is, and so do /model, /effort and /mode.\n/end closes this conversation. It stays in /sessions.")
	if len(facts.Commands) > 0 {
		b.WriteString("\n" + s.name + "'s own commands:")
		for _, c := range facts.Commands {
			b.WriteString("\n/" + string(c.Name))
			if c.Description != "" {
				b.WriteString("  " + chattransport.OneLine(string(c.Description), 100))
			}
		}
	}
	return b.String()
}

// Keys.

// handleHandKey has every key while the owner's own conversation is shown.
func (w *Workspace) handleHandKey(ctx context.Context, event KeyEvent) bool {
	s := w.handShown()
	if s == nil {
		return false
	}
	if event.PasteCut {
		s.note(chat.Note, fmt.Sprintf("The paste arrived incomplete: only its first %d characters are here.", len([]rune(event.Paste))))
	}
	if event.Type == KeyF11 || event.Alt && event.Arrow && event.Type == KeyWordRight {
		w.hideHandSession()
		return true
	}
	if key, ok := s.wordKey(event); ok {
		return w.handleHandKey(ctx, key)
	}
	if s.click(event) || s.cardKey(event) {
		w.requestRepaint()
		return true
	}
	if editorKey(event) {
		s.editMessage(ctx)
		return true
	}
	s.mu.Lock()
	v := &s.view
	var send, copied string
	copying, stop, leave := false, false, false
	if s.pickKeyLocked(event) || s.boxKeyLocked(event) {
		s.mu.Unlock()
		w.requestRepaint()
		return true
	}
	switch event.Type {
	case KeyCtrlC:
		switch {
		case v.Text() != "":
			v.Clear()
		case s.turn != "":
			stop = true
		default:
			leave = true
		}
	case KeyEsc:
		stop, leave = s.turn != "", s.turn == ""
	case KeyEnter:
		send = v.Take()
		s.box.saidLocked(send)
	case KeyRune:
		v.Insert(string(event.Rune))
	case KeyPaste:
		v.InsertPaste(event.Paste)
	case KeyBackspace:
		v.Backspace()
	case KeyDelete:
		v.Delete()
	case KeyLeft:
		v.Move(-1)
	case KeyRight:
		v.Move(1)
	case KeyHome, KeyCtrlA:
		v.Home()
	case KeyEnd, KeyCtrlE:
		if v.Scrolled() > 0 && v.Text() == "" {
			v.ScrollEnd()
		} else {
			v.End()
		}
	case KeyCtrlU:
		v.Clear()
	case KeyUp:
		v.Scroll(1)
	case KeyDown:
		v.Scroll(-1)
	case KeyPgUp:
		v.Scroll(10)
	case KeyPgDn:
		v.Scroll(-10)
	case KeyMouse:
		switch event.MouseButton {
		case 64:
			v.Scroll(3)
		case 65:
			v.Scroll(-3)
		}
	case KeyCtrlY:
		copying, copied = true, v.LastReply()
	}
	turn := s.turn
	s.mu.Unlock()
	switch {
	case leave:
		w.hideHandSession()
	case stop:
		s.do(control.StopTurn{Turn: turn}, nil)
	case copying:
		s.copyReply(copied)
	case send != "":
		if revoke := credentialRevokeCommand(send); revoke != "" {
			w.hideHandSession()
			w.runCommand(ctx, revoke)
		} else if strings.HasPrefix(send, "/") && !strings.ContainsAny(send, "\r\n") {
			s.order(ctx, send)
		} else {
			s.say(ctx, send)
		}
	}
	w.requestRepaint()
	return true
}

// copyReply sends the last answer to the terminal's own clipboard.
func (s *handSession) copyReply(text string) {
	switch {
	case strings.TrimSpace(text) == "":
		s.note(chat.Note, "Nothing to copy yet.")
	case s.w.terminal.SendCopy(text) != nil:
		s.note(chat.Note, "The last answer could not be sent to your terminal, so nothing was copied.")
	default:
		s.note(chat.Note, fmt.Sprintf("Copy of the last answer sent to your terminal (%d characters).", len([]rune(text))))
	}
}

// cardKey answers the request whose card is drawn. A key belongs to the card
// only while the input is empty.
func (s *handSession) cardKey(event KeyEvent) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lostKeyLocked(event) {
		return true
	}
	if len(s.asks) == 0 || event.Type != KeyRune && event.Type != KeyEnter {
		return false
	}
	card := s.asks[0]
	// The next card is there at once after an answer, and a key that is
	// pressed twice or held down is not for it.
	settled := s.drawn == s.cardNowLocked() && s.w.keyDownAt(event).Sub(s.drawnAt) >= handCardSettles
	question := s.questionLocked()
	if question == nil {
		if s.view.Text() != "" || event.Type != KeyRune || event.Rune != 'y' && event.Rune != 'n' {
			return false
		}
		if settled {
			if event.Rune == 'y' && card.NeedsAnswers {
				s.noteLocked(chat.Note, "This question cannot be answered here. n refuses it.")
				return true
			}
			s.decideLocked(event.Rune == 'y')
		}
		return true
	}
	var values []string
	switch {
	case event.Type == KeyEnter && s.view.Text() != "":
		if !settled {
			return true // the text was for the agent, and stays
		}
		if !question.FreeText {
			s.noteLocked(chat.Note, "Choose one of the numbers.")
			return true
		}
		values = append(slices.Clone(s.picked), s.view.Take())
	case event.Type == KeyEnter && question.Multiple && len(s.picked) > 0:
		if !settled {
			return true
		}
		values = s.picked
	case event.Type == KeyRune && s.view.Text() == "" && event.Rune >= '1' && event.Rune <= '9' && int(event.Rune-'0') <= len(question.Options):
		if !settled {
			return true
		}
		s.optionLocked(question, int(event.Rune-'1'))
		return true
	default:
		return false
	}
	s.answerLocked(values)
	return true
}

// sendAnswersLocked gives the provider the answers to all questions of the card.
func (s *handSession) sendAnswersLocked(card control.PermissionRequest) {
	answers, err := json.Marshal(s.answers)
	if err != nil {
		s.noteLocked(chat.Error, err.Error())
		return
	}
	s.asks = s.asks[1:]
	s.firstAskLocked()
	s.w.startBackground(s.w.workers.context(), func(ctx context.Context) {
		id := chattransport.NewTurn("").ID
		_, err := s.w.executionClient.Submit(s.w.hostOwnerContext(ctx), control.Command{RequestID: id, IdempotencyKey: id, ProjectID: s.w.runtime.ProjectIdentity(), TargetID: s.id,
			Operation: control.ChatDecide{Session: s.id, AskID: string(card.ID), Allow: true, Message: string(answers)}})
		if err != nil {
			s.note(chat.Error, "Your answer was not taken: "+chattransport.OneLine(err.Error(), 300))
		}
	})
}

// cardNowLocked is the card that waits, drawn or not.
func (s *handSession) cardNowLocked() handCard {
	switch {
	case s.lostShownLocked():
		return handCard{lost: s.lost.ID}
	case len(s.asks) == 0:
		return handCard{}
	}
	return handCard{ask: s.asks[0].ID, question: len(s.answers)}
}

// questionLocked is the question of the card that is asked now, or nil for a card
// that is only allowed or refused.
func (s *handSession) questionLocked() *control.PermissionQuestion {
	if len(s.asks) == 0 || !s.asks[0].NeedsAnswers || len(s.answers) >= len(s.asks[0].Questions) {
		return nil
	}
	if slices.ContainsFunc(s.asks[0].Questions, func(q control.PermissionQuestion) bool { return q.Secret }) {
		return nil // what is typed here is shown
	}
	return &s.asks[0].Questions[len(s.answers)]
}

// Drawing.

// handFrame draws the conversation over the whole window.
func (s *handSession) handFrame(cols, rows int) ([]string, int, int) {
	w := s.w
	w.mu.RLock()
	th := w.theme
	w.mu.RUnlock()
	var out []string
	if rows >= 8 {
		out = append(out, w.vitalsRow(th, cols))
	}
	secrets := w.consoleThreadSecrets()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := chatStyle(th, secrets)
	s.view.SetHeader(chat.Header{Name: s.name, Provider: "your own conversation", Role: s.choicesLocked(), State: s.placesLocked()})
	hint := "message " + s.name + " (Enter send · / commands · @ files · F11 Marshal · Ctrl+Y copy)"
	if s.turn != "" {
		hint = "message " + s.name + " (Esc stops the answer · F11 Marshal, it goes on)"
	}
	if th != nil && !th.Unicode {
		hint = strings.ReplaceAll(hint, "·", "-")
	}
	s.view.SetHint(hint)
	card, spots := s.cardLocked(cols, st)
	card = card[:min(len(card), max(0, rows-len(out)-4))]
	var now handCard
	if len(card) > 0 {
		now = s.cardNowLocked()
	}
	if now != s.drawn {
		s.drawn, s.drawnAt = now, time.Now()
	}
	sep := " · "
	if th != nil && !th.Unicode {
		sep = " - "
	}
	above := slices.Clone(card)
	if doing := conversationActivity(s.facts, sep); doing != "" && rows-len(out)-len(card) > 5 {
		doing = redactChatText(cleanBoard(doing), secrets)
		above = append(above, st.Dim(" "+Truncate(doing, max(1, cols-1))))
	}
	spots = slices.DeleteFunc(spots, func(p handSpot) bool { return p.row >= len(card) })
	if line := s.earlierLocked(); line != "" && rows-len(out)-len(above) > 5 {
		spots = append(spots, handSpot{row: len(above), action: handGoOn, id: s.earlier.Session})
		above = append(above, st.Accent(" "+Truncate(redactChatText(cleanBoard(line), secrets), max(1, cols-1))))
	}
	if len(card) == 0 {
		shown := func(text string) string { return redactChatText(cleanBoard(text), secrets) }
		menu, choices := s.pickLinesLocked(cols, rows-len(out)-len(above)-4, st, shown)
		if menu == nil {
			menu = s.boxMenuLocked(cols, rows-len(out)-len(above)-4, st, shown)
		}
		for _, p := range choices {
			p.row += len(above)
			spots = append(spots, p)
		}
		above = append(above, menu...)
	}
	body, _, col := s.view.Render(cols, rows-len(out)-len(above), st)
	s.spots = nil
	if n := len(body); n > 0 {
		for _, p := range spots {
			p.row += len(out) + n - 1
			s.spots = append(s.spots, p)
		}
		if n > 1 {
			s.spots = append(s.spots, s.headerSpotsLocked(len(out), body[0])...)
			for row, id := range s.view.Calls() {
				if c := s.calls[id]; c != nil && c.some {
					s.spots = append(s.spots, handSpot{row: len(out) + row, action: handOutput, id: control.Ref(id)})
				}
			}
		}
		out = append(append(append(out, body[:n-1]...), above...), body[n-1])
		if s.view.Text() == "" {
			for _, word := range handWords {
				for _, p := range wordSpot(len(out)-1, body[n-1], word.text, handWord) {
					p.key = word.key
					s.spots = append(s.spots, p)
				}
			}
		}
	}
	return out, len(out), col
}

// choicesLocked names the connection, the model, the level and the mode.
func (s *handSession) choicesLocked() string {
	if s.facts == nil {
		return ""
	}
	var parts []string
	if s.facts.Connection != "" {
		parts = append(parts, s.facts.Connection)
	}
	for _, c := range []control.Choices{s.facts.Model, s.facts.Level, s.facts.Mode} {
		if c.Current != "" {
			parts = append(parts, string(c.Current))
		}
	}
	return strings.Join(parts, ", ")
}

func (s *handSession) placesLocked() string {
	var names []string
	if s.facts != nil && s.facts.KeptMode != "" {
		names = append(names, string(s.facts.KeptMode))
	}
	for _, f := range s.folders {
		names = append(names, "+"+filepath.Base(f))
	}
	return strings.Join(names, " ")
}

// cardLocked is the request that waits, above the input, and what a click reaches
// in it.
func (s *handSession) cardLocked(cols int, st chat.Style) ([]string, []handSpot) {
	if len(s.asks) == 0 && !s.lostShownLocked() || cols < 10 {
		return nil, nil
	}
	var out []string
	var spots []handSpot
	add := func(paint func(string) string, text string, most int) {
		for i, line := range wrapBoardDetail(text, cols-2) {
			if i == most {
				out = append(out, "  …")
				return
			}
			if paint != nil {
				line = paint(line)
			}
			out = append(out, " "+line)
		}
	}
	if len(s.asks) == 0 {
		spots = s.lostCardLocked(func(paint func(string) string, text string, most int) (int, string) {
			row := len(out)
			add(paint, text, most)
			return row, out[row]
		}, st)
		return out, spots
	}
	card, more := s.asks[0], ""
	if len(s.asks) > 1 {
		more = fmt.Sprintf(" (%d more after this)", len(s.asks)-1)
	}
	question := s.questionLocked()
	if question == nil {
		what := " wants to use " + card.Tool
		if card.NeedsAnswers {
			what = " asks something that cannot be answered here"
		}
		add(st.Accent, s.name+what+more, 2)
		what, changes, _ := strings.Cut(string(card.Summary), "\n")
		add(nil, what, 5)
		row := len(out)
		if card.NeedsAnswers {
			add(st.Dim, "n refuse", 1)
		} else {
			add(st.Dim, "y allow once   n refuse", 1)
			spots = wordSpot(row, out[row], "y allow once", handAllow)
		}
		spots = append(spots, wordSpot(row, out[row], "n refuse", handRefuse)...)
		// Below the keys: a low window cuts the end off.
		if changes != "" {
			lines := strings.Split(changes, "\n")
			for i, line := range lines {
				if len(out) >= handCardLines && i < len(lines)-1 {
					out = append(out, "  …")
					break
				}
				out = append(out, " "+Truncate(cleanBoard(line), cols-2))
			}
		}
		return out, spots
	}
	place := ""
	if n := len(card.Questions); n > 1 {
		place = fmt.Sprintf(" (question %d of %d)", len(s.answers)+1, n)
	}
	add(st.Accent, s.name+" asks: "+string(question.Text)+place+more, 4)
	for i, o := range question.Options {
		if i == 9 {
			break
		}
		mark := " "
		if slices.Contains(s.picked, string(o.Label)) {
			mark = "*"
		}
		line := mark + strconv.Itoa(i+1) + " " + string(o.Label)
		if o.Description != "" {
			line += "  " + string(o.Description)
		}
		spots = append(spots, handSpot{row: len(out), action: handOption, n: i})
		add(nil, line, 1)
	}
	keys := "click an answer or press a number"
	if question.Multiple {
		keys = "click the answers or press the numbers, then Enter"
	}
	if len(s.picked) > 0 {
		spots = append(spots, handSpot{row: len(out), action: handSend})
		add(st.Accent, "[ Send the marked answers ]", 1)
	}
	if question.FreeText {
		keys += ", or write your own answer and press Enter"
	}
	add(st.Dim, keys, 1)
	return out[:min(len(out), handCardLines+3)], spots
}

// handFolder is a folder as the owner typed it, with its full path.
func (w *Workspace) handFolder(name string) (string, error) {
	path := name
	if rest, ok := strings.CutPrefix(name, "~"); ok && (rest == "" || strings.HasPrefix(rest, "/")) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = home + rest
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(w.providerRoot(), path)
	}
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("there is no folder %s; nothing was opened", name)
	}
	return path, nil
}
