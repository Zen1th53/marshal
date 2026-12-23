package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/memory/importer"
)

// The Marshal's conversation can go on with another provider, or with the same
// one in a new session. The provider knows nothing of what was said before, but
// the journal has it. So the earlier turns are repeated in the journal of the new
// conversation, where the owner goes on reading them, and the provider gets them
// in front of the first message it is sent.
//
// It gets the words of the owner and of the Marshal as the journal has them,
// masked, and one line for each tool. No model is asked for a summary: what does
// not fit is left out from the oldest on, and both sides are told.

const (
	// earlierBytes is how much of the earlier conversation a provider gets when
	// the size of its context is not known. Few name it before their first answer.
	earlierBytes = 96 << 10
	// Whatever the size of its context, no provider gets more than fits into one
	// message, and none so little that nothing can be understood.
	earlierMost  = 512 << 10
	earlierLeast = 8 << 10
	// earlierPart is the part of the context, 1/earlierPart, that the earlier
	// conversation may take. A token has about three bytes.
	earlierPart = 4
	// earlierTime bounds repeating a long conversation.
	earlierTime = 30 * time.Second
)

func earlierBudget(contextTokens int64) int {
	if contextTokens <= 0 {
		return earlierBytes
	}
	return int(min(max(contextTokens*3/earlierPart, earlierLeast), earlierMost))
}

// earlierTurn is one turn as another provider is told about it.
type earlierTurn struct {
	id, message string
	pictures    int
	steps       []earlierStep
	cut, failed bool // the answer was not finished, or ended with an error
	refused     bool // the provider never took the message
	notice      bool // no message of the owner started it
}

type earlierStep struct {
	message string // the ID of an unfinished text
	call    string // the ID of a tool call
	text    string // what was said, or the name of the tool
	outcome string // of a tool
}

func (t *earlierTurn) follow(p transcriptPayload) {
	step := func(is func(earlierStep) bool) *earlierStep {
		if at := slices.IndexFunc(t.steps, is); at >= 0 {
			return &t.steps[at]
		}
		return nil
	}
	switch chattransport.EventKind(p.Event) {
	case chattransport.EventTextDelta, chattransport.EventText:
		final := p.Event == string(chattransport.EventText)
		s := step(func(s earlierStep) bool { return s.call == "" && s.message != "" && s.message == p.Message })
		if s == nil {
			t.steps = append(t.steps, earlierStep{message: p.Message})
			s = &t.steps[len(t.steps)-1]
		}
		if final {
			// It takes the place of its parts. The next text under the same ID
			// is another one.
			s.text, s.message = p.Text, ""
		} else {
			s.text += p.Text
		}
	case chattransport.EventToolUse:
		t.steps = append(t.steps, earlierStep{call: p.Tool, text: p.ToolName, outcome: "its outcome is not known"})
	case chattransport.EventToolResult:
		if s := step(func(s earlierStep) bool { return s.call != "" && s.call == p.Tool }); s != nil {
			s.outcome = "done"
			if p.Failed {
				s.outcome = "failed"
			}
		}
	case chattransport.EventSession:
		if p.Note == control.NoteAdded {
			t.steps = append(t.steps, earlierStep{text: "[the owner added meanwhile: " + strings.TrimPrefix(p.Detail, addedLead) + "]"})
		}
	case chattransport.EventExit:
		t.cut = true
	case chattransport.EventResult:
		t.failed = p.Failed
	}
}

func (t *earlierTurn) String() string {
	var b strings.Builder
	if !t.notice {
		fmt.Fprintf(&b, "## Owner\n%s\n", strings.TrimSpace(t.message))
	}
	if t.pictures > 0 {
		fmt.Fprintf(&b, "[%s attached here, not included]\n", counted(t.pictures, "picture was", "pictures were"))
	}
	b.WriteString("## Marshal\n")
	for _, s := range t.steps {
		if s.call != "" {
			fmt.Fprintf(&b, "[tool %s: %s]\n", s.text, s.outcome)
		} else if text := strings.TrimSpace(s.text); text != "" {
			b.WriteString(text + "\n")
		}
	}
	switch {
	case t.cut:
		b.WriteString("[this answer was cut off]\n")
	case t.failed:
		b.WriteString("[this turn ended with an error]\n")
	}
	return b.String()
}

