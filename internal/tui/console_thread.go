package tui

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/tui/board/console"
	"github.com/Zen1th53/marshal/internal/tui/board/widgets/chat"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// The Console transcript of the docked structured chat. The chat controller
// (native_chat.go) stays the only authority: it owns the composer, sending,
// commands, permissions and Stop. The records of the conversation are projected
// with vm.ProjectThread, whose masking is used as is, before
// console.ThreadLayout paints them.
//
// They come from the host's journal when the host keeps the conversation
// (console_journal.go). For a chat that Marshal still starts itself this file
// observes what crosses the transport.
//
// That recorder sits below chattransport.Durable, so it sees exactly the
// owner turns handed to the provider and the provider's events for them.
// Turns Marshal sends itself (notices, wakes) are not the owner's and stay
// out of the transcript together with their events.

// consoleThreadRecords bounds one replay. Past it a new replay starts at the
// next owner turn; the older turns are then reported as truncated.
const consoleThreadRecords = 4096

// consoleThreadDelta is how much streamed text one record gathers, so a long
// reply does not fill the replay with fragments.
const consoleThreadDelta = 1024

// consoleThreadLog is one tapped transport's ordered replay. It belongs to
// the transport, so a workspace that reattaches to a running conversation
// finds the whole replay again.
type consoleThreadLog struct {
	mu        sync.Mutex
	id        uint64
	epoch     uint64
	session   string
	records   []vm.ThreadRecord
	version   uint64
	owner     map[string]bool // owner turn IDs of this replay
	running   string          // the owner turn not yet ended; Durable sends one at a time
	truncated bool

	// Of a conversation that the host keeps (console_journal.go):
	hosted bool
	next   control.JournalCursor // where to read on
	base   uint64                // how many records of the journal are before the first here
	lead   uint64                // how many of them only came before the first message
	open   map[string]bool       // turns that have not ended
	starts []int                 // records that start a turn while no other is open
	bytes  int
	over   bool // the end of an endless turn is left out
	// trimmed says that turns which were read are not held any more.
	trimmed bool
	queue   *control.MessageQueue
	facts   *control.SessionFacts
	turn    journalTurn  // the times of the newest one
	speed   journalSpeed // of the newest replies
}

// consoleThreadLogs numbers the logs, so that two chat launches never share
// a session label: display keys are derived from it.
var consoleThreadLogs atomic.Uint64

func newConsoleThreadLog() *consoleThreadLog {
	l := &consoleThreadLog{id: consoleThreadLogs.Add(1)}
	l.restart()
	return l
}

func (l *consoleThreadLog) restart() {
	l.epoch++
	l.session = "console-" + strconv.FormatUint(l.id, 10) + "-" + strconv.FormatUint(l.epoch, 10)
	l.records, l.owner, l.running = nil, map[string]bool{}, ""
}

func (l *consoleThreadLog) add(r vm.ThreadRecord) {
	l.version++
	seq := uint64(len(l.records)) + 1
	switch {
	case len(l.records) > 2*consoleThreadRecords:
		return
	case len(l.records) == 2*consoleThreadRecords:
		// One skipped sequence makes the projection report a gap and keep
		// the contiguous prefix; nothing past it is guessed.
		r, seq = vm.ThreadRecord{}, seq+1
	}
	r.SessionID, r.Seq = l.session, seq
	l.records = append(l.records, r)
}

// ownerTurn records a turn crossing to the provider. A turn the replay
// already holds (a retried delivery) is not repeated.
func (l *consoleThreadLog) ownerTurn(t chattransport.Turn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !t.Owner || t.ID == "" || l.owner[t.ID] {
		return false
	}
	// The projection keeps only the prefix before a record it cannot use.
	// Start a new replay then, or this and every later turn would be hidden.
	if l.running == "" && (len(l.records) >= consoleThreadRecords || vm.ProjectThread(l.records).Resync) {
		l.restart()
		l.truncated = true
	}
	l.owner[t.ID], l.running = true, t.ID
	l.add(vm.ThreadRecord{Turn: t, State: vm.ThreadRunning})
	return true
}

// undelivered ends a turn whose write the transport refused. The controller
// keeps the text (outbox and composer).
func (l *consoleThreadLog) undelivered(t chattransport.Turn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.running == t.ID {
		l.running = ""
		l.add(vm.ThreadRecord{Turn: t, State: vm.ThreadInterrupted})
	}
}

