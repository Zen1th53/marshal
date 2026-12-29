package conversation

import (
	"cmp"
	"context"
	"embed"
	"io/fs"
	"maps"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/web/sections/conversation/attached"
	"github.com/Zen1th53/marshal/internal/web/sections/conversation/pair"
)

//go:embed *.js *.css
var files embed.FS

// Files are the page files of this node.
func Files() fs.FS { return files }

// PairFiles are those of the node for two models.
func PairFiles() fs.FS { return pair.Files() }

// Chat is what the page knows of the conversations: the one that is open, and
// those whose reply is still on its way. It keeps nothing itself.
type Chat struct {
	needs   Needs
	changed func()
	ctx     context.Context
	end     context.CancelFunc
	running sync.WaitGroup

	switching sync.Mutex // one change of the open conversation at a time
	dismissed int        // number of notices dismissed since opening

	mu       sync.Mutex
	open     *talk
	replying map[*talk]bool
	next     int // numbers what the page has to tell apart
	engines  []Engine
	trouble  string // why no engine is known
	looking  bool   // the engines are asked, or will be again in a moment
	lookNow  chan struct{}
	project  Project
	uploads  string
	folder   *attached.Folder // where the attached files wait; nil before the first one
	attached map[string]upload
	expired  map[[32]byte]bool
	answers  map[string]*settled
	order    []string
	beside   []*beside
	about    []*aboutSent
	ended    func() // called after every reply
	metLimit func(engine string)
	signs    func(SignIn) (Signing, bool)
	lastPick Voice    // last lead model chosen in this window
	start    start    // what a new conversation starts with, as it was told last
	notices  []string // sentences that belong to no reply, until they are closed
	told     []*told  // those that Needs.Told gives
	waits    []Waiting
	last     Summary   // the conversation that was used last, as an empty one offers it
	cuts     []Waiting // conversations whose last reply was cut off
	ends     []Ended
	wake     chan struct{}
	did      []*did
	asks     []*asking
	commands map[string][]Command // by engine, as they were told during a reply
	advising map[string]Advising  // by engine, as Two.Advising told it last
	choosing chan struct{}        // something changed that may be a choice
	readied  choice               // what GetReady was told last, or a message went out with
	copying  bool                 // a copy is being opened, and does not have its models yet
}

// pointed is a place on the map that the next message is about.
type pointed struct{ name, text string }

// talk is one conversation in the page. Its page id stays the same from the
// first word on; the kept one is known only when the reply begins.
type talk struct {
	pointed               *pointed // what goes with the next message
	page                  string
	kept                  string
	engine, model, effort string
	chosen                bool            // the user picked the model
	leveled               bool            // the user picked the effort
	picked                bool            // one of them, or a permission mode, was picked in this conversation
	modes                 map[string]mode // by engine, the permission mode it works in here
	turns                 []*turn
	used, size            int
	asked                 *question
	questions             []*question // in arrival order, including answers that may be retried
	lately                time.Time   // when it was last used, as far as it was read
	shared                []Queued    // what waits in Needs.Queue
	queued                []string    // the messages that this window has put there
	cutOff                string      // the kept ID of the last turn, when it was cut off
	onlySecond            bool        // with cutOff: the lead had come to its end

	second  *second // advises beside the lead; nil: one model. It is never changed, only replaced
	who     Who     // which of the two the next message goes to; empty is both
	discuss bool    // the two are to discuss the next message, whatever who is; it holds for that one only
	pairing bool    // the two are being kept
	removed *removed
	unkept  bool   // they were changed before the first message had its conversation
	changes int    // counts the changes of the two in this window
	seen    string // what Two.Kept told last
}

// mode is a permission mode of an engine in one conversation. An empty id is the
// engine's own start mode.
type mode struct {
	id   string
	next bool // the user picked it, and no message has gone out with it yet
}

// start is what a new conversation starts with.
type start struct {
	engine, model, effort string
	modes                 map[string]string // by engine
}

func (a start) same(b start) bool {
	return a.engine == b.engine && a.model == b.model && a.effort == b.effort && maps.Equal(a.modes, b.modes)
}

type question struct {
	Question
	card    string
	since   time.Time
	counted time.Time // until then its wait is taken out of the time of the steps
}

type turn struct {
	original     *Message // only while following a message sent by this window
	resend       bool
	silentSince  time.Time // when the engine's silence began, as Marshal told it last; its next sign ends that
	sign         time.Time // when it gave its last sign
	handed       time.Time // when the other one of a discussion had ended and its turn came
	processAlive *bool

	after    []string
	id       string
	kept     string // its kept ID, once it is known
	old      bool   // it was read without an ID, as those of an earlier Marshal are
	prompt   string
	engine   string
	model    string
	state    string // running, streaming, complete, interrupted, failed
	failure  string
	button   Button // helps against the failure
	signIn   *SignIn
	missing  bool   // the engine's program is not here
	limited  bool   // a usage limit was the reason
	held     bool   // Marshal itself kept the message back
	steps    []Step // what the engine wants to do, as it was told last
	cut      string // why an interrupted turn ended
	started  time.Time
	finished time.Time
	facts    Facts
	blocks   []*block
	cancel   context.CancelFunc
	stopping bool
	refused  bool // the user said No, and nothing has followed yet
	followed bool // another window sent the message
	live     bool // it was still running when it was read
	with     goods
	thinking bool   // the engine thinks now
	heard    bool   // something of the engine's own has come
	real     string // the model behind the engine's entry for its default
	idle     bool   // discussed, and nothing was changed: an order can still be open
	withheld bool   // engines are no longer told it
	marked   bool   // that was heard only after the turn had been read
	forgot   bool   // something was forgotten while its reply ran
	untimed  bool   // nobody told how long it took
	second   *turn  // the reply of the second model
	advises  bool   // it is such a reply
	absent   bool   // only the second was asked, so there is no reply of the lead
}

