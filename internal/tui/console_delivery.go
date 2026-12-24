package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/webboard"
	"github.com/google/uuid"
)

// What the owner does here with messages of a hosted conversation that are not
// settled, and how its earlier parts are read. The Web Board has the same in
// webboard/delivery.go. The host decides, and both read the queue again after.

const (
	// consolePastTurns is how many earlier turns the terminal keeps.
	consolePastTurns = 400
	consoleListed    = 5 // waiting messages shown at once
	consoleAskAgain  = time.Second
)

// conversationOperation carries out one operation of the owner in the host that
// keeps the conversation.
func (w *Workspace) conversationOperation(ctx context.Context, conversation, request string, op control.SessionOperation) (control.SessionReply, error) {
	client := w.journalClient()
	if client == nil {
		return control.SessionReply{}, fmt.Errorf("%w: this Board has no Marshal host", model.ErrUnavailable)
	}
	reply, err := client.SessionOperation(w.hostOwnerContext(ctx), control.SessionCommand{
		RequestID: request, ProjectID: w.runtime.ProjectIdentity(), Session: conversation, Operation: op,
	})
	if errors.Is(err, api.ErrRuntimeNotRunning) {
		// The connection can also break after the host took the request, so
		// this is not the host's refusal.
		return reply, errors.New("Marshal's host did not answer")
	}
	return reply, err
}

// settleConversation is conversationOperation for one press of a key: a lost
// answer is asked for again under the same ID and never becomes a second action.
func (w *Workspace) settleConversation(ctx context.Context, conversation string, op control.SessionOperation) (control.SessionReply, error) {
	request := uuid.NewString()
	for try := 0; ; try++ {
		reply, err := w.conversationOperation(ctx, conversation, request, op)
		if err == nil && reply.State != control.Accepted || webboard.ConversationRefused(err) {
			return reply, err
		}
		if try == 20 {
			return reply, errors.New("not known whether this was done; look at the conversation before you try again")
		}
		select {
		case <-ctx.Done():
			return reply, ctx.Err()
		case <-time.After(consoleAskAgain):
		}
	}
}

// earlierConversation reads the turns that end right before a record.
func (w *Workspace) earlierConversation(ctx context.Context, conversation string, before uint64) (consoleThreadSnapshot, journalWindow, error) {
	client := w.journalClient()
	if client == nil || conversation == "" || before == 0 {
		return consoleThreadSnapshot{}, journalWindow{}, fmt.Errorf("%w: this conversation has no earlier part here", model.ErrUnavailable)
	}
	part, err := (&consoleJournal{id: conversation, client: client}).window(w.hostOwnerContext(ctx), w, before)
	if err != nil {
		return consoleThreadSnapshot{}, part, err
	}
	return part.log.snapshot(), part, nil
}

// webConversationControl lends the Web Board the same two.
func (w *Workspace) webConversationControl() webboard.ConversationControl {
	return webboard.ConversationControl{
		Do:     w.conversationOperation,
		Output: w.toolOutput,
		Earlier: func(ctx context.Context, conversation string, before uint64) (webboard.EarlierPart, error) {
			snap, part, err := w.earlierConversation(ctx, conversation, before)
			if err != nil {
				return webboard.EarlierPart{}, err
			}
			return webboard.EarlierPart{ThreadSource: w.webThread(snap), More: !part.begins, Cut: part.cut}, nil
		},
	}
}

// conversationBegins stands at the top once the first message is there.
const conversationBegins = "The conversation begins here."

// consolePast is the earlier turns of one terminal, beside the live ones.
type consolePast struct {
	turns, live []vm.ThreadTurn
	first       uint64 // the record at which the oldest shown turn starts
	begins      string // what is before it, once that is known
	note        string
	loading     bool
	version     int
	more        bool // the live part does not begin the conversation
}