func (l *consoleThreadLog) event(e chattransport.Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e.TurnID == "" {
		e.TurnID = l.running // as Durable attributes it
	}
	// Anything else is a runtime turn's, or late output after a turn's end.
	if l.running == "" || e.TurnID != l.running || e.Kind == chattransport.EventSession {
		return
	}
	if e.Kind == chattransport.EventResult || e.Kind == chattransport.EventExit {
		l.running = ""
	}
	if n := len(l.records); n > 0 && e.Kind == chattransport.EventTextDelta {
		last := &l.records[n-1].Event
		if last.Kind == e.Kind && last.TurnID == e.TurnID && last.MessageID == e.MessageID && len(last.Text) < consoleThreadDelta {
			last.Text += e.Text
			l.version++
			return
		}
	}
	l.add(vm.ThreadRecord{Event: e})
}

// consoleThreadMark is a position in a replay: n records are before it.
type consoleThreadMark struct {
	log   *consoleThreadLog
	epoch uint64
	n     uint64
	// waiting is the messages that the host had accepted then.
	waiting string
}

func (l *consoleThreadLog) here() consoleThreadMark {
	return consoleThreadMark{log: l, epoch: l.epoch, n: l.base + uint64(len(l.records))}
}

func (l *consoleThreadLog) mark() consoleThreadMark {
	if l == nil {
		return consoleThreadMark{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	m := l.here()
	m.waiting = l.waiting()
	return m
}

// took reports whether an owner turn with this text crossed after m. For a
// conversation that the host keeps it is any message the host accepted since.
func (m consoleThreadMark) took(text string) bool {
	m.log.mu.Lock()
	defer m.log.mu.Unlock()
	if m.log.hosted {
		return m.log.tookHosted(m)
	}
	from, text := uint64(0), strings.TrimSpace(text)
	if m.log.epoch == m.epoch && m.n > m.log.base {
		from = min(m.n-m.log.base, uint64(len(m.log.records)))
	}
	for _, r := range m.log.records[from:] {
		if r.Turn.Owner && strings.TrimSpace(r.Turn.Text) == text {
			return true
		}
	}
	return false
}

type consoleThreadSnapshot struct {
	mark      consoleThreadMark
	session   string
	version   uint64
	records   []vm.ThreadRecord
	truncated bool

	held     int // records, without a mark for what is left out
	hosted   bool
	delivery map[uint64]string
	queue    *control.MessageQueue
	facts    *control.SessionFacts
}

func (l *consoleThreadLog) snapshot() consoleThreadSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return consoleThreadSnapshot{mark: l.here(), session: l.session, version: l.version, records: l.numbered(), truncated: l.incomplete(),
		held: len(l.records), hosted: l.hosted, delivery: l.deliveries(), queue: l.queue, facts: l.facts}
}

// consoleThreadTap passes every call through unchanged and records what
// the projection needs.
type consoleThreadTap struct {
	chattransport.Transport
	log    *consoleThreadLog
	events chan chattransport.Event
	done   chan struct{}
	start  sync.Once
	stop   sync.Once
}

func (t *consoleThreadTap) Send(ctx context.Context, turn chattransport.Turn) error {
	recorded := t.log.ownerTurn(turn)
	err := t.Transport.Send(ctx, turn)
	if err != nil && recorded {
		t.log.undelivered(turn)
	}
	return err
}

func (t *consoleThreadTap) Events() <-chan chattransport.Event {
	t.start.Do(func() {
		src := t.Transport.Events()
		go func() {
			defer close(t.events)
			for {
				select {
				case <-t.done:
					return
				case e, ok := <-src:
					if !ok {
						return
					}
					t.log.event(e)
					select {
					case t.events <- e:
					case <-t.done:
						return
					}
				}
			}
		}()
	})
	return t.events
}

// Ask keeps the provider's permission broker reachable through Durable.
func (t *consoleThreadTap) Ask(ctx context.Context, a chattransport.PermissionAsk) (chattransport.Decision, error) {
	if broker, ok := t.Transport.(chatAsker); ok {
		return broker.Ask(ctx, a)
	}
	return chattransport.Decision{}, errors.New("provider has no structured permission broker")
}

func (t *consoleThreadTap) Close() error {
	t.stop.Do(func() { close(t.done) })
	return t.Transport.Close()
}

// tapConsoleThread wraps the provider transport of a structured chat launch
// before chattransport.Persisted (or the host's LaunchNativeChat) wraps it.
// The returned transport behaves exactly as tr and carries the replay the
// Console transcript is painted from.
func tapConsoleThread(tr chattransport.Transport) chattransport.Transport {
	if tr == nil {
		return nil
	}
	return &consoleThreadTap{Transport: tr, log: newConsoleThreadLog(), events: make(chan chattransport.Event, 64), done: make(chan struct{})}
}

// consoleThreadCurrent is the history of the chat that the controller has docked
// now: from the host's journal when the host keeps the conversation. A chat
// attached with neither the journal nor the tap has no transcript source.
func (w *Workspace) consoleThreadCurrent() *consoleThreadLog {
	w.chat.mu.Lock()
	tr := w.chat.tr
	w.chat.mu.Unlock()
	for range 2 {
		if hosted, ok := tr.(hostedChat); ok && hosted.ConversationID() != "" {
			return w.hostedThread(hosted.ConversationID())
		}
		if tap, ok := tr.(*consoleThreadTap); ok {
			return tap.log
		}
		if d, ok := tr.(*chattransport.Durable); ok {
			tr = d.Transport
		}
	}
	return nil
}

// webThreadSource is the same history for the Web Board, which masks it again
// for the browser. While no chat is open, the page keeps showing the
// conversation that was used last. Without either there is nothing to show.
func (w *Workspace) webThreadSource() (webboard.ThreadSource, bool) {
	log := w.consoleThreadCurrent()
	if log == nil {
		w.chat.mu.Lock()
		open := w.chat.tr != nil
		w.chat.mu.Unlock()
		if !open {
			log = w.hostedThread(w.newestHostedConversation())
		}
	}
	if log == nil {
		return webboard.ThreadSource{}, false
	}
	return w.webThread(log.snapshot()), true
}

func (w *Workspace) webThread(snap consoleThreadSnapshot) webboard.ThreadSource {
	src := webboard.ThreadSource{Session: snap.session, Version: snap.version, Records: snap.records,
		Truncated: snap.truncated, Secrets: w.consoleThreadSecrets()}
	snap.webConversation(&src)
	return src
}

// consoleThread is one Console session's transcript: the client's scroll
// and tool expansion over the docked chat's replay. It starts no goroutine
// or timer; it reads only when the shell calls it.
//
// The shell owner calls key while the Console has the keyboard (in place of
// handleNativeChatKey), view when painting the transcript area, notice for
// the line under it, toggleTools from its own key, and dispose when the
// Console is left. Construct it with newConsoleThread.
type consoleThread struct {
	w      *Workspace
	mu     sync.Mutex
	scroll console.ThreadScroll
	expand bool
	shown  consoleThreadKey
	layout console.ThreadLayout
	// sent is the message last submitted here, until it is known whether
	// the provider was handed it.
	sent     string
	sentMark consoleThreadMark
	past     consolePast // earlier turns that were asked for
}

type consoleThreadKey struct {
	mark                consoleThreadMark
	version             uint64
	cols, rows          int
	ascii, light, plain bool
	expand              bool
	secrets             string
	past                int
}

func (w *Workspace) newConsoleThread() *consoleThread { return &consoleThread{w: w} }

// dispose forgets the client state. The transport and its replay stay the
// chat controller's.
func (c *consoleThread) dispose() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.w, c.scroll, c.expand = nil, console.ThreadScroll{}, false
	c.shown, c.layout = consoleThreadKey{}, console.ThreadLayout{}
	c.sent, c.sentMark, c.past = "", consoleThreadMark{}, consolePast{}
}