type block struct {
	id       string
	kind     string // text, tool_use, note, progress, retry, added, thought
	state    string
	text     string
	tool     string // what tells a tool apart
	asked    string // the question that a note answers
	started  time.Time
	took     time.Duration
	waited   time.Duration // of the time since started, how long a question waited for the user
	change   string        // what it changed in files
	output   string        // what a command wrote, the end of it
	cut      bool          // the output was longer
	refused  bool          // it was under way when the user said No
	command  string        // the command in the text of a note
	question bool          // a kept note with a question
	quiet    time.Duration // a running command has printed nothing for so long
	exchange *Exchange     // a note that is the line over an exchange
	over     bool          // the end of that exchange is written down
	outcome  bool          // a note that is the line below one
	closed   bool          // no more text joins this one
}

// New begins with an empty conversation.
func New(needs Needs) *Chat {
	ctx, end := context.WithCancel(context.Background())
	c := &Chat{needs: needs, ctx: ctx, end: end,
		replying: map[*talk]bool{}, attached: map[string]upload{}, expired: map[[32]byte]bool{}, answers: map[string]*settled{},
		wake: make(chan struct{}, 1), lookNow: make(chan struct{}, 1), choosing: make(chan struct{}, 1), commands: map[string][]Command{}}
	c.open = &talk{page: c.number("chat")}
	if c.needs.Uploads != nil {
		if dir, paths, err := c.needs.Uploads(); err == nil && filepath.IsAbs(dir) {
			c.uploads = dir
			if paths != nil {
				// A second window can save a file and close while the first
				// inventory is being read. Only collect folders already idle
				// before reading the references again.
				idle := attached.Inactive(dir)
				if len(idle) > 0 {
					if same, current, err := needs.Uploads(); err == nil && same == dir && current != nil {
						idle.Clear(current)
					}
				}
			}
		}
	}
	return c
}

// Begin asks for the project and the engines, before any page is open. changed
// is called whenever there is something new to draw.
func (c *Chat) Begin(changed func()) {
	c.changed = changed
	if c.needs.GetReady != nil {
		c.changed = func() {
			changed()
			select {
			case c.choosing <- struct{}{}:
			default:
			}
		}
		c.running.Add(1)
		go c.readier()
	}
	if project, err := c.needs.Project(); err == nil {
		c.project = project
	}
	if c.needs.News != nil {
		c.running.Add(1)
		go c.hear(c.needs.News(c.ctx))
	}
	if c.needs.Told != nil {
		c.running.Add(1)
		go c.hearTold(c.needs.Told(c.ctx))
	}
	if c.needs.ModesMoved != nil {
		c.running.Add(1)
		go c.hearModes(c.needs.ModesMoved(c.ctx))
	}
	c.begin(c.open)
	c.look()
	c.running.Add(1)
	go c.watchQueue()
	if c.needs.Remarked != nil {
		c.running.Add(1)
		go c.watchRemarks(c.needs.Remarked(c.ctx))
	}
	if c.needs.Follow != nil {
		c.running.Add(1)
		go c.watch()
	}
	if c.needs.Waiting != nil {
		c.running.Add(1)
		go c.askWaits()
	}
	c.running.Add(1)
	go c.keepLast()
	if c.needs.CutOffs != nil && c.needs.SendAgain != nil && c.needs.Leave != nil {
		c.running.Add(1)
		go c.askCuts()
	}
	if c.needs.Two != nil {
		c.running.Add(1)
		go c.watchTwo()
	}
}

// hear shows the notices that come while the window is open.
func (c *Chat) hear(news <-chan string) {
	defer c.running.Done()
	for {
		select {
		case <-c.ctx.Done():
			return
		case text, more := <-news:
			if !more {
				return
			}
			c.mu.Lock()
			fresh := text != "" && !slices.Contains(c.notices, text)
			if fresh {
				c.notices = append(c.notices, text)
			}
			c.mu.Unlock()
			if fresh {
				c.changed()
			}
		}
	}
}

// Again asks once more what a new conversation starts with, after a setting was
// changed, so that an empty conversation shows it. The engines are asked only
// when that is something else now: one that does not answer costs a start.
func (c *Chat) Again() {
	now := c.starts()
	c.mu.Lock()
	t, before := c.open, c.start
	c.mu.Unlock()
	if now.same(before) {
		return
	}
	c.begin(t)
	if now.modes = before.modes; !now.same(before) {
		c.look()
	}
	c.changed()
}

// AfterReply names what is called when a reply has ended. Call it before Begin.
func (c *Chat) AfterReply(f func()) { c.ended = f }

// AtLimit names what is called when an engine says that its limit is reached, before the
// reply has ended too. Call it before Begin.
func (c *Chat) AtLimit(f func(engine string)) { c.metLimit = f }

// atLimit reports whether an event says that a usage limit is reached. It can come as a
// question, which has nothing but its words.
func (e Event) atLimit() bool {
	switch e.Kind {
	case Asked:
		return e.Question.Answer == "" && strings.HasPrefix(e.Question.Text, "The usage limit of your ")
	case Failed, FailedWithButton:
		return e.Limited || usageLimit(e.Text)
	}
	return false
}

func usageLimit(text string) bool { return strings.Contains(strings.ToLower(text), "usage limit") }

// About keeps what the user pointed at for the next message: its name for the
// page and its text for the engine. An empty text takes it back.
func (c *Chat) About(conversation, name, text string) string {
	c.mu.Lock()
	if conversation != "" && conversation != c.open.page {
		c.mu.Unlock()
		return "Another conversation is open now."
	}
	c.open.pointed = nil
	if text != "" {
		c.open.pointed = &pointed{name: name, text: text}
	}
	c.mu.Unlock()
	c.changed()
	return ""
}

// Leads is the engine, the model and the effort of the open conversation.
func (c *Chat) Leads() (engine, model, effort string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settled(c.open)
}

// StartModes are the permission modes of each engine by its ID, for work that begins
// anew. What was chosen in a conversation does not count for it.
func (c *Chat) StartModes() map[string]StartModes {
	c.mu.Lock()
	defer c.mu.Unlock()
	all := map[string]StartModes{}
	for _, e := range c.engines {
		all[e.ID] = StartModes{Set: c.startsIn(e), Own: e.startMode(), Modes: e.Modes}
	}
	return all
}