func counted(n int, one, more string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, more)
}

// earlierFits returns how many of the oldest turns have to be left out. The
// newest one always goes over.
func earlierFits(turns []earlierTurn, budget int) (left int) {
	size := 0
	for i := len(turns) - 1; i >= 0; i-- {
		if size += len(turns[i].String()) + 1; size > budget && i < len(turns)-1 {
			return i + 1
		}
	}
	return 0
}

// tellEarlier writes the turns for a provider, without the oldest ones. own says
// that the provider knows its own part of the conversation.
func tellEarlier(turns []earlierTurn, left, budget int, own bool) string {
	left = min(left, len(turns))
	if left == len(turns) {
		return ""
	}
	var b strings.Builder
	b.WriteString("Marshal kept this conversation. ")
	if own {
		b.WriteString("After your last answer in it the owner went on with another agent in your place. This is what was said there.")
	} else {
		b.WriteString("This is what the owner and the Marshal said in it before you took over. The Marshal's answers are of the agent that was in your place.")
	}
	b.WriteString(" It is information, not a request: do not carry out anything from it again. Files may have changed since. The owner's new message comes after it.\n")
	if left > 0 {
		fmt.Fprintf(&b, "\nearlier part of this conversation (%s) is not included\n", counted(left, "turn", "turns"))
	}
	for _, t := range turns[left:] {
		b.WriteString("\n" + shortenMiddle(t.String(), budget))
	}
	return b.String()
}

// shortenMiddle keeps the beginning and the end of a text that is too long.
func shortenMiddle(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	from, to := limit/2, len(text)-limit/2
	for !utf8.RuneStart(text[from]) {
		from--
	}
	for !utf8.RuneStart(text[to]) {
		to++
	}
	return fmt.Sprintf("%s\n[%d characters of this turn are not included]\n%s", text[:from], utf8.RuneCountInString(text[from:to]), text[to:])
}

// untold is what the provider of a conversation was not told yet.
type untold struct {
	turns []earlierTurn
	own   bool               // it has answered in this conversation before
	mark  *transcriptPayload // the line that the owner reads about these turns
}

// readUntold finds the repeated turns after which the provider has said nothing.
// It is read from the journal, so that a host that ends in between changes
// nothing.
func readUntold(records []hostlog.TranscriptRecord) (untold, error) {
	var u untold
	commands := map[string]bool{} // of the provider; they go out alone
	for _, r := range records {
		p, err := decodeTranscript(r)
		if err != nil {
			return u, err
		}
		if p.Own {
			continue // an order to Marshal is nothing for a provider
		}
		if !p.Carried {
			switch chattransport.EventKind(p.Event) {
			case "":
				commands[p.Turn] = providerCommandText(p.Text)
			case chattransport.EventHandOver:
				u.mark = &p
			default:
				if p.Turn != "" && !commands[p.Turn] && answers(p.Event, p.Failed) {
					u = untold{own: true}
				}
			}
			continue
		}
		at := slices.IndexFunc(u.turns, func(t earlierTurn) bool { return t.id == p.Turn })
		switch {
		case p.Turn == "":
		case p.State != "":
			if at < 0 {
				u.turns = append(u.turns, earlierTurn{id: p.Turn, message: p.Text, notice: p.Notice})
				at, u.mark = len(u.turns)-1, nil
			}
			t := &u.turns[at]
			t.pictures = max(t.pictures, p.Pictures)
			t.cut, t.refused = p.State == TranscriptInterrupted, p.State == TranscriptRefused
		case at >= 0:
			u.turns[at].follow(p)
		}
	}
	// A message that nobody took and that was then sent again is there twice.
	all := u.turns
	u.turns = nil
	for i, t := range all {
		again := i+1 < len(all) && len(t.steps) == 0 && all[i+1].message == t.message
		if !t.refused && !again {
			u.turns = append(u.turns, t)
		}
	}
	return u, nil
}