func (c *consoleThread) workspace() *Workspace {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.w
}

func (w *Workspace) consoleThreadSecrets() []string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return append([]string(nil), w.state.KnownSecrets...)
}

// consoleThreadMask applies the workspace's known-secret policy, which the
// projection leaves to its caller.
func consoleThreadMask(t vm.Thread, secrets []string) vm.Thread {
	for i := range t.Turns {
		turn := &t.Turns[i]
		turn.Prompt = RedactContent(turn.Prompt, secrets)
		for j := range turn.Blocks {
			turn.Blocks[j].Text = RedactContent(turn.Blocks[j].Text, secrets)
		}
	}
	return t
}

// refresh returns the layout for cols×rows, rebuilt only when the replay,
// the size, the theme, the expansion or the secrets changed.
func (c *consoleThread) refresh(w *Workspace, cols, rows int) console.ThreadLayout {
	var snap consoleThreadSnapshot
	if log := w.consoleThreadCurrent(); log != nil {
		snap = log.snapshot()
	}
	secrets := w.consoleThreadSecrets()
	key := consoleThreadKey{mark: snap.mark, version: snap.version, cols: cols, rows: rows, plain: true, secrets: strings.Join(secrets, "\x00")}
	w.mu.RLock()
	if th := w.theme; th != nil {
		key.ascii, key.light, key.plain = !th.Unicode, th.Mode == ThemeLight, th.Mode == ThemeNoColor
	}
	w.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if was := c.shown.mark; was.log != snap.mark.log || was.epoch != snap.mark.epoch {
		// Another replay: its turn keys mean other turns.
		c.scroll, c.expand, c.past = console.ThreadScroll{}, false, consolePast{version: c.past.version + 1}
	}
	key.expand, key.past = c.expand, c.past.version
	if c.shown == key {
		return c.layout
	}
	thread := vm.ProjectThreadWithSecrets(snap.records, secrets)
	thread.Truncated = thread.Truncated || snap.truncated
	thread = consoleThreadPlaces(consoleThreadMask(thread, secrets), snap.mark.n-uint64(snap.held))
	c.past.join(&thread, snap.hosted)
	view := console.ThreadView{Cols: cols, Rows: rows, ASCII: key.ascii, Light: key.light, Plain: key.plain}
	if c.expand {
		view.Expanded = map[uint64]bool{}
		for _, turn := range thread.Turns {
			for _, b := range turn.Blocks {
				if b.Kind == chattransport.EventToolUse {
					view.Expanded[b.ID] = true
				}
			}
		}
	}
	c.layout, c.shown = view.Layout(thread), key
	return c.layout
}