// LookAtStartModes asks again which modes Settings give, because another window can have
// changed them, and reports whether they are others now.
func (c *Chat) LookAtStartModes() bool {
	if c.needs.StartModes == nil {
		return false
	}
	now := maps.Clone(c.needs.StartModes())
	c.mu.Lock()
	defer c.mu.Unlock()
	moved := !maps.Equal(now, c.start.modes)
	c.start.modes = now
	return moved
}

// StartModes are the permission modes that work of one engine can begin in.
type StartModes struct {
	Set   string // the one of Settings; empty when nothing was chosen there
	Own   string // the one the engine starts in by itself, when known
	Modes []Mode // nil while they are not known
}

// Kept is the kept ID of the open conversation, or "" before its first message.
func (c *Chat) Kept() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.open.kept
}

// Replies reports whether a reply is on its way in any conversation.
func (c *Chat) Replies() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.replying) > 0
}

// End stops every reply and does not wait. Close is still to be called.
func (c *Chat) End() { c.end() }

// Close stops every reply and waits for its end.
func (c *Chat) Close() {
	c.end()
	c.running.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.folder != nil {
		c.folder.Release()
		c.folder = nil
	}
}

func (c *Chat) number(of string) string {
	c.next++
	return of + "-" + strconv.Itoa(c.next)
}

// fresh is a conversation without a word. Without Start it goes on with the
// engine and the model of the one before it. It asks outside, so it is called
// without mu.
func (c *Chat) fresh() *talk {
	c.mu.Lock()
	t := &talk{page: c.number("chat")}
	if c.needs.Start == nil {
		t.engine, t.model, t.effort = c.open.engine, c.open.model, c.open.effort
		t.chosen, t.leveled = c.open.chosen, c.open.leveled
	}
	c.mu.Unlock()
	c.begin(t)
	return t
}

// starts asks what a new conversation starts with. It is called without mu.
func (c *Chat) starts() (s start) {
	if c.needs.Start != nil {
		s.engine, s.model, s.effort = c.needs.Start()
	}
	if c.needs.StartModes != nil {
		s.modes = maps.Clone(c.needs.StartModes())
	}
	return s
}

// begin gives an empty conversation what it starts with, unless the user picked
// something in it. It asks outside, so it is called without mu.
func (c *Chat) begin(t *talk) {
	s := c.starts()
	c.mu.Lock()
	defer c.mu.Unlock()
	if s.engine != c.start.engine || s.model != c.start.model || s.effort != c.start.effort {
		c.lastPick = Voice{}
	}
	c.start = s
	if len(t.turns) > 0 || t.picked {
		return
	}
	if c.needs.Start != nil {
		t.engine, t.model, t.effort = s.engine, s.model, s.effort
		t.chosen, t.leveled = s.model != "", s.effort != ""
	}
	if last := c.lastPick; last.Engine != "" {
		if _, ok := c.offered(last.Engine, last.Model); ok {
			t.engine, t.model, t.chosen = last.Engine, last.Model, true
		}
	}
}

// modeOf is the permission mode a message of t goes out with, when e answers.
// Until e has worked here or the user picks, it is the one that conversations
// start with; empty leaves it to the engine. It needs mu.
func (c *Chat) modeOf(t *talk, e Engine) string {
	if m, known := t.modes[e.ID]; known {
		return m.id
	}
	if m := t.modes[""]; t.early() && m.id != "" {
		return m.id
	}
	return c.startsIn(e)
}

// startsIn is the permission mode that Settings give new work of e; empty when nothing
// was chosen there. It needs mu.
func (c *Chat) startsIn(e Engine) string {
	id := c.start.modes[e.ID]
	if id == "" || e.Modes == nil || e.offers(id) {
		return id
	}
	// The saved one is gone. The start mode goes by its name, because an empty one
	// would ask for the saved one again.
	return e.startMode()
}

// early reports whether what was sent in t went out before the engines were known. What
// was told of its engine then stands under an empty name. It needs mu.
func (t *talk) early() bool { return t.engine == "" && len(t.turns) > 0 }

// named puts it under id, the engine that t had until now, before t gets an engine by
// name. It needs mu.
func (c *Chat) named(t *talk, id string) {
	if !t.early() || id == "" {
		return
	}
	if r := t.running(); r != nil && r.engine == "" {
		r.engine = id
	}
	if m := t.modes[""]; m.id != "" && t.modes[id].id == "" {
		t.setMode(id, m)
	}
	delete(t.modes, "")
	if _, told := c.commands[id]; !told && c.commands[""] != nil {
		c.commands[id] = c.commands[""]
	}
	delete(c.commands, "")
}

func (e Engine) offers(mode string) bool {
	return slices.ContainsFunc(e.Modes, func(m Mode) bool { return m.ID == mode })
}

// startMode is the mode the engine starts in, when it says so.
func (e Engine) startMode() string {
	for _, m := range e.Modes {
		if m.Start {
			return m.ID
		}
	}
	return ""
}

func (t *talk) setMode(engine string, m mode) {
	if t.modes == nil {
		t.modes = map[string]mode{}
	}
	t.modes[engine] = m
}

// heard takes the mode an engine worked in. What the user picked for the next
// message stays.
func (t *talk) heard(engine, id string) {
	if !t.modes[engine].next {
		t.setMode(engine, mode{id: id})
	}
}

// settled is what a message of t goes out with. It needs mu.
func (c *Chat) settled(t *talk) (engine, model, effort string) {
	return settle(c.engineOf(t), t.model, t.effort)
}

func settle(e Engine, model, effort string) (string, string, string) {
	m := modelOf(e, model)
	if effort != "" && !e.levels(m) {
		return e.ID, m.ID, effort
	}
	return e.ID, m.ID, effortOf(m, effort)
}

// levels reports whether it is known which efforts m has. An engine can tell the names of
// its models before that.
func (e Engine) levels(m Model) bool {
	return len(m.Efforts) > 0 || e.Models != nil && e.Coming == ""
}