// join puts the earlier turns before the live ones. A turn that leaves the live
// window joins them, so there is no gap between the two. After a jump the
// earlier ones do not fit any more.
func (p *consolePast) join(t *vm.Thread, hosted bool) {
	if !hosted || !t.Available || t.Resync || len(t.Turns) == 0 {
		p.first = 0
		return
	}
	index := func(in []vm.ThreadTurn) int {
		return slices.IndexFunc(in, func(turn vm.ThreadTurn) bool { return turn.ID == t.Turns[0].ID })
	}
	left, back := index(p.live), index(p.turns)
	switch {
	case left == 0 || len(p.live) == 0:
	case len(p.turns) == 0:
		p.begins = ""
	case left > 0:
		p.turns = slices.Concat(p.turns, p.live[:left])
		if extra := len(p.turns) - consolePastTurns; extra > 0 {
			p.turns, p.begins = slices.Clone(p.turns[extra:]), ""
		}
	case back >= 0:
		p.turns = slices.Clone(p.turns[:back])
	default:
		p.turns, p.begins = nil, ""
	}
	p.live, p.more = t.Turns, t.Truncated
	t.Turns = slices.Concat(p.turns, t.Turns)
	if p.begins == conversationBegins {
		t.Truncated = false // nothing is missing before it any more
	}
	p.first, _ = strconv.ParseUint(strings.TrimPrefix(t.Turns[0].ID, "t"), 10, 64)
}

// loadEarlier reads what comes before the oldest turn on screen. The owner asks
// for it by scrolling on at the top.
func (c *consoleThread) loadEarlier(w *Workspace) {
	log := w.consoleThreadCurrent()
	c.mu.Lock()
	defer c.mu.Unlock()
	p := &c.past
	if log == nil || !log.hosted || p.loading || p.first == 0 || p.begins != "" || len(p.turns) >= consolePastTurns || !p.more && len(p.turns) == 0 {
		return
	}
	first, version := p.first, p.version
	p.loading, p.note = true, "Loading earlier messages…"
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		snap, part, err := w.earlierConversation(ctx, log.session, first)
		secrets := w.consoleThreadSecrets()
		var older vm.Thread
		if err == nil && len(snap.records) > 0 {
			older = consoleThreadPlaces(consoleThreadMask(vm.ProjectThreadWithSecrets(snap.records, secrets), secrets), snap.first)
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		defer w.requestRepaint()
		p := &c.past
		if p.version != version {
			return // another conversation, or it was read anew
		}
		p.loading, p.note = false, ""
		switch {
		case err != nil:
			p.note = webboard.ConversationRefusal(err)
			return
		case p.first != first:
			return // the window moved; the owner scrolls again
		}
		p.turns = slices.Concat(older.Turns, p.turns)
		// The projection can leave out turns of this part.
		whole := len(older.Turns) == 0 || older.Turns[0].ID == "t"+strconv.FormatUint(snap.first+1, 10)
		if part.begins && whole {
			p.begins = conversationBegins
			if part.cut {
				p.begins = "Cut here: earlier history is not kept."
			}
		}
		p.version++
	}) {
		p.loading, p.note = false, ""
	}
}

// pastNote is one line about earlier messages while the owner looks back.
func (c *consoleThread) pastNote() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := &c.past
	switch {
	case p.note != "":
		return p.note
	case c.scroll == (console.ThreadScroll{}):
		return ""
	case p.begins != "":
		if !c.layout.AtTop(c.scroll) {
			return "" // more stands above
		}
		return p.begins
	case len(p.turns) >= consolePastTurns:
		return "No more earlier messages can be shown at once."
	case p.first != 0 && (p.more || len(p.turns) > 0):
		return "Page Up at the top loads earlier messages."
	}
	return ""
}

// consoleDelivery is the list of messages that are not settled, in KEYS. The
// terminal loop owns it.
type consoleDelivery struct {
	open         bool
	conversation string
	at           control.Ref
	removing     control.Ref
	busy         bool
	note         string
	editor       *Composer
	editing      control.QueuedMessage
	exact        bool // the editor has the text word for word from the host's process
	drawn        deliveryCard
	drawnAt      time.Time
	block        paintedBlock // the drawn rows and what a click reaches in them
}