// quiet reports an open chat in which nothing has been said yet.
func (c *consoleThread) quiet() bool {
	w := c.workspace()
	if w == nil {
		return false
	}
	log := w.consoleThreadCurrent()
	if log == nil {
		return false
	}
	snap := log.snapshot()
	return len(snap.records) == 0 && !snap.truncated
}

// view paints the transcript area alone: cols×rows cells, without the rule,
// the composer or the status line.
func (c *consoleThread) view(cols, rows int) []string {
	w := c.workspace()
	if w == nil || cols <= 0 || rows <= 0 {
		return nil
	}
	layout := c.refresh(w, cols, rows)
	c.mu.Lock()
	defer c.mu.Unlock()
	return layout.Render(c.scroll)
}

// key routes one key while the Console chat has the keyboard. Transcript
// scrolling is the Console's; every other key goes to the chat controller
// exactly as before (typing, paste, Enter, /marshal commands, Ctrl+C, Esc).
// It returns what the controller returns: false for keys it passes on
// (Ctrl+X, function keys, Ctrl+K), which the shell must route onward so
// that Stop still asks first.
func (c *consoleThread) key(ctx context.Context, event KeyEvent) bool {
	w := c.workspace()
	if w == nil || !w.nativeChatShown() || !w.nativeChatFocused() {
		return false
	}
	c.mu.Lock()
	cols, rows := c.shown.cols, c.shown.rows
	c.mu.Unlock()
	delta, latest := 0, false
	switch {
	case event.Type == KeyUp:
		delta = -1
	case event.Type == KeyDown:
		delta = 1
	case event.Type == KeyPgUp:
		delta = -max(1, rows-1)
	case event.Type == KeyPgDn:
		delta = max(1, rows-1)
	case event.Type == KeyMouse && event.MouseButton == 64:
		delta = -3
	case event.Type == KeyMouse && event.MouseButton == 65:
		delta = 3
	case event.Type == KeyEnd && w.consoleThreadDraft() == "":
		latest = true
	case event.Type == KeyEnter:
		return c.submit(ctx, w, event)
	default:
		return w.handleNativeChatKey(ctx, event)
	}
	if rows > 0 {
		layout := c.refresh(w, cols, rows)
		c.mu.Lock()
		was := c.scroll
		if latest {
			c.scroll = console.ThreadScroll{}
		} else {
			c.scroll = layout.Scroll(c.scroll, delta)
		}
		top := delta < 0 && c.scroll == was
		if !top && !c.past.loading {
			c.past.note = ""
		}
		c.mu.Unlock()
		if top {
			c.loadEarlier(w)
		}
		w.requestRepaint()
	}
	return true
}