// The engine, the model and the effort a message of t goes out with. Until the
// user picks, the first engine leads, and it uses its own defaults.

func (c *Chat) engineOf(t *talk) Engine {
	for _, e := range c.engines {
		if e.ID == t.engine {
			return e
		}
	}
	if t.engine != "" {
		return Engine{ID: t.engine}
	}
	if len(c.engines) > 0 {
		return c.engines[0]
	}
	return Engine{}
}

func modelOf(e Engine, id string) Model {
	if id == "" {
		id = e.Model
	}
	for _, m := range e.Models {
		if m.ID == id {
			return m
		}
	}
	return Model{ID: id}
}

func effortOf(m Model, id string) string {
	for _, e := range m.Efforts {
		if e.ID == id {
			return id
		}
	}
	return m.Effort
}

// running is the last turn while a reply of it runs.
func (t *talk) running() *turn {
	if last := t.last(); last != nil && (last.goes() || last.second != nil && last.second.goes()) {
		return last
	}
	return nil
}

func (r *turn) goes() bool { return r.state == "running" || r.state == "streaming" }

// over reports whether everyone who was to answer in t has ended. It needs mu.
func (r *turn) over(t *talk) bool {
	return !r.goes() && (r.second != nil || t.second == nil) && (r.second == nil || !r.second.goes())
}

// send lets a message go, or wait when the engine cannot take it now. why says
// why neither happened.
func (c *Chat) send(t *talk, text string, attached []File) (why string, waits bool) {
	return c.sendWith(t, text, goods{files: attached})
}

// sendWith is send for a message that may have its place on the map already.
func (c *Chat) sendWith(t *talk, text string, with goods) (why string, waits bool) {
	if strings.TrimSpace(text) == "" && len(with.files) == 0 {
		return "Write a message first.", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return "Marshal is closing.", false
	}
	if t != c.open {
		return "Another conversation is open now.", false
	}
	chosen := t.second != nil && with.who == ""
	if chosen {
		with.who, with.discuss = cmp.Or(t.who, Both), t.discuss
		if t.discuss {
			with.who = Both
		}
	}
	if t.second != nil && with.who != OnlyLead {
		if why := c.unfit(t.second.engine); why != "" {
			return why + " Remove the second model or choose another one, then send your message.", false
		}
	}
	if c.open.pointed != nil && with.about == "" && !with.passed {
		with.about, with.name, c.open.pointed = c.open.pointed.text, c.open.pointed.name, nil
	}
	if c.busy(t) || len(t.shared) > 0 {
		if why, waits = c.share(t, text, with); why == "" && chosen && with.discuss {
			t.discuss = false
		}
		return why, waits
	}
	if chosen {
		t.discuss = false
	}
	c.leave(t, text, with)
	c.changed()
	return "", false
}

// leave gives a message to the engine. It needs mu.
func (c *Chat) leave(t *talk, text string, with goods) {
	// From its first message on a conversation keeps what it was sent with, also
	// when the leading engine or a default changes later.
	c.named(t, c.engineOf(t).ID)
	t.engine, t.model, t.effort = c.settled(t)
	message := c.outgoing(t)
	message.Text, message.About, message.AboutName, message.Files = text, with.about, with.name, with.files
	t.setMode(t.engine, mode{id: message.Mode})
	c.addTwo(t, &message, with)
	c.startMessage(t, message, with)
}

func (c *Chat) startMessage(t *talk, message Message, with goods) {
	text := message.Text
	ctx, cancel := context.WithCancel(c.ctx)
	now := time.Now()
	r := &turn{id: c.number("turn"), prompt: text, engine: t.engine, model: t.model, real: realModel(c.engineOf(t), t.model),
		state: "running", started: now, cancel: cancel, blocks: attachedNote(with.files), with: with, original: &message}
	c.askSecond(t, r, message)
	t.turns = append(t.turns, r)
	if t == c.open {
		c.readied = c.chosenIn(t)
	}
	if with.beside != nil {
		with.beside.turn = r
	}
	if with.about != "" {
		c.about = last(append(c.about, &aboutSent{talk: t, turn: r, text: text, name: with.shownName(), sent: now}))
	}
	t.cutOff = ""
	c.replying[t] = true
	c.running.Add(1)
	events := func() <-chan Event { return c.needs.Send(ctx, message) }
	go c.follow(ctx, t, r, events)
}

// attachedNote names the files that went with a message.
func attachedNote(attached []File) []*block {
	if len(attached) == 0 {
		return nil
	}
	names := make([]string, len(attached))
	for i, f := range attached {
		names[i] = f.Name
	}
	return []*block{{id: "files", kind: "note", state: "complete", text: "Sent with it: " + strings.Join(names, ", ")}}
}

// follow reads a reply to its end, whatever page is open meanwhile.
func (c *Chat) follow(ctx context.Context, t *talk, r *turn, events func() <-chan Event) {
	defer c.running.Done()
	defer r.cancel()
	settled, kept := false, false
	for event := range events() {
		c.mu.Lock()
		if event.Conversation != "" {
			t.kept = event.Conversation
		}
		if event.Turn != "" && r.kept == "" {
			r.kept = event.Turn
		}
		if event.Second || r.absent {
			c.takeSecond(t, r, event)
		} else {
			c.take(t, r, event)
		}
		if !settled && r.over(t) {
			settled = true
			c.nudge()
		}
		late, engine := t.unkept && t.kept != "" && !kept, cmp.Or(r.engine, c.engineOf(t).ID)
		if (event.Second || r.absent) && r.second != nil {
			engine = r.second.engine
		}
		kept = kept || late // until changeTwo has begun, unkept holds off what was kept before
		c.mu.Unlock()
		// The page gets the event first. Nothing that is asked outside because of it may
		// hold the next one.
		c.changed()
		if c.metLimit != nil && event.atLimit() {
			c.metLimit(engine)
		}
		if late {
			c.running.Add(1)
			go func() {
				defer c.running.Done()
				c.changeTwo(t, func() string { return "" })
			}()
		}
	}
	c.mu.Lock()
	if r.finished.IsZero() && !r.absent {
		c.endEarly(ctx, t, r)
	}
	if r.second != nil && r.second.finished.IsZero() {
		c.endEarly(ctx, &talk{}, r.second)
	}
	delete(c.replying, t)
	c.keepEnd(t, r)
	// Wait for the old sender to close before starting another turn.
	if r.resend && r.original != nil && (r.absent || r.state != "complete") &&
		(r.second == nil || r.second.state != "complete") && c.ctx.Err() == nil {
		message := *r.original
		message.Conversation = t.kept
		c.startMessage(t, message, r.with)
	}
	r.original = nil
	c.nudge()
	id, forgot := t.kept, r.forgot
	c.mu.Unlock()
	c.askProject()
	c.changed()
	if forgot && c.ctx.Err() == nil {
		c.RefreshRemarks(id)
	}
	if c.ended != nil {
		c.ended()
	}
}