// deliveryCard is what a key answers in the list, as it is drawn.
type deliveryCard struct {
	message  control.Ref
	state    string
	removing bool
}

func (d *consoleDelivery) card(m control.QueuedMessage) deliveryCard {
	return deliveryCard{message: m.ID, state: string(m.State), removing: d.removing == m.ID}
}

// limitNote says what the waiting messages wait for when that is a limit.
func (l *consoleThreadLog) limitNote(now time.Time) string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.queue == nil || l.queue.Limit == nil:
		return ""
	case l.queue.Limit.Until == nil:
		return "The provider's limit is reached, reset not known. What waits stays until you send it."
	}
	return "The provider's limit is reached. What waits goes out after the reset at " + resetClock(*l.queue.Limit.Until, now) + "."
}

// limitHead is limitNote for the one line above the chat beside the Board: it
// must not ask for a message again that goes out by itself.
func (l *consoleThreadLog) limitHead(now time.Time) string {
	if l == nil {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.queue == nil || l.queue.Limit == nil {
		return ""
	}
	head := "at its limit; reset not known"
	if l.queue.Limit.Until != nil {
		head = "at its limit until " + resetClock(*l.queue.Limit.Until, now)
	}
	if n := strings.Count(l.waiting(), "\x00") - 1; n > 0 {
		head += " · " + strconv.Itoa(n) + " waiting"
	}
	return head
}

// unsettled lists the messages that the owner can do something about: first the
// one whose arrival is not known, then those that wait.
func (l *consoleThreadLog) unsettled() (conversation string, messages []control.QueuedMessage) {
	if l == nil {
		return "", nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.hosted {
		return "", nil
	}
	if l.queue == nil {
		return l.session, nil // not known for now; an open editor stays
	}
	for _, m := range l.queue.Messages {
		if m.State == "uncertain" && !m.FromMarshal {
			messages = append(messages, m)
		}
	}
	for _, m := range l.queue.Messages {
		if m.State == "intent" || m.State == "refused" {
			messages = append(messages, m)
		}
	}
	return l.session, messages
}

func (d *consoleDelivery) selected(messages []control.QueuedMessage) int {
	return max(0, slices.IndexFunc(messages, func(m control.QueuedMessage) bool { return m.ID == d.at }))
}

// consoleDeliveryKey takes the keys of the list and of its editor.
func (w *Workspace) consoleDeliveryKey(event KeyEvent) bool {
	c := w.homeConsoleStatus()
	if c == nil || c.actor != "owner" || c.thread == nil || !c.keys || c.editor.Open ||
		w.homeThread() != c.thread || !w.consoleInputFree() || w.composing() {
		return false
	}
	d := &c.delivery
	conversation, messages := w.consoleThreadCurrent().unsettled()
	if d.conversation != conversation {
		*d = consoleDelivery{conversation: conversation}
	}
	if d.editor != nil {
		return w.consoleDeliveryEdit(c, event)
	}
	if !d.open {
		if event.Type != KeyRune || event.Rune != 'u' || event.Burst || len(messages) == 0 {
			return false
		}
		w.settleKey(event, func() {
			d.open, d.note, d.at = true, "", messages[0].ID
			c.blurAttention() // its keys answer messages until it is closed
		})
		return true
	}
	if len(messages) == 0 {
		// Settled elsewhere. A key that was meant for it answers nothing else.
		d.open = false
		return event.Type == KeyEsc || event.Type == KeyRune
	}
	at := d.selected(messages)
	m := messages[at]
	switch event.Type {
	case KeyTab:
		d.open = false
		return false
	case KeyEsc:
		if d.removing != "" {
			d.removing = ""
		} else {
			d.open = false
		}
		return true
	case KeyUp, KeyDown:
		step := 1
		if event.Type == KeyUp {
			step = -1
		}
		d.at, d.removing, d.note = messages[min(max(0, at+step), len(messages)-1)].ID, "", ""
		return true
	case KeyRune:
	default:
		return false
	}
	if event.Burst || d.busy {
		return true
	}
	key := event.Rune
	if key != 'd' {
		d.removing = ""
	}
	if key == 'u' {
		d.open = false
		return true
	}
	if d.drawn != d.card(m) || !event.At.IsZero() && w.keyDownAt(event).Sub(d.drawnAt) < handCardSettles {
		// Another message took the place of the one that was answered.
		return true
	}
	if m.State == "uncertain" {
		switch key {
		case 'y':
			w.settleKey(event, func() {
				w.deliver(c, control.MessageArrived{Message: m.ID}, "Noted: it arrived.")
			})
		case 'a':
			w.settleKey(event, func() {
				w.deliver(c, control.SendMessageAgain{Message: m.ID, NewID: control.Ref("again-" + uuid.NewString())}, "It goes out again, first in the queue.")
			})
		}
		return true
	}
	switch key {
	case '[', ']':
		first := at
		if key == '[' {
			first--
		}
		if first >= 0 && first+1 < len(messages) && messages[first].State != "uncertain" {
			a, b := messages[first], messages[first+1]
			w.settleKey(event, func() {
				if d.conversation == conversation {
					w.deliver(c, control.MoveQueued{First: a.ID, Second: b.ID, FirstRevision: a.Revision, SecondRevision: b.Revision}, "Moved.")
				}
			})
		}
	case 'p':
		w.settleKey(event, func() {
			if d.conversation == conversation && w.canPullMessage(conversation, m) {
				w.pullMessage(c, m)
			}
		})
	case 'n':
		if !m.FromMarshal && m.State == "intent" {
			w.settleKey(event, func() { w.deliver(c, control.SendQueuedNow{Message: m.ID, Revision: m.Revision}, "Sent.") })
		}
	case 'e':
		if !m.FromMarshal {
			w.settleKey(event, func() { w.openDeliveryEditor(c, m) })
		}
	case 'd':
		if d.removing != m.ID {
			d.removing = m.ID
			return true
		}
		d.removing = ""
		w.settleKey(event, func() { w.deliver(c, control.RemoveQueued{Message: m.ID, Revision: m.Revision}, "Removed.") })
	case 'c':
		var held []control.Ref
		for _, m := range messages {
			if m.Held {
				held = append(held, m.ID)
			}
		}
		if len(held) > 0 {
			w.settleKey(event, func() {
				w.deliver(c, control.ContinueQueue{Held: held}, "The held messages wait for their turn again.")
			})
		}
	}
	return true
}

func (w *Workspace) canPullMessage(conversation string, m control.QueuedMessage) bool {
	text := string(m.Text)
	return !m.FromMarshal && !m.Masked && strings.TrimSpace(text) != "" && redactChatText(text, w.consoleThreadSecrets()) == text && hostedConversation(w.chatNow()) == conversation
}

// The queue carries the full masked message. Only the exact revision the
// owner saw can be withdrawn, and the chat draft changes only on success.
func (w *Workspace) pullMessage(c *consoleStatus, m control.QueuedMessage) {
	w.deliverWith(c, "Back in the message box.", func(ctx context.Context, conversation string) (string, error) {
		if !w.canPullMessage(conversation, m) {
			return "", model.ErrConflict
		}
		reply, err := w.settleConversation(ctx, conversation, control.RemoveQueued{Message: m.ID, Revision: m.Revision})
		if err == nil && (reply.Message == nil || reply.Message.State != "withdrawn") {
			err = model.ErrConflict
		}
		return "", err
	}, func(d *consoleDelivery) {
		w.chat.mu.Lock()
		if hostedConversation(w.chat.tr) != d.conversation {
			w.chat.mu.Unlock()
			return
		}
		text := string(m.Text)
		if draft := w.chat.view.Text(); draft != "" {
			text = draft + "\n\n" + text
		}
		w.chat.view.SetDraft(text, len([]rune(text)))
		w.chat.mu.Unlock()
		d.open = false
		if c.focus != nil && c.keys && !w.composing() && w.consoleInputFree() {
			w.consoleType(c)
			if !w.composing() {
				w.focusNativeChat(true)
			}
		}
	})
}

// deliver carries out one press and says what came of it.
func (w *Workspace) deliver(c *consoleStatus, op control.SessionOperation, done string) {
	w.deliverWith(c, done, func(ctx context.Context, conversation string) (string, error) {
		reply, err := w.settleConversation(ctx, conversation, op)
		if _, now := op.(control.SendQueuedNow); now && err == nil && reply.Message != nil {
			return webboard.SentNowText(reply.Message.State), nil
		}
		return "", err
	}, nil)
}

// deliverWith runs do off the terminal loop. then runs on it after a success.
func (w *Workspace) deliverWith(c *consoleStatus, done string, do func(context.Context, string) (string, error), then func(*consoleDelivery)) {
	d := &c.delivery
	if d.busy {
		return
	}
	conversation := d.conversation
	d.busy, d.note = true, "Waiting for Marshal…"
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		say, err := do(ctx, conversation)
		w.postUI(ctx, func() {
			if d.conversation != conversation || !d.busy {
				return
			}
			d.busy, d.note = false, done
			if say != "" {
				d.note = say
			}
			if err != nil {
				d.note = webboard.ConversationRefusal(err)
			} else if then != nil {
				then(d)
			}
		})
		w.requestRepaint()
	}) {
		d.busy, d.note = false, ""
	}
}