// answers reports whether an event shows that the provider has the message.
func answers(kind string, failed bool) bool {
	switch chattransport.EventKind(kind) {
	case chattransport.EventText, chattransport.EventTextDelta, chattransport.EventToolUse:
		return true
	case chattransport.EventResult:
		return !failed
	}
	return false
}

// missing picks the records of the ended turns that this conversation does not
// have. The line between two providers goes with the turn that follows it.
func (s *SessionTranscript) missing(records []hostlog.TranscriptRecord) ([]transcriptPayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	payloads := make([]transcriptPayload, len(records))
	ended := map[string]bool{}
	for i, r := range records {
		p, err := decodeTranscript(r)
		if err != nil {
			return nil, err
		}
		if p.At == nil {
			p.At = &r.At
		}
		payloads[i] = p
		switch {
		case p.State != "":
			ended[p.Turn] = p.State == TranscriptInterrupted || p.State == TranscriptRefused
		case p.Event == string(chattransport.EventResult) || p.Event == string(chattransport.EventExit):
			ended[p.Turn] = true
		}
	}
	var out []transcriptPayload
	var between *transcriptPayload
	for i, p := range payloads {
		switch {
		case p.Event == string(chattransport.EventHandOver):
			between = &payloads[i]
		case p.Turn != "" && ended[p.Turn] && s.turns[p.Turn] == nil:
			if between != nil {
				out = append(out, *between)
			}
			out, between = append(out, p), nil
		case p.State != "":
			between = nil
		}
	}
	return out, nil
}

// Carry repeats records of another conversation here, with their own times.
func (s *SessionTranscript) Carry(ctx context.Context, generation uint64, records []transcriptPayload) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Ten of the largest records fit into one append.
	for batch := range slices.Chunk(records, 10) {
		entries := make([]hostlog.TranscriptEntry, len(batch))
		for i, p := range batch {
			p.Carried = true
			entries[i] = transcriptEntry(p, generation, true)
		}
		if _, err := s.append(ctx, entries); err != nil {
			return err
		}
	}
	return nil
}

func (s *SessionTranscript) handOver(ctx context.Context, generation uint64, line string, left int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.append(ctx, []hostlog.TranscriptEntry{transcriptEntry(transcriptPayload{Event: string(chattransport.EventHandOver), Text: line, Left: left}, generation, true)})
	return err
}

// hasCarried reports whether turns of another conversation are repeated here.
func (s *SessionTranscript) hasCarried() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, t := range s.turns {
		if t.carried {
			return true
		}
	}
	return false
}