// endEarly ends a reply whose stream was over before it told an end. It needs mu.
func (c *Chat) endEarly(ctx context.Context, t *talk, r *turn) {
	if r.stopping || ctx.Err() != nil {
		c.finish(t, r, "interrupted")
		return
	}
	r.failure = "The reply ended before it was done."
	c.finish(t, r, "failed")
}

func (t *talk) question(id string) *question {
	for _, q := range t.questions {
		if q.ID == id {
			return q
		}
	}
	return nil
}

func (t *talk) promote() {
	t.asked = nil
	for _, q := range t.questions {
		if !q.Withdrawn && q.Answer == "" {
			t.asked = q
			return
		}
	}
}

func (c *Chat) resolve(t *talk, r *turn, q *question, answer string) {
	if q.Answer != "" || q.Withdrawn {
		return
	}
	visible := t.asked == q
	if r != nil && visible {
		r.waitedFor(q)
	}
	q.Answer = answer
	for _, choice := range q.Choices {
		if choice.ID == answer {
			c.noteAnswer(q, choice)
		}
	}
	t.promote()
	if visible && t.asked != nil {
		t.asked.counted = time.Now()
	}
}

// take adds one event to the turn. It needs mu.
func (c *Chat) take(t *talk, r *turn, event Event) {
	if !r.finished.IsZero() {
		return
	}
	no := r.refused
	if event.Text != "" && event.Kind != TriesAgain || event.Kind == ActivityStep || event.Kind == Asked {
		// What fails right after a No is what was refused.
		if event.Kind != Failed && event.Kind != FailedWithButton && !(event.Kind == ActivityStep && event.Activity.State == ActivityFailed) {
			r.refused = false
		}
	}
	r.think(event, c.number("part"))
	if r.signs(event) {
		r.heard, r.sign, r.silentSince, r.processAlive = true, time.Now(), time.Time{}, nil
	}
	switch event.Kind {
	case TextPiece:
		if event.Text == "" {
			return
		}
		r.dropProgress()
		r.state = "streaming"
		if n := len(r.blocks); n > 0 && r.blocks[n-1].kind == "text" && !r.blocks[n-1].closed {
			r.blocks[n-1].text += event.Text
			return
		}
		r.blocks = append(r.blocks, &block{id: c.number("part"), kind: "text", state: "streaming", text: event.Text})
	case Thinking:
		// The engine is at work, so what had to be done first is done.
		if event.On || event.Text != "" {
			r.dropProgress()
		}
	case Progress:
		if event.SilentFor > 0 {
			r.silentSince = time.Now().Add(-event.SilentFor)
			r.processAlive = event.ProcessAlive
		}
		if event.Text == "" {
			return
		}
		r.dropProgress()
		r.blocks = append(r.blocks, &block{id: "progress", kind: "progress", state: "running", text: event.Text})
	case TriesAgain:
		r.dropProgress()
		r.blocks = append(r.blocks, &block{id: "progress", kind: "retry", state: "running", text: event.Text})
	case WrittenAnew:
		r.takeBack(event.Text)
	case CommandQuiet:
		r.isQuiet(event.Quiet)
	case StepsTold:
		r.dropProgress()
		r.steps = event.Steps
	case ActivityStep:
		r.dropProgress()
		r.settleText()
		if b := r.step(event.Activity, c.number("part"), time.Now()); b != nil {
			c.noteStep(r, b)
			if no && b.state == "failed" {
				b.state = "declined"
			}
		}
	case Asked:
		event.Question = planYes(event.Question)
		r.dropProgress()
		r.settleText()
		q := t.question(event.Question.ID)
		if event.Question.Answer != "" {
			if q != nil {
				c.resolve(t, r, q, event.Question.Answer)
			}
			r.settle(event.Question, c.number("part"))
		} else if q == nil {
			q = &question{Question: event.Question, card: c.number("ask"), since: event.Question.At}
			if q.since.IsZero() {
				q.since = time.Now()
			}
			t.questions = append(t.questions, q)
			t.promote()
			c.noteAsked(q)
		}
	case Answered:
		q := t.question(event.Question.ID)
		if q == nil || q.Withdrawn {
			return
		}
		if event.Question.Withdrawn {
			visible := t.asked == q
			if visible {
				r.waitedFor(q)
			}
			q.Withdrawn = true
			c.noteEnded(q)
			t.promote()
			if visible && t.asked != nil {
				t.asked.counted = time.Now()
			}
		} else if event.Question.Answer == "" {
			q.Answer = ""
			t.promote()
			r.unanswered()
			c.noteAnswer(q, Choice{})
			r.blocks = slices.DeleteFunc(r.blocks, func(b *block) bool { return b.kind == "note" && b.asked == q.ID })
		} else {
			c.resolve(t, r, q, event.Question.Answer)
			r.settle(q.Question, c.number("part"))
		}
	case Note:
		if event.Text != "" {
			r.settleText()
			r.blocks = append(r.blocks, &block{id: c.number("part"), kind: "note", state: "complete", text: event.Text})
		}
	case Exchanged:
		r.exchanged(event.Exchange, c.number)
		r.facts.Model = cmp.Or(event.Facts.Model, r.facts.Model)
	case Added:
		if event.Added != nil {
			r.original = nil
			r.addWords(*event.Added, c.number("part"))
		}
	case Finished:
		event.Facts.Model = cmp.Or(event.Facts.Model, r.facts.Model)
		r.facts = event.Facts
		if !event.Facts.Sent.IsZero() {
			r.started = event.Facts.Sent
		}
		t.fill(event.Facts)
		state := "complete"
		if event.Stopped {
			state = "interrupted"
		}
		c.finish(t, r, state)
		r.idle = event.Unchanged
		if event.Stopped && event.EndedByMarshal {
			r.cut, r.untimed = endedByMarshal, true
		}
	case ModeChanged:
		if event.Mode != "" {
			t.heard(r.engine, event.Mode)
		}
	case CommandsTold:
		c.commands[r.engine] = event.Commands
	case ContextFigure:
		t.fill(event.Facts)
	case Failed, FailedWithButton:
		r.failure = event.Text
		if f := event.Facts; f.TokensIn+f.TokensOut > 0 || f.Duration > 0 {
			r.facts = f
		}
		if event.Kind == FailedWithButton && event.Button.opens() {
			r.button = event.Button
		}
		r.signIn, r.missing, r.limited, r.held = event.SignIn, event.Missing, event.atLimit(), event.Held
		// A No is an answer, not a failure of the message.
		state := "failed"
		if r.refused {
			state = "interrupted"
		}
		c.finish(t, r, state)
	}
}