// openDeliveryEditor loads the message into an editor of its own. In the host's
// process the owner gets the exact text. A terminal that is connected to the
// host gets it masked, and a text with something masked is not edited there,
// because the mask would be saved.
func (w *Workspace) openDeliveryEditor(c *consoleStatus, m control.QueuedMessage) {
	host := w.executionHost
	text, revision := "", uint64(0)
	w.deliverWith(c, "", func(ctx context.Context, conversation string) (say string, err error) {
		if host != nil {
			text, revision, err = host.ExactWaiting(w.hostOwnerContext(ctx), conversation, m.ID)
			return "", err
		}
		reply, err := w.conversationOperation(ctx, conversation, "", control.ListQueue{})
		if err != nil {
			return "", err
		}
		if reply.Queue != nil {
			for _, now := range reply.Queue.Messages {
				if now.ID != m.ID {
					continue
				}
				if now.Masked {
					return "", fmt.Errorf("%w: this message has parts that are hidden here, and saving it would lose them; edit it in the terminal that runs Marshal's host, or remove it and write it again", model.ErrPolicyDenied)
				}
				text, revision = string(now.Text), now.Revision
				return "", nil
			}
		}
		return "", fmt.Errorf("%w: this message does not wait any more", model.ErrConflict)
	}, func(d *consoleDelivery) {
		if !d.open {
			return
		}
		d.editor, d.editing, d.exact = NewComposer(w.theme), m, host != nil
		d.editing.Revision = revision
		d.editor.SetText(text)
	})
}