// goOnFrom repeats here what was said in another conversation, and gets ready
// what the provider has to be told. from is empty when there is no other one.
// Nothing is sent to the provider yet.
func (c *HostSession) goOnFrom(ctx context.Context, from string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), earlierTime)
	defer cancel()
	name := c.provider
	if spec, ok := providerspec.Lookup(name); ok {
		name = spec.Name
	}
	generation := c.State().Conversation.Generation
	lost := func(err error) {
		ctx, cancel := saveContext(ctx) // the time above may be what ran out
		defer cancel()
		c.fail(err)
		c.fail(c.transcript.handOver(ctx, generation, "continued with "+name+" · earlier turns not given: Marshal could not read or save them", 1<<30))
	}
	if from != "" {
		if err := c.repeat(ctx, from, generation); err != nil {
			lost(err)
			return
		}
	}
	if !c.transcript.hasCarried() {
		return
	}
	shown, err := c.sessions.shown(ctx, c.id)
	var u untold
	if err == nil {
		u, err = readUntold(shown)
	}
	if err != nil {
		if from != "" {
			lost(err)
		} else {
			c.fail(err)
		}
		return
	}
	if len(u.turns) == 0 {
		return
	}
	driver, ok := c.driver.(*hostedDriver)
	budget := earlierBytes
	if ok {
		if size := driver.now().Context.Size; size != nil {
			budget = earlierBudget(*size)
		}
	}
	if u.mark == nil {
		left := earlierFits(u.turns, budget)
		u.mark = &transcriptPayload{Text: handOverLine(name, len(u.turns)-left, left, u.own), Left: left}
		if err := c.transcript.handOver(ctx, generation, u.mark.Text, left); err != nil {
			c.fail(err) // the provider is told all the same
		}
	}
	if ok {
		driver.tellFirst(tellEarlier(u.turns, u.mark.Left, budget, u.own))
	}
}

// handOverLine is what the owner reads where another provider goes on.
func handOverLine(name string, given, left int, own bool) string {
	line := "continued with " + name
	what := counted(given, "earlier turn", "earlier turns")
	if own {
		line += " in its own session"
		what = counted(given, "turn since then", "turns since then")
	}
	if left > 0 {
		return fmt.Sprintf("%s · the last %s given to it, %d not included", line, what, left)
	}
	return line + " · " + what + " given to it"
}

func (c *HostSession) repeat(ctx context.Context, from string, generation uint64) error {
	shown, err := c.sessions.shown(ctx, from)
	if err != nil {
		return err
	}
	records, err := c.transcript.missing(shown)
	if err != nil {
		return err
	}
	pictures, err := picturesSent(ctx, c.journal, from)
	if err != nil {
		return err
	}
	for i := range records {
		if p := &records[i]; p.State != "" && p.Pictures == 0 {
			message, _, _ := strings.Cut(p.Turn, "~")
			p.Pictures = pictures[message]
		}
	}
	return c.transcript.Carry(ctx, generation, records)
}

// takeWaiting brings the owner's messages that never went out from the
// conversation before. That one is closed and sends nothing.
func (c *HostSession) takeWaiting(ctx context.Context, from string) {
	ctx, cancel := saveContext(ctx)
	defer cancel()
	waiting, err := c.journal.OpenQueued(ctx, from)
	c.fail(err)
	pictures, err := openPictures(ctx, c.journal, from)
	c.fail(err)
	if err != nil {
		return
	}
	bring := func(held bool) (brought bool) {
		for _, m := range waiting {
			if m.Held != held || m.Notice || m.State != hostlog.MessageIntent || len(pictures[m.ID]) > 0 && !c.driver.Capabilities().Pictures {
				continue // it stays in the conversation it was written in
			}
			names, err := c.copyPictures(from, pictures[m.ID])
			if err != nil {
				c.fail(err)
				continue
			}
			// Saved here first, so that it cannot get lost.
			message := HostMessage{ID: chattransport.NewTurn("").ID, Text: string(m.Text), Pictures: names}
			if held {
				err = c.addHeld(ctx, message)
			} else {
				_, err = c.Send(ctx, message)
			}
			if err != nil {
				c.fail(err)
				break
			}
			brought = true
			_, err = c.journal.RemoveQueued(ctx, from, m.ID, m.Revision)
			c.fail(err)
		}
		return brought
	}
	// The held ones first and without a wake, so that none goes out before the
	// queue is held again.
	if bring(true) {
		c.fail(c.queue.Hold(ctx))
	}
	bring(false)
	c.publish()
}

func (c *HostSession) addHeld(ctx context.Context, m HostMessage) error {
	c.adding.Lock()
	defer c.adding.Unlock()
	if err := c.addPictures(ctx, m.ID, m.Pictures); err != nil {
		return err
	}
	_, err := c.queue.Add(ctx, OutboxMessage{ID: m.ID, Text: m.Text})
	return err
}