// takeBack takes the end of what the engine has said away, because it writes it anew.
func (r *turn) takeBack(text string) {
	for n := len(r.blocks) - 1; n >= 0; n-- {
		switch b := r.blocks[n]; b.kind {
		case "text":
			if b.text = strings.TrimSuffix(b.text, text); b.text == "" {
				r.blocks = slices.Delete(r.blocks, n, n+1)
			}
			return
		case "thought", "progress", "retry":
		default:
			return
		}
	}
}

// addWords writes down what the user added to the reply.
func (r *turn) addWords(a AddedWords, id string) {
	text := strings.TrimSpace(a.Text + with(a.Files))
	if text == "" {
		return
	}
	r.settleText()
	r.blocks = append(r.blocks, &block{id: id, kind: "added", state: "complete", text: text, started: time.Now()})
}

// settle writes the answer of a question down, unless it stands there already
// because it was given in this window.
func (r *turn) settle(q Question, id string) {
	for _, choice := range q.Choices {
		if choice.ID != q.Answer {
			continue
		}
		text := answered(q, choice)
		for _, b := range r.blocks {
			if b.kind == "note" && b.asked == q.ID && strings.HasPrefix(b.text, text) {
				return
			}
		}
		r.answeredWith(choice)
		r.blocks = append(r.blocks, &block{id: id, kind: "note", state: "complete", text: text, asked: q.ID, command: commandOf(q.Text)})
	}
}

// answeredWith keeps whether the user refused something, and which steps were under
// way then: one of them that does not get done has not failed, whatever the user
// says to a later question.
func (r *turn) answeredWith(choice Choice) {
	r.refused = choice.No
	for _, b := range r.blocks {
		if choice.No && b.kind == "tool_use" && b.state == "running" {
			b.refused = true
		}
	}
}

// unanswered takes that back: the answer did not arrive.
func (r *turn) unanswered() {
	r.refused = false
	for _, b := range r.blocks {
		b.refused = false
	}
}

// fill keeps how full the conversation is, when the engine tells it.
func (t *talk) fill(facts Facts) {
	if facts.ContextSize > 0 {
		t.used, t.size = facts.ContextUsed, facts.ContextSize
	}
}

// opens reports whether the page may offer the button.
func (b Button) opens() bool {
	at, err := url.Parse(b.Address)
	return err == nil && (at.Scheme == "https" || at.Scheme == "http") && at.Host != "" && strings.TrimSpace(b.Title) != ""
}

// dropProgress takes the line away that is no longer true.
func (r *turn) dropProgress() {
	r.blocks = slices.DeleteFunc(r.blocks, func(b *block) bool { return b.kind == "progress" || b.kind == "retry" })
}

func (r *turn) settleText() {
	for _, b := range r.blocks {
		if b.kind == "text" {
			b.state = "complete"
		}
	}
}

// step returns the block when it is a new one.
func (r *turn) step(a Activity, id string, now time.Time) (fresh *block) {
	key := a.ID
	if key == "" {
		key = a.Title
	}
	var at *block
	for _, b := range r.blocks {
		if b.kind == "tool_use" && b.tool == key && (a.ID != "" || b.state == "running") {
			at = b
		}
	}
	if at == nil {
		at = &block{id: id, kind: "tool_use", tool: key, state: "running", started: now}
		r.blocks = append(r.blocks, at)
		fresh = at
	}
	at.quiet = 0
	if a.Title != "" {
		at.text = a.Title
	}
	if a.Output != "" {
		at.output, at.cut = lastOf(a.Output)
		at.cut = at.cut || a.Cut
	}
	at.changes(a)
	switch a.State {
	case ActivityDone:
		at.state = "complete"
	case ActivityFailed:
		at.state = "failed"
		if at.refused || a.Declined {
			at.state = "declined"
		}
	default:
		return fresh
	}
	if at.took = a.Took; at.took <= 0 && !at.started.IsZero() {
		at.took = now.Sub(at.started) - at.waited
	}
	return fresh
}

// changes keeps what a step changed. Whoever tells it as output too says it once.
func (b *block) changes(a Activity) {
	if strings.TrimSpace(a.Change) == "" {
		return
	}
	b.change = a.Change
	if strings.TrimSpace(a.Output) == strings.TrimSpace(a.Change) {
		b.output, b.cut = "", false
	}
}