func (w *Workspace) consoleDeliveryEdit(c *consoleStatus, event KeyEvent) bool {
	d := &c.delivery
	switch event.Type {
	case KeyEsc:
		if !d.busy {
			d.editor, d.note = nil, "Not changed."
		}
	case KeyTab, KeyUp, KeyDown, KeyCtrlR:
		// The history and the other editor belong to the prompt.
	case KeyEnter:
		if d.busy || event.Burst {
			return true
		}
		text := d.editor.expandPastes(d.editor.Text())
		if strings.TrimSpace(text) == "" {
			d.note = "A message needs text. Esc leaves it as it was."
			return true
		}
		m, host, exact := d.editing, w.executionHost, d.exact
		// A text that was not saved stays in the editor.
		w.deliverWith(c, "Saved.", func(ctx context.Context, conversation string) (string, error) {
			if exact && host != nil {
				return "", host.EditExactWaiting(w.hostOwnerContext(ctx), conversation, m.ID, m.Revision, text)
			}
			_, err := w.settleConversation(ctx, conversation, control.EditQueued{Message: m.ID, Revision: m.Revision, Text: text})
			return "", err
		}, func(d *consoleDelivery) { d.editor = nil })
	default:
		if event.Type >= KeyF1 && event.Type <= KeyF12 || event.Type == KeyMouse || event.Type == KeyCtrlC || event.Type == KeyCtrlX {
			return false
		}
		if !d.busy {
			d.editor.HandleKey(event)
		}
	}
	return true
}