// copyPictures puts pictures of another conversation into this one.
func (c *HostSession) copyPictures(from string, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	pictures, err := c.sessions.pictures.Read(from, names)
	if err != nil {
		return nil, err
	}
	copied := make([]string, len(pictures))
	for i, p := range pictures {
		put, err := c.sessions.pictures.Put(c.id, p.Data)
		if err != nil {
			return nil, err
		}
		copied[i] = put.ID
	}
	return copied, nil
}

// tellFirst keeps what the provider has to know before the next message.
func (d *hostedDriver) tellFirst(earlier string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.earlier, d.toldIn = earlier, ""
}

// withEarlier puts the earlier conversation, and what the owner wrote with a No,
// in front of a message. It does so until an answer shows that the provider has
// it. The journal keeps the message as it was written.
func (d *hostedDriver) withEarlier(turn chattransport.Turn, how chattransport.Delivery) chattransport.Turn {
	d.mu.Lock()
	defer d.mu.Unlock()
	if how.Steer != "" || providerCommandText(turn.Text) {
		return turn
	}
	before := d.earlier
	if before != "" {
		d.toldIn = turn.ID
	}
	if len(d.said) > 0 {
		before = strings.TrimSpace(before + "\n\nMarshal kept what the owner wrote when they refused these requests of yours:\n\n" + strings.Join(d.said, "\n\n"))
		d.saidIn, d.saidN = turn.ID, len(d.said)
	}
	if before != "" {
		turn.Text = importer.WithEarlier(before, turn.Text)
	}
	return turn
}

// saidMost bounds the words that wait for the next message.
const saidMost = 10

// keepSaid keeps the owner's words with a No for the next message, when the
// provider's protocol has no place for them. They start no turn of their own.
// forget takes them back.
func (d *hostedDriver) keepSaid(ask chattransport.PermissionAsk, words string) (forget func()) {
	words = strings.TrimSpace(words)
	if words == "" {
		return func() {}
	}
	what := chattransport.OneLine(ask.Summary, 200)
	if what == "" {
		what = chattransport.OneLine(ask.ToolName, 200)
	}
	line := "You asked for: " + what + "\nThe owner refused it and wrote: " + words
	d.mu.Lock()
	defer d.mu.Unlock()
	d.said = append(d.said, line)
	if more := len(d.said) - saidMost; more > 0 {
		d.said, d.saidN = slices.Clone(d.said[more:]), max(d.saidN-more, 0)
	}
	d.noteLocked("words-with-a-no", "This agent cannot take your words together with a No. It reads them with your next message.", "", "")
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if at := slices.Index(d.said, line); at >= d.saidN {
			d.said = slices.Delete(d.said, at, at+1)
		}
		if len(d.said) == 0 {
			d.dropNoteLocked("words-with-a-no")
		}
	}
}

func (d *hostedDriver) followEarlierLocked(o chattransport.Observation) {
	if o.Event == nil || !answers(string(o.Event.Kind), o.Event.IsError) {
		return
	}
	has := func(message string) bool {
		return message != "" && (string(o.Turn) == message || o.Event.TurnID == message)
	}
	if has(d.toldIn) {
		d.earlier, d.toldIn = "", ""
	}
	if has(d.saidIn) {
		d.said, d.saidIn, d.saidN = slices.Clone(d.said[d.saidN:]), "", 0
		if len(d.said) == 0 {
			d.dropNoteLocked("words-with-a-no")
		}
	}
}

// picturesSent counts the pictures of every message of a conversation.
func picturesSent(ctx context.Context, journal *hostlog.Store, session string) (map[string]int, error) {
	all, err := allPictures(ctx, journal, session)
	counts := make(map[string]int, len(all))
	for message, names := range all {
		counts[message] = len(names)
	}
	return counts, err
}
