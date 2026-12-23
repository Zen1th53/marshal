package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/events"
	"github.com/Zen1th53/marshal/internal/marshal"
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
	opened    time.Time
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
	last   uint64                // the newest record that was read
	bytes  int
	// lost has the messages and calls of a long turn whose beginning was left
	// out; what still comes of them has nothing to belong to.
	lost map[threadPart]bool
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
	l.opened = time.Now()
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
	return consoleThreadMark{log: l, epoch: l.epoch, n: max(l.last, l.base+uint64(len(l.records)))}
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

	opened   time.Time
	clock    journalTurn
	first    uint64 // records of the conversation before these
	hosted   bool
	delivery map[uint64]string
	queue    *control.MessageQueue
	facts    *control.SessionFacts
}

func (l *consoleThreadLog) snapshot() consoleThreadSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return consoleThreadSnapshot{mark: l.here(), session: l.session, version: l.version, records: l.numbered(), truncated: l.incomplete(),
		opened: l.opened, clock: l.turn, first: l.base, hosted: l.hosted, delivery: l.deliveries(), queue: l.queue, facts: l.facts}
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
	if h := w.hostWatch.Load(); h != nil && src.Facts != nil {
		// The host tells its facts when something happens in the conversation;
		// the machine does not wait for that.
		facts := *src.Facts
		facts.Signals.Warnings = app.FreshHostWarnings(facts.Signals.Warnings, h.observation())
		src.Facts = &facts
	}
	if len(snap.records) == 0 {
		src.Note = w.earlierChatNote(snap.session)
	}
	return src
}

// consoleThread is one Console session's transcript: the client's scroll
// and tool expansion over the docked chat's replay. Tool output is read in the background
// only when the owner opens a call.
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
	nav    threadNavigation
	shown  consoleThreadKey
	layout console.ThreadLayout
	// sent is the message last submitted here, until it is known whether
	// the provider was handed it.
	sent     string
	sentMark consoleThreadMark
	unsent   string      // sent, once it is known to have failed
	past     consolePast // earlier turns that were asked for
	carded   bool        // a card stands below the conversation
}

type consoleThreadKey struct {
	mark                consoleThreadMark
	version             uint64
	cols, rows          int
	ascii, light, plain bool
	expand              bool
	secrets             string
	past                int
	revision            uint64
	second              int64
	run                 string
	sequence            events.Sequence
}

func (w *Workspace) newConsoleThread() *consoleThread { return &consoleThread{w: w} }

// dispose forgets the client state. The transport and its replay stay the
// chat controller's.
func (c *consoleThread) dispose() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.w, c.scroll, c.expand = nil, console.ThreadScroll{}, false
	c.nav = threadNavigation{}
	c.shown, c.layout = consoleThreadKey{}, console.ThreadLayout{}
	c.sent, c.sentMark, c.unsent, c.past = "", consoleThreadMark{}, "", consolePast{}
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
		turn.Engine = RedactContent(turn.Engine, secrets)
		turn.Model = RedactContent(turn.Model, secrets)
		turn.After = RedactContent(turn.After, secrets)
		turn.Cut = RedactContent(turn.Cut, secrets)
		for j := range turn.Blocks {
			turn.Blocks[j].Text = RedactContent(turn.Blocks[j].Text, secrets)
			turn.Blocks[j].Detail = RedactContent(turn.Blocks[j].Detail, secrets)
		}
	}
	return t
}

