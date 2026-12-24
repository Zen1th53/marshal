package app

import (
	"context"
	"encoding/json"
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
// that the provider knows its own part of the conversation, gone that Marshal had
// no room for the oldest part.
func tellEarlier(turns []earlierTurn, left, budget int, own, gone bool) string {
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
	if gone {
		b.WriteString("\nthe oldest part of what was said is not included: Marshal had no room to keep it\n")
	}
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
	gone  bool               // turns before these were missing already where these were said
	mark  *transcriptPayload // the line that the owner reads about these turns
}

// readUntold finds the repeated turns after which the provider has said nothing.
// It is read from the journal, so that a host that ends in between changes
// nothing.
//
// afresh says that the provider's session has just begun anew: nothing in the
// records was said to it.
func readUntold(records []hostlog.TranscriptRecord, afresh bool) (untold, error) {
	var u untold
	said := make([]transcriptPayload, 0, len(records)+1)
	for _, r := range records {
		p, err := decodeTranscript(r)
		if err != nil {
			return u, err
		}
		if p.Afresh && !p.Carried {
			said = allUntold(said)
		}
		said = append(said, p)
	}
	if afresh {
		said = allUntold(said)
	}
	commands := map[string]bool{} // of the provider; they go out alone
	for _, p := range said {
		if p.Own {
			continue // an order to Marshal is nothing for a provider
		}
		if p.Carried && p.Event == string(chattransport.EventHandOver) {
			u.gone = u.gone || p.Gone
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

// allUntold makes repeated turns of what was said to a session that is gone.
func allUntold(said []transcriptPayload) []transcriptPayload {
	var turns []transcriptPayload
	gone := false
	for _, p := range said {
		gone = gone || p.Gone
		if p.Carried = true; p.Event != string(chattransport.EventHandOver) {
			turns = append(turns, p)
		}
	}
	if gone {
		turns = append(turns, transcriptPayload{Event: string(chattransport.EventHandOver), Carried: true, Gone: true})
	}
	return turns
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
// have. The line between two providers goes with the turn that follows it. What
// was said up to known was here once and is not repeated.
func (s *SessionTranscript) missing(records []hostlog.TranscriptRecord, known time.Time) ([]transcriptPayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	payloads := make([]transcriptPayload, len(records))
	ended, was := map[string]bool{}, map[string]bool{}
	for i, r := range records {
		p, err := decodeTranscript(r)
		if err != nil {
			return nil, err
		}
		if p.At == nil {
			p.At = &r.At
		}
		payloads[i] = p
		if _, seen := was[p.Turn]; !seen {
			was[p.Turn] = !p.At.After(known)
		}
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
		case p.Turn != "" && ended[p.Turn] && !was[p.Turn] && s.turns[p.Turn] == nil:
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

// carriedRecordBytes is about what the journal needs for a record beside its payload.
const carriedRecordBytes = 512

// newestThatFit leaves out the oldest turns when there is no room for all. Turns
// that overlap stay together.
func newestThatFit(records []transcriptPayload, room int64) []transcriptPayload {
	begins := map[string]int{}
	for i, p := range records {
		if _, seen := begins[p.Turn]; !seen && p.Turn != "" {
			begins[p.Turn] = i
		}
	}
	from, first := len(records), len(records)
	for i := len(records) - 1; i >= 0; i-- {
		payload, err := json.Marshal(records[i])
		if err != nil {
			break
		}
		if room -= int64(len(payload))*5/4 + carriedRecordBytes; room < 0 {
			break
		}
		if at, turn := begins[records[i].Turn]; turn {
			first = min(first, at)
		}
		if first >= i {
			from = i
		}
	}
	return records[from:]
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

func (s *SessionTranscript) handOver(ctx context.Context, generation uint64, line string, left int, gone, afresh bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.append(ctx, []hostlog.TranscriptEntry{transcriptEntry(transcriptPayload{Event: string(chattransport.EventHandOver), Text: line, Left: left, Gone: gone, Afresh: afresh}, generation, true)})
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
// A provider whose own session began anew is told this conversation itself.
// Nothing is sent to the provider yet.
func (c *HostSession) goOnFrom(ctx context.Context, from string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), earlierTime)
	defer cancel()
	name := c.provider
	if spec, ok := providerspec.Lookup(name); ok {
		name = spec.Name
	}
	conversation := c.State().Conversation
	generation, begins := conversation.Generation, conversation.Afresh
	afresh := begins || c.transcript.startsAfresh()
	if begins {
		defer c.begun() // the transcript says it from now on
	}
	lost := func(err error) {
		ctx, cancel := saveContext(ctx) // the time above may be what ran out
		defer cancel()
		c.fail(err)
		c.fail(c.transcript.handOver(ctx, generation, "continued with "+name+" · earlier turns not given: Marshal could not read or save them", 1<<30, false, false))
	}
	gone := false
	if from != "" {
		var err error
		if gone, err = c.repeat(ctx, from, generation); err != nil {
			lost(err)
			return
		}
	}
	if !gone && !afresh && !c.transcript.hasCarried() {
		return
	}
	records, cut, err := c.sessions.kept(ctx, c.id)
	var u untold
	if err == nil {
		u, err = readUntold(records, begins)
	}
	if err != nil {
		if from != "" || begins {
			lost(err)
		} else {
			c.fail(err)
		}
		return
	}
	// Only a conversation that the provider has too can lose its text.
	u.own = u.own || cut && !afresh
	gone = gone || u.gone && !u.own || cut && begins
	if len(u.turns) == 0 {
		if gone {
			c.fail(c.transcript.handOver(ctx, generation, handOverLine(name, 0, 0, u.own, true), 0, true, begins))
		}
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
		u.mark = &transcriptPayload{Text: handOverLine(name, len(u.turns)-left, left, u.own, gone), Left: left, Gone: gone}
		if err := c.transcript.handOver(ctx, generation, u.mark.Text, left, gone, begins); err != nil {
			c.fail(err) // the provider is told all the same
		}
	}
	if ok {
		driver.tellFirst(tellEarlier(u.turns, u.mark.Left, budget, u.own, u.mark.Gone))
	}
}

// begun ends the time in which only the index knows that the provider's session
// began anew.
func (c *HostSession) begun() {
	c.mu.Lock()
	c.conversation.Afresh = false
	conversation := c.conversation
	c.mu.Unlock()
	c.save(func(ctx context.Context) error { return c.sessions.note(ctx, conversation) })
}

// handOverLine is what the owner reads where another provider goes on. gone says
// that older turns could not be repeated.
func handOverLine(name string, given, left int, own, gone bool) string {
	line := "continued with " + name
	turns := "earlier turns"
	what := counted(given, "earlier turn", turns)
	if own {
		line += " in its own session"
		turns = "turns since then"
		what = counted(given, "turn since then", turns)
	}
	switch {
	case given == 0:
		return line + " · " + turns + " not given: the saved conversations were nearly full"
	case left > 0:
		line = fmt.Sprintf("%s · the last %s given to it, %d not included", line, what, left)
	default:
		line += " · " + what + " given to it"
	}
	if gone {
		line += " · older ones left out: the saved conversations were nearly full"
	}
	return line
}

// repeat brings the turns of another conversation that this one does not have.
// gone reports that older ones are missing: they are not saved there any more, or
// the journal has no room to repeat them.
func (c *HostSession) repeat(ctx context.Context, from string, generation uint64) (gone bool, err error) {
	kept, gone, err := c.sessions.kept(ctx, from)
	if err != nil {
		return false, err
	}
	here, err := cutSnapshot(ctx, c.journal, c.id)
	if err != nil {
		return false, err
	}
	known := here.Last
	own, _, err := c.sessions.kept(ctx, c.id)
	if err != nil {
		return false, err
	}
	for _, r := range own {
		// What was left out before is not brought later, in the wrong place.
		if p, err := decodeTranscript(r); err == nil && p.Gone && !p.Carried && r.At.After(known) {
			known = r.At
		}
	}
	records, err := c.transcript.missing(kept, known)
	if err != nil {
		return false, err
	}
	used, limit, err := c.journal.Room(ctx)
	if err != nil {
		return false, err
	}
	fit := newestThatFit(records, int64(hostRoomCarried*float64(limit))-used)
	gone, records = gone || len(fit) < len(records), fit
	pictures, err := picturesSent(ctx, c.journal, from)
	if err != nil {
		return false, err
	}
	for i := range records {
		if p := &records[i]; p.State != "" && p.Pictures == 0 {
			message, _, _ := strings.Cut(p.Turn, "~")
			p.Pictures = pictures[message]
		}
	}
	return gone, c.transcript.Carry(ctx, generation, records)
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