func (w *Workspace) consoleThreadDraft() string {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.view.Text()
}

// submit hands Enter to the controller. A sent message returns the
// transcript to its latest row, as the controller does for its own.
func (c *consoleThread) submit(ctx context.Context, w *Workspace, event KeyEvent) bool {
	text := w.consoleThreadDraft()
	if strings.TrimSpace(text) == "" {
		return w.handleNativeChatKey(ctx, event)
	}
	mark := w.consoleThreadCurrent().mark()
	handled := w.handleNativeChatKey(ctx, event)
	said := w.consoleThreadSaid(text)
	c.mu.Lock()
	c.scroll = console.ThreadScroll{}
	if said {
		// A command keeps the earlier message: it may still be unsent.
		c.sent, c.sentMark = text, mark
	}
	c.mu.Unlock()
	return handled
}

// consoleThreadSaid reports whether the controller took the submitted text
// as a chat message. A command is never a chat entry, and a Manual step said
// in words has its reply noted before the key returns.
func (w *Workspace) consoleThreadSaid(text string) bool {
	w.chat.mu.Lock()
	entries := w.chat.view.Entries()
	w.chat.mu.Unlock()
	for i := len(entries) - 1; i >= 0; i-- {
		switch entries[i].Role {
		case chat.You:
			return strings.TrimSpace(entries[i].Text) == strings.TrimSpace(text)
		case chat.Note:
			return false
		}
	}
	return false
}

// consoleThreadNotice is what the controller last told the owner in the
// chat: a refusal, a provider error, or the answer to a Manual step said in
// words. None of these is a transcript record.
type consoleThreadNotice struct {
	Text   string
	Failed bool
	// Unsent is the message the provider was never handed. The transcript
	// cannot show it, so the shell must, until the next message.
	Unsent string
}

// notice returns the controller's newest note since the owner's last
// message, masked for display. The zero value means there is none.
func (c *consoleThread) notice() consoleThreadNotice {
	w := c.workspace()
	if w == nil {
		return consoleThreadNotice{}
	}
	w.chat.mu.Lock()
	entries := w.chat.view.Entries()
	if w.chat.tr == nil {
		entries = nil
	}
	w.chat.mu.Unlock()
	secrets := w.consoleThreadSecrets()
	mask := func(s string) string { return redactChatText(redaction.StripDiagnosticControls(s), secrets) }
	var n consoleThreadNotice
	failed := false // anything failed since the owner's last message
	for i := len(entries) - 1; i >= 0 && entries[i].Role != chat.You; i-- {
		e := entries[i]
		if e.Role != chat.Note && e.Role != chat.Error {
			continue
		}
		if n.Text == "" {
			n.Text, n.Failed = mask(e.Text), e.Role == chat.Error
		}
		failed = failed || e.Role == chat.Error
	}
	if log := w.consoleThreadCurrent(); log != nil {
		// Later messages wait until the owner knows about this one.
		if text := log.uncertainMessage(); text != "" {
			n.Text, n.Failed = "Not known whether your message arrived: "+mask(chattransport.OneLine(text, 80)), true
		}
	}
	c.mu.Lock()
	sent, mark := c.sent, c.sentMark
	c.mu.Unlock()
	if failed && sent != "" && mark.log != nil && mark.log == w.consoleThreadCurrent() && !mark.took(sent) {
		n.Unsent = mask(sent)
	}
	return n
}

// toggleTools opens or closes every tool row's details (the name and
// observed outcome; no other tool data has a display-safe source).
func (c *consoleThread) toggleTools() {
	w := c.workspace()
	if w == nil {
		return
	}
	c.mu.Lock()
	c.expand = !c.expand
	c.mu.Unlock()
	w.requestRepaint()
}