// threadMerges projects only the current board's ordered, sequence-deduplicated
// decisions. A replay starts at attachment, even when it loads older prompts.
// Keep the line with the turn that preceded the merge as later replies arrive.
func (s consoleThreadSnapshot) threadMerges(p *MarshalPanel, turns []vm.ThreadTurn, secrets []string) map[string][]string {
	if p == nil || p.RunID == "" || s.opened.IsZero() || len(turns) == 0 {
		return nil
	}
	var lines map[string][]string
	for _, e := range p.Board.Events {
		if e.Type != events.EventTypeMarshalTaskMerged || e.RunID != p.RunID || e.TaskID == "" ||
			e.At.Before(s.opened) || marshal.IntegrationReusedHead(e) {
			continue
		}
		for i := len(turns) - 1; i >= 0; i-- {
			t := &turns[i]
			if t.StartedAt == nil || t.StartedAt.After(e.At) {
				continue
			}
			name := threadMergeName(p, e.TaskID)
			if lines == nil {
				lines = make(map[string][]string)
			}
			lines[t.ID] = append(lines[t.ID], redactChatText(name, secrets)+" merged")
			break
		}
	}
	return lines
}

// Manual order numbers are user-facing. Other task keys are private.
func threadMergeName(p *MarshalPanel, id string) string {
	if suffix, ok := strings.CutPrefix(id, "order-"); ok {
		if n, err := strconv.Atoi(suffix); err == nil && n > 0 && suffix == strconv.Itoa(n) {
			return id
		}
	}
	for _, task := range p.Board.Tasks {
		if task.ID == id && task.Title != id {
			if title := welcomeSafeName(task.Title); title != "" {
				return title
			}
		}
	}
	return "Task"
}

// refresh returns the layout for cols×rows, rebuilt only when the replay,
// the board decisions, the size, the theme, the expansion or the secrets changed.
func (c *consoleThread) refresh(w *Workspace, cols, rows int) console.ThreadLayout {
	var snap consoleThreadSnapshot
	if log := w.consoleThreadCurrent(); log != nil {
		snap = log.snapshot()
	}
	secrets := w.consoleThreadSecrets()
	key := consoleThreadKey{mark: snap.mark, version: snap.version, cols: cols, rows: rows, plain: true, secrets: strings.Join(secrets, "\x00")}
	w.mu.RLock()
	panel := w.state.Marshal
	if th := w.theme; th != nil {
		key.ascii, key.light, key.plain = !th.Unicode, th.Mode == ThemeLight, th.Mode == ThemeNoColor
	}
	w.mu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if was := c.shown.mark; was.log != snap.mark.log || was.epoch != snap.mark.epoch {
		// Another replay: its turn keys mean other turns.
		c.scroll, c.expand, c.past = console.ThreadScroll{}, false, consolePast{version: c.past.version + 1}
		c.nav = threadNavigation{}
	} else if panel == nil && c.shown.run != "" {
		// Manual delivery can clear the panel before the closed snapshot
		// arrives. Remember only this replay's run across that gap.
		key.run = c.shown.run
		if last := w.lastRun.Load(); last != nil && last.panel != nil && last.panel.RunID == key.run {
			panel = last.panel
		}
	}
	if panel != nil {
		key.run, key.sequence = panel.RunID, panel.Board.Seq
	}
	if next := w.nextGoal.Load(); next != nil && next.afterRun == key.run {
		panel, key.run, key.sequence = nil, "", 0
	}
	now := time.Now()
	key.revision = c.nav.revision
	if snap.clock.id != "" && snap.clock.times.EndedAt.IsZero() {
		key.second = now.Unix()
	}
	key.expand, key.past = c.expand, c.past.version
	if c.shown == key {
		return c.layout.WithHelp(c.nav.help(secrets))
	}
	thread := vm.ProjectThreadWithSecrets(snap.records, secrets)
	thread.Truncated = thread.Truncated || snap.truncated
	snap.firstWords(&thread)
	thread = consoleThreadPlaces(thread, snap.first)
	c.past.join(&thread, snap.hosted)
	thread = consoleThreadMask(thread, secrets)
	view := console.ThreadView{Cols: cols, Rows: rows, ASCII: key.ascii, Light: key.light, Plain: key.plain, Interactive: true, Now: now,
		Merges: snap.threadMerges(panel, thread.Turns, secrets)}
	if c.nav.open != 0 {
		// A call opened while running acquires output only on completion.
		if c.nav.request == nil && snap.hosted && thread.Available {
			for _, t := range thread.Turns {
				for _, b := range t.Blocks {
					if b.ID == c.nav.open && b.HasOutput && b.Kind == chattransport.EventToolUse {
						c.readTool(w, snap.session, b)
					}
				}
			}
		}
		view.Expanded = map[uint64]bool{c.nav.open: true}
		view.OutputID = c.nav.open
		view.Output = redactChatText(c.nav.output, secrets)
	}
	if c.expand {
		view.Expanded = map[uint64]bool{}
		for _, turn := range thread.Turns {
			for _, b := range turn.Blocks {
				if b.Kind == chattransport.EventToolUse || b.Kind == vm.BlockToolGroup {
					view.Expanded[b.ID] = true
				}
			}
		}
	}
	c.layout, c.shown = view.Layout(thread), key
	if c.nav.finding && c.nav.query != "" {
		matches := c.layout.Find(c.nav.query)
		c.nav.total = len(matches)
		c.nav.index = min(c.nav.index, len(matches))
		for i, match := range matches {
			if match == c.scroll {
				c.nav.index = i + 1
				break
			}
		}
	}
	return c.layout.WithHelp(c.nav.help(secrets))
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
	if c.carded && !c.nav.finding && c.nav.message == "" {
		// A card stands right after the last message. The keys come back with it gone.
		layout = layout.WithHelp(nil)
	}
	return layout.Render(c.scroll)
}