// waitedFor takes the time that a question waited for the user out of the steps that
// were under way meanwhile.
func (r *turn) waitedFor(q *question) {
	now := time.Now()
	for _, b := range r.blocks {
		if b.kind == "tool_use" && b.state == "running" && !b.started.IsZero() {
			b.waited += now.Sub(latest(q.since, q.counted, b.started))
		}
	}
	q.counted = now
}

func latest(first time.Time, others ...time.Time) time.Time {
	for _, at := range others {
		if at.After(first) {
			first = at
		}
	}
	return first
}

const endedByMarshal = "Marshal was closed before the reply was done"

// finish needs mu.
func (c *Chat) finish(t *talk, r *turn, state string) {
	r.stopThinking()
	r.dropProgress()
	r.settleText()
	r.endExchange(c.number)
	for _, b := range r.blocks {
		if b.state == "running" {
			b.state = "interrupted"
			if b.refused {
				b.state = "declined"
			}
		}
	}
	r.state = state
	if state == "interrupted" {
		r.cut = "Stopped by you"
		if r.refused && !r.stopping {
			r.cut = "Ended after your No"
		}
	}
	for _, q := range t.questions {
		c.noteEnded(q)
	}
	t.questions = nil
	r.finished = time.Now()
	if r.facts.Duration > 0 {
		r.finished = r.started.Add(r.facts.Duration)
	}
	t.asked = nil
}

// answer passes a pressed choice on. The returned text says why it did not.
func (c *Chat) answer(card, value, words string) string {
	c.mu.Lock()
	t := c.open
	asked := t.asked
	at, err := strconv.Atoi(strings.TrimPrefix(value, "ask:"))
	if asked == nil || asked.card != card || err != nil || at < 0 || at >= len(asked.Choices) {
		c.mu.Unlock()
		return "This question is no longer open."
	}
	choice := asked.Choices[at]
	kept := t.kept
	words = strings.TrimSpace(words)
	if words != "" && c.needs.AnswerWith == nil {
		c.mu.Unlock()
		return "This is not offered here."
	}
	said := answered(asked.Question, choice)
	if words != "" {
		said += ": " + words
	}
	r := t.running()
	// The reply can go on before Answer returns, and the answer stands before
	// what follows it.
	note := &block{id: c.number("part"), kind: "note", state: "complete", text: said, asked: asked.ID, command: commandOf(asked.Text)}
	if r != nil {
		r.blocks = append(r.blocks, note)
		r.waitedFor(asked)
		r.answeredWith(choice)
	}
	c.mu.Unlock()
	if words != "" {
		err = c.needs.AnswerWith(kept, asked.ID, choice.ID, words)
	} else {
		err = c.needs.Answer(kept, asked.ID, choice.ID)
	}
	if err != nil {
		c.mu.Lock()
		if r != nil {
			r.blocks = slices.DeleteFunc(r.blocks, func(b *block) bool { return b == note })
			r.unanswered()
		}
		c.mu.Unlock()
		c.changed()
		return err.Error()
	}
	c.mu.Lock()
	if t.asked == asked {
		c.resolve(t, r, asked, choice.ID)
	}
	c.mu.Unlock()
	c.changed()
	return ""
}

func answered(q Question, choice Choice) string { return oneLine(q.Text) + " · " + choice.Label }

// lead is what an engine asks for in one line. What it wants to run or change
// stands under that line, and the page shows it with the open question only.
func lead(text string) string {
	first, _, under := strings.Cut(text, "\n")
	if words, known := wish(first); known {
		return words
	}
	if under && strings.Contains(first, " wants to ") && strings.HasSuffix(first, ":") {
		return strings.TrimSuffix(first, ":")
	}
	return text
}

// commandOf is the first line of the command that a question is about, or "".
func commandOf(text string) string {
	first, under, _ := strings.Cut(text, "\n")
	if !strings.HasSuffix(first, " wants to run this command:") {
		return ""
	}
	command, _, more := strings.Cut(under, "\n")
	if more {
		command += " …"
	}
	return command
}

// oneLine is a question on one line, as it stands beside its answer.
func oneLine(text string) string {
	if command := commandOf(text); command != "" {
		return lead(text) + ": " + command
	}
	return lead(text)
}

// stop ends the running reply of t.
func (c *Chat) stop(t *talk, id string) string {
	c.mu.Lock()
	r, kept := t.running(), t.kept
	if r == nil || id != "" && r.id != id {
		c.mu.Unlock()
		return "The reply has already ended."
	}
	turnID := r.kept
	if kept != "" && c.needs.StopTurn != nil && turnID == "" {
		c.mu.Unlock()
		return "The reply has only just begun. Press again in a moment."
	}
	r.stopping = r.goes()
	if r.second != nil {
		r.second.stopping = r.second.goes()
	}
	c.mu.Unlock()
	c.changed()
	if kept == "" {
		r.cancel()
	} else if c.needs.StopTurn != nil {
		if err := c.needs.StopTurn(kept, turnID); err != nil {
			c.mu.Lock()
			r.stopping = false
			if r.second != nil {
				r.second.stopping = false
			}
			c.mu.Unlock()
			c.changed()
			return err.Error()
		}
	} else {
		c.needs.Stop(kept)
	}
	return ""
}

// resume opens a kept conversation. One whose reply is on its way is still here.
func (c *Chat) resume(id string) string {
	c.mu.Lock()
	for t := range c.replying {
		if t.kept == id || t.page == id {
			c.open = t
			c.mu.Unlock()
			c.changed()
			return ""
		}
	}
	c.mu.Unlock()
	t, err := c.read(id)
	if err != nil {
		return err.Error()
	}
	if last := t.last(); last != nil && last.live && c.needs.Follow != nil {
		ctx, cancel := context.WithCancel(c.ctx)
		events, runs := c.needs.Follow(ctx, id)
		if runs {
			c.mu.Lock()
			c.join(ctx, cancel, t, last, events)
			c.open = t
			c.mu.Unlock()
			c.changed()
			return ""
		}
		cancel()
		// It ended a moment ago, and is kept now.
		if t, err = c.read(id); err != nil {
			return err.Error()
		}
	}
	c.mu.Lock()
	c.open = t
	c.mu.Unlock()
	c.changed()
	return ""
}