// deliveryRows draws what waits under the conversation: one line, or the list
// while the owner has it open. used is how many rows are taken there already.
func (c *consoleStatus) deliveryRows(thread *consoleThread, v boardVisual, home console.View, used int) []string {
	w := thread.workspace()
	room := home.Rows - 4 - used
	if w == nil || room <= 0 {
		c.delivery.drawn, c.delivery.block = deliveryCard{}, paintedBlock{}
		return nil
	}
	c.delivery.block = paintedBlock{}
	var lines []string
	add := func(text, tone string) {
		lines = append(lines, v.wrapRows(cleanBoard(text), tone, home.Cols, home.Rows)...)
	}
	secrets := w.consoleThreadSecrets()
	short := func(text control.Text) string {
		return redactChatText(chattransport.OneLine(string(text), max(20, home.Cols-24)), secrets)
	}
	thread.mu.Lock()
	cols, rows := thread.shown.cols, thread.shown.rows
	thread.mu.Unlock()
	if rows > 0 {
		thread.refresh(w, cols, rows) // earlier messages may have joined since the last frame
	}
	if note := thread.pastNote(); note != "" {
		add(note, "dim")
	}
	d := &c.delivery
	conversation, messages := w.consoleThreadCurrent().unsettled()
	if d.conversation != conversation {
		*d = consoleDelivery{conversation: conversation}
	}
	lost, held, going := 0, 0, 0
	for _, m := range messages {
		if m.State == "intent" && !m.Held {
			going++
		}
		if m.State == "uncertain" {
			lost++
		}
		if m.Held {
			held++
		}
	}
	if going > 0 {
		if note := w.consoleThreadCurrent().limitNote(time.Now()); note != "" {
			add(note, "dim")
		}
	}
	list := d.open && home.Keys && c.actor == "owner"
	var drawn deliveryCard
	if list && d.editor == nil && len(messages) > 0 {
		drawn = d.card(messages[d.selected(messages)])
	}
	if drawn != d.drawn {
		d.drawn, d.drawnAt = drawn, time.Now()
	}
	// A click sends the key that stands on the screen to the same handler.
	press := func(_ context.Context, key KeyEvent) {
		if w.homeConsoleStatus() == c {
			w.consoleDeliveryKey(key)
		}
	}
	var words []clickWord
	switch {
	case list && d.editor != nil:
		add("Edit the waiting message. "+deliverySave+" "+cancelWord+" Enter saves, Ctrl+J starts a new line, Esc leaves it as it was.", "")
		rows, _, _ := d.editor.RenderWrapped(home.Cols)
		most := max(1, room-len(lines)-1)
		if len(rows) > most {
			rows = rows[len(rows)-most:]
		}
		lines = append(lines, rows...)
		id := fmt.Sprintf("wait-edit:%s:%d", d.editing.ID, d.editing.Revision)
		words = []clickWord{{text: deliverySave, id: id + ":save", key: KeyEvent{Type: KeyEnter}, to: press}, {text: cancelWord, id: id + ":cancel", key: KeyEvent{Type: KeyEsc}, to: press}}
	case list && len(messages) > 0:
		at := d.selected(messages)
		from := max(0, min(at-consoleListed/2, len(messages)-consoleListed))
		for i := from; i < min(from+consoleListed, len(messages)); i++ {
			m, mark, tone := messages[i], "  ", "dim"
			if i == at {
				mark, tone = "> ", ""
			}
			what := "waits: "
			switch {
			case m.State == "uncertain":
				what = "Did this arrive? "
			case m.State == "refused":
				what = "refused by the provider: "
			case m.FromMarshal:
				what = "Marshal's note waits: "
			case m.Held:
				what = "held: "
			}
			from := len(lines)
			add(mark+what+short(m.Text), tone)
			for row := from; row < len(lines); row++ {
				c.delivery.block.hits = append(c.delivery.block.hits, boardHit{kind: hitKey, row: row, x1: home.Cols, id: "wait-row:" + string(m.ID), free: true, to: func(context.Context, KeyEvent) {
					if d.conversation == conversation && d.open && d.at != m.ID {
						d.at, d.removing, d.note = m.ID, "", ""
					}
				}})
			}
		}
		m := messages[at]
		keys := []string{}
		switch {
		case m.State == "uncertain":
			keys = append(keys, "y it arrived", "a send again")
		case d.removing == m.ID:
			keys = append(keys, "d remove for good", "Esc keep it")
		default:
			if !m.FromMarshal {
				if m.State == "intent" {
					keys = append(keys, "n send now")
				}
				keys = append(keys, "e edit")
			}
			if at > 0 && messages[at-1].State != "uncertain" {
				keys = append(keys, "[ move up")
			}
			if at+1 < len(messages) {
				keys = append(keys, "] move down")
			}
			if w.canPullMessage(conversation, m) {
				keys = append(keys, "p pull back")
			}
			keys = append(keys, "d remove")
			if held > 0 {
				keys = append(keys, "c let the held ones go on")
			}
		}
		if len(messages) > 1 {
			keys = append(keys, "up/down choose")
		}
		keys = append(keys, "u close")
		for _, k := range keys {
			key := KeyEvent{Type: KeyRune, Rune: rune(k[0])}
			switch {
			case strings.HasPrefix(k, "up/down"):
				continue
			case strings.HasPrefix(k, "Esc"):
				key = KeyEvent{Type: KeyEsc}
			}
			words = append(words, clickWord{text: k, id: fmt.Sprintf("wait:%s:%d:%s:%s", m.ID, m.Revision, m.State, k), key: key, to: press})
		}
		// A key and its words stay on one line.
		for _, line := range packWords(keys, " / ", home.Cols-1) {
			add(line, "")
		}
	case len(messages) > 0:
		var say []string
		if lost > 0 {
			say = append(say, "Later messages wait until you say whether it arrived.")
		}
		if n := len(messages) - lost; n == 1 {
			say = append(say, "1 message waits.")
		} else if n > 1 {
			say = append(say, strconv.Itoa(n)+" messages wait.")
		}
		if held > 0 {
			say = append(say, "What is held goes out when you let it go on.")
		}
		if c.actor == "owner" {
			say = append(say, deliveryShow)
			words = append(words, clickWord{text: deliveryShow, id: "wait:show", free: true, to: func(ctx context.Context, _ KeyEvent) {
				if w.homeConsoleStatus() != c || d.open {
					return
				}
				if !c.keys {
					w.consoleTakeKeys(ctx, c)
				}
				w.consoleDeliveryKey(KeyEvent{Type: KeyRune, Rune: 'u'})
			}})
			if home.Keys {
				say = append(say, "Press u.")
			} else {
				say = append(say, "Press Tab, then u.")
			}
		}
		add(strings.Join(say, " "), "dim")
	}
	if d.note != "" && home.Keys {
		add(redactChatText(d.note, secrets), "")
	}
	lines = lines[:min(len(lines), room)]
	b := &c.delivery.block
	b.lines = lines
	b.hits = slices.DeleteFunc(b.hits, func(h boardHit) bool { return h.row >= len(lines) })
	b.word(0, words...)
	return lines
}

const (
	deliveryShow = "[Show]"
	deliverySave = "[Save]"
)

// packWords joins words with sep into lines of at most width cells and breaks
// only between two words.
func packWords(words []string, sep string, width int) []string {
	var lines []string
	for _, word := range words {
		if n := len(lines); n > 0 && VisibleLen(lines[n-1]+sep+word) <= width {
			lines[n-1] += sep + word
		} else {
			lines = append(lines, word)
		}
	}
	return lines
}