// Board TYPE can own the empty prompt while the transcript stays on screen.
// Keep the displayed thread shortcuts available after reattaching, without
// taking editing keys from a draft or changing which editor has focus.
func (w *Workspace) boardThreadFindKey(event KeyEvent) bool {
	c := w.consoleMount
	if c == nil || c.thread == nil || c.focus == nil || c.keys || c.focus.keys ||
		c.editor.Open || c.delivery.open || c.attention.dock.Target().Kind != "" || event.settled {
		return false
	}
	thread := c.thread
	thread.mu.Lock()
	finding, cols, rows := thread.nav.finding, thread.shown.cols, thread.shown.rows
	thread.mu.Unlock()
	if rows <= 0 {
		return false
	}
	delta := threadScrollStep(event)
	if event.Type == KeyUp || event.Type == KeyDown {
		delta = 0 // the arrows belong to the prompt
	}
	if !finding && delta == 0 {
		switch event.Type {
		case KeyCtrlF, KeyCtrlP, KeyCtrlN, KeyCtrlD, KeyCtrlB, KeyEnd:
		default:
			return false
		}
	}
	// Scrolling leaves a draft alone; every other key would edit it.
	if w.composer.Text() != "" && delta == 0 || w.composer.IsSearchMode() || !w.consoleInputFree() ||
		w.stopAsk.Load() || w.interruptArmed || w.keyQuestionOpen() || !w.consoleKeysFree() ||
		w.homeThread() != thread {
		return false
	}
	if delta != 0 {
		thread.scrollBy(w, event, delta, cols, rows)
		return true
	}
	if event.Type == KeyEnd {
		if finding || w.scrollOffset > 0 {
			return false
		}
		w.chatLine.mu.Lock()
		menu := w.chatLine.menu != menuNone
		w.chatLine.mu.Unlock()
		if menu {
			return false
		}
		thread.mu.Lock()
		moved := thread.scroll != (console.ThreadScroll{})
		thread.scroll = console.ThreadScroll{}
		thread.mu.Unlock()
		return moved
	}
	return thread.threadKey(w, event, cols, rows)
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
	if rows > 0 && c.threadKey(w, event, cols, rows) {
		return true
	}
	delta := threadScrollStep(event)
	switch {
	case delta != 0:
	case event.Type == KeyEnd && w.consoleThreadDraft() == "":
	case event.Type == KeyEnter:
		return c.submit(ctx, w, event)
	default:
		return w.handleNativeChatKey(ctx, event)
	}
	if rows > 0 {
		c.scrollBy(w, event, delta, cols, rows)
	}
	return true
}