// read makes the page's own form of a kept conversation.
func (c *Chat) read(id string) (*talk, error) {
	kept, err := c.needs.Open(id)
	if err != nil {
		return nil, err
	}
	var next GoesOn
	if c.needs.GoesOn != nil {
		next, _ = c.needs.GoesOn(id)
	}
	two := c.askTwo(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &talk{page: c.number("chat"), kept: id}
	defer func() { c.adopt(t, two) }()
	for _, k := range kept {
		r := c.keptTurn(k)
		c.nameAbout(t, r)
		t.turns = append(t.turns, r)
		t.engine, t.model, t.effort = k.Engine, k.Model, k.Effort
		t.chosen, t.leveled = k.Model != "", k.Effort != ""
		if !r.absent {
			t.heard(k.Engine, k.Mode)
			t.fill(k.Facts)
		}
		c.secondOfTurn(t, k)
		t.cutOff = ""
		if k.undecided() && c.needs.SendAgain != nil && c.needs.Leave != nil {
			t.cutOff, t.onlySecond = k.ID, k.cutsSecond()
		}
	}
	t.goOn(next)
	return t, nil
}

func (t *talk) last() *turn {
	if len(t.turns) == 0 {
		return nil
	}
	return t.turns[len(t.turns)-1]
}

// join shows a reply that another window started. The stream tells it from its
// beginning, so what was kept of it makes room. It needs mu.
func (c *Chat) join(ctx context.Context, cancel context.CancelFunc, t *talk, r *turn, events <-chan Event) {
	r.live, r.cancel = false, cancel
	at := slices.Index(t.queued, strings.TrimSpace(r.prompt))
	r.followed = at < 0
	if at >= 0 {
		t.queued = slices.Delete(t.queued, at, at+1)
	}
	if !r.absent {
		r.anew()
	}
	if r.second != nil {
		r.second.anew()
	}
	t.cutOff = ""
	c.replying[t] = true
	c.running.Add(1)
	go c.follow(ctx, t, r, func() <-chan Event { return events })
}

// anew takes away what a reply had told.
func (r *turn) anew() {
	r.state, r.cut, r.finished, r.steps, r.thinking, r.heard = "running", "", time.Time{}, nil, false, false
	r.failure, r.button, r.signIn, r.missing, r.held, r.facts, r.untimed, r.handed = "", Button{}, nil, false, false, Facts{}, false, time.Time{}
	r.blocks = slices.DeleteFunc(r.blocks, func(b *block) bool { return b.id != "files" })
}

// refuse marks the step that the question at the end of a kept reply was about.
// It is false when no such step stands before the question.
func (r *turn) refuse() bool {
	for _, b := range slices.Backward(r.blocks) {
		if b.question || b.kind == "text" {
			return false
		}
		if b.kind == "tool_use" && (b.state == "failed" || b.state == "interrupted") {
			b.state = "declined"
			return true
		}
	}
	return false
}

func (c *Chat) keptTurn(k Turn) *turn {
	r := &turn{after: slices.Clone(k.After), withheld: k.Withheld, idle: k.Unchanged, id: c.number("turn"), kept: k.ID, old: k.ID == "", prompt: k.Text, engine: k.Engine, model: k.Model, state: "complete",
		failure: k.Failure, signIn: k.SignIn, missing: k.Missing, limited: k.Limited, held: k.Held, steps: k.Steps, started: k.Facts.Sent, facts: k.Facts, blocks: attachedNote(k.Files), with: goods{name: k.About}}
	if !k.Facts.Sent.IsZero() {
		r.finished, r.untimed = k.Facts.Sent.Add(k.Facts.Duration), k.Facts.Duration <= 0
	}
	switch k.State {
	case TurnStopped:
		r.state, r.cut = "interrupted", "Stopped by you"
		if k.cutsLead() || k.EndedByMarshal {
			// What it took is not known: it ended with Marshal.
			r.cut, r.untimed = endedByMarshal, true
		}
	case TurnRunning:
		r.state, r.cut, r.live, r.finished = "interrupted", "Cut off before its end", true, time.Time{}
	case TurnFailed:
		r.state = "failed"
		if k.Button.opens() {
			r.button = k.Button
		}
	}
	no := false // the user said No, and nothing has followed yet
	for _, p := range k.Reply {
		if p.Exchange != nil {
			r.exchanged(*p.Exchange, c.number)
			continue
		}
		b := &block{id: c.number("part"), state: "complete"}
		right := no
		no = false
		switch {
		case p.Activity != nil:
			b.kind, b.text = "tool_use", p.Activity.Title
			b.started, b.took = p.Activity.At, p.Activity.Took
			if p.Activity.Output != "" {
				b.output, b.cut = lastOf(p.Activity.Output)
				b.cut = b.cut || p.Activity.Cut
			}
			b.changes(*p.Activity)
			if p.Activity.State == ActivityFailed {
				b.state = "failed"
				if right || p.Activity.Declined {
					b.state = "declined"
				}
			} else if p.Activity.State == ActivityStarted {
				b.state = "interrupted"
			}
		case p.Thought != "":
			b.kind, b.text = "thought", lastThoughts(p.Thought)
		case p.Note != "":
			b.kind, b.text = "note", p.Note
		case p.Added != nil:
			b.kind, b.text = "added", strings.TrimSpace(p.Added.Text+with(p.Added.Files))
		case p.Question != nil:
			b.kind, b.text, b.command, b.question = "note", oneLine(p.Question.Text), commandOf(p.Question.Text), true
			for _, choice := range planYes(*p.Question).Choices {
				if choice.ID == p.Question.Answer {
					b.text = answered(*p.Question, choice)
					if p.Question.Words != "" {
						b.text += ": " + p.Question.Words
					}
					no = choice.No && !r.refuse()
				}
			}
		default:
			b.kind, b.text = "text", p.Text
		}
		r.blocks = append(r.blocks, b)
	}
	r.endExchange(c.number)
	c.keptSecond(r, k)
	return r
}