// threadScrollStep is how far a key or the wheel scrolls the conversation, in
// rows, or in pages for Page Up and Page Down; 0 for any other key.
func threadScrollStep(event KeyEvent) int {
	switch {
	case event.Type == KeyUp || event.Type == KeyPgUp:
		return -1
	case event.Type == KeyDown || event.Type == KeyPgDn:
		return 1
	case event.Type == KeyMouse && event.MouseButton == 64:
		return -3
	case event.Type == KeyMouse && event.MouseButton == 65:
		return 3
	}
	return 0
}

// scrollBy scrolls the conversation by delta, 0 for its latest message. At its
// top it asks for the messages before it.
func (c *consoleThread) scrollBy(w *Workspace, event KeyEvent, delta, cols, rows int) {
	layout := c.refresh(w, cols, rows)
	c.mu.Lock()
	was := c.scroll
	if event.Type == KeyPgUp || event.Type == KeyPgDn {
		delta *= layout.PageSize()
	}
	if delta == 0 {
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

func (w *Workspace) consoleThreadDraft() string {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	return w.chat.view.Text()
}

// consoleThreadCaret is the draft, and the byte its caret stands before.
func (w *Workspace) consoleThreadCaret() (text string, at int) {
	w.chat.mu.Lock()
	defer w.chat.mu.Unlock()
	text = w.chat.view.Text()
	return text, len(string([]rune(text)[:w.chat.view.Cursor()]))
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
		c.sent, c.sentMark, c.unsent = text, mark, ""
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
	newest := true
	for i := len(entries) - 1; i >= 0 && entries[i].Role != chat.You; i-- {
		e := entries[i]
		if e.Role != chat.Note && e.Role != chat.Error || e.Kept {
			continue
		}
		if newest && !(e.Role == chat.Note && w.chatResultOver(e.Text)) {
			n.Text, n.Failed = mask(e.Text), e.Role == chat.Error
		}
		// News that is over leaves the line empty: older news is no truer.
		newest = false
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
	if sent != "" && mark.log != nil && mark.log == w.consoleThreadCurrent() && !mark.took(sent) {
		// A step said in words is no answer to this message: it stays unsent
		// until it is sent, or another one takes its place.
		c.mu.Lock()
		if failed && c.sent == sent {
			c.unsent = sent
		}
		failed = c.unsent == sent
		c.mu.Unlock()
		if failed {
			n.Unsent = mask(sent)
		}
	}
	return n
}

// toggleTools toggles summaries only. Output is fetched for a single call.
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

// threadNavigation belongs to one replay in one window. No search or copy
// operation reads the provider, the draft or a hidden tool result.
type threadNavigation struct {
	revision     uint64
	finding      bool
	query        string
	index, total int
	message      string
	open         uint64
	output       string
	request      *control.ReadOutput
}

func (n threadNavigation) help(secrets []string) []string {
	if !n.finding {
		if n.message != "" {
			return []string{n.message}
		}
		return []string{"Ctrl+F Find & keys   Ctrl+P/N Prompts   Ctrl+D Tool   Ctrl+B Copy conversation"}
	}
	line := fmt.Sprintf("Find %d/%d  %s", n.index, n.total, redactChatText(n.query, secrets))
	if n.message != "" {
		line = n.message
	}
	return []string{line, "Enter next match   Ctrl+F close find", "Ctrl+P/N previous/next prompt", "Left/Right tools   Ctrl+D open/close tool", "Ctrl+B copy conversation   Ctrl+W copy reply"}
}

func (c *consoleThread) threadKey(w *Workspace, e KeyEvent, cols, rows int) bool {
	// A provider menu has first claim on its input.
	w.chatLine.mu.Lock()
	menu := w.chatLine.menu != menuNone
	w.chatLine.mu.Unlock()
	if menu {
		return false
	}
	c.mu.Lock()
	active := c.nav.finding
	c.nav.message = ""
	c.mu.Unlock()
	switch e.Type {
	case KeyCtrlF, KeyCtrlP, KeyCtrlN, KeyCtrlD, KeyCtrlB:
	case KeyCtrlW, KeyLeft, KeyRight, KeyRune, KeyBackspace, KeyPaste, KeyEnter:
		if !active {
			return false
		}
	default:
		return false
	}
	layout := c.refresh(w, cols, rows)
	defer w.requestRepaint()
	c.mu.Lock()
	defer c.mu.Unlock()
	n := &c.nav
	if layout.Empty() {
		c.nav.finding = false
		return active
	}
	if !n.finding && active {
		return true
	}
	switch e.Type {
	case KeyCtrlF:
		n.finding = !n.finding
		n.query, n.index, n.total = "", 0, 0
	case KeyCtrlP, KeyCtrlN:
		step := -1
		if e.Type == KeyCtrlN {
			step = 1
		}
		c.scroll = layout.Prompt(c.scroll, step)
	case KeyCtrlB, KeyCtrlW:
		var text, label string
		if e.Type == KeyCtrlB {
			var count int
			text, count = layout.ConversationText()
			label = fmt.Sprintf("%d loaded turns", count)
			if count == 1 {
				label = "1 loaded turn"
			}
		} else {
			text, label = layout.Reply(c.scroll), "reply"
		}
		switch {
		case strings.TrimSpace(text) == "":
			n.message = "Nothing to copy here."
		case w.terminal.SendCopy(text) != nil:
			n.message = "Could not send the copy to the terminal."
		default:
			n.message = "Sent " + label + " to the terminal for copying."
		}
	case KeyCtrlD, KeyLeft, KeyRight:
		step := 0
		if e.Type == KeyLeft {
			step = -1
		} else if e.Type == KeyRight {
			step = 1
		}
		pos, b := layout.Tool(c.scroll, step)
		if b.ID == 0 {
			n.message = "No tool in the loaded turns."
			return true
		}
		c.scroll = pos
		if step == 0 {
			c.toggleTool(b.ID)
		}
	case KeyRune, KeyBackspace, KeyPaste, KeyEnter:
		switch e.Type {
		case KeyRune:
			if len(n.query) < 512 {
				n.query += string(e.Rune)
			}
		case KeyPaste:
			n.query = chattransport.OneLine(n.query+e.Paste, 512)
		case KeyBackspace:
			_, size := utf8.DecodeLastRuneInString(n.query)
			n.query = n.query[:len(n.query)-size]
		}
		matches := layout.Find(n.query)
		n.total = len(matches)
		if n.total == 0 {
			n.index = 0
			return true
		}
		if e.Type == KeyEnter {
			n.index = n.index%n.total + 1
		} else {
			n.index = 1
		}
		c.scroll = matches[n.index-1]
	default:
		return false
	}
	return true
}

func (c *consoleThread) toggleTool(id uint64) {
	n := &c.nav
	n.revision++
	n.request, n.output = nil, ""
	if n.open == id {
		n.open = 0
	} else {
		n.open = id
	}
}

// readTool runs under c.mu. A late response must not replace a reopened
// call or a result in another conversation with the same record number.
func (c *consoleThread) readTool(w *Workspace, session string, b vm.ThreadBlock) {
	n := &c.nav
	req := &control.ReadOutput{Record: b.ID}
	n.request, n.output = req, "Loading output..."
	const failed = "Output unavailable. Close and reopen to retry."
	if !w.startBackground(w.workers.context(), func(ctx context.Context) {
		result, err := w.toolOutput(ctx, session, req.Record)
		text := failed
		if err == nil {
			text = redactChatText(string(result.Text), w.consoleThreadSecrets())
			if b.OutputCut || result.Shortened {
				text = "Earlier output omitted.\n" + text
			}
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.nav.request == req {
			c.nav.output = text
			c.nav.revision++
			w.requestRepaint()
		}
	}) {
		n.output = failed
	}
}
