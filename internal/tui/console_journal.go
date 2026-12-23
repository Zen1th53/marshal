package tui

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// A conversation that the host keeps is shown from the host's journal. One
// reader feeds the terminal and the Web Board, so both have the same history in
// the same order, also after the page, the terminal or the host started again.

const (
	// consoleJournalPage is one read of the journal.
	consoleJournalPage = 1000
	// consoleJournalTurns is how many turns the first read looks for: one more
	// than the display has, so that it can tell that there are older ones.
	consoleJournalTurns = 17
	consoleJournalBytes = 4 << 20
	consoleJournalRetry = 250 * time.Millisecond
	consoleJournalPause = 4 * time.Second // the longest one between two tries
)

// hostedChat is a chat transport whose conversation the host keeps.
type hostedChat interface{ ConversationID() string }

// journalClient is a host, in this process or behind its socket.
type journalClient interface {
	control.SessionClient
	Subscribe(context.Context, control.Cursor) (control.Subscription, error)
}

// consoleJournal follows one conversation for one workspace.
type consoleJournal struct {
	id     string
	client journalClient
	log    *consoleThreadLog
	cancel context.CancelFunc
}

// consoleJournals has the conversation that each workspace shows. An entry goes
// when its workspace closes.
var consoleJournals = struct {
	sync.Mutex
	by map[*Workspace]*consoleJournal
}{by: map[*Workspace]*consoleJournal{}}

func (w *Workspace) journalClient() journalClient {
	if w.executionHost != nil {
		return w.executionHost
	}
	client, _ := w.executionClient.(journalClient)
	return client
}

// hostedThread is the history of a conversation of the host. The first call for
// it starts to follow it, and ends the following of another one.
func (w *Workspace) hostedThread(id string) *consoleThreadLog {
	client := w.journalClient()
	if client == nil || id == "" {
		return nil
	}
	consoleJournals.Lock()
	defer consoleJournals.Unlock()
	old := consoleJournals.by[w]
	if old != nil && old.id == id && old.client == client {
		return old.log
	}
	if old != nil {
		old.cancel()
	}
	log := newConsoleThreadLog()
	log.session, log.hosted = id, true
	ctx, cancel := context.WithCancel(w.workers.context())
	j := &consoleJournal{id: id, client: client, log: log, cancel: cancel}
	consoleJournals.by[w] = j
	if !w.startBackground(ctx, func(ctx context.Context) {
		defer func() {
			cancel()
			consoleJournals.Lock()
			if consoleJournals.by[w] == j {
				delete(consoleJournals.by, w)
			}
			consoleJournals.Unlock()
		}()
		for pause := consoleJournalRetry; ctx.Err() == nil; {
			if j.follow(ctx, w) {
				pause = consoleJournalRetry
			} else {
				pause = min(2*pause, consoleJournalPause)
			}
			select {
			case <-ctx.Done():
			case <-time.After(pause):
			}
		}
	}) {
		cancel()
		delete(consoleJournals.by, w) // the workspace has closed
	}
	return log
}

// newestHostedConversation is what the Web Board shows while no chat is open,
// for example after the host started again.
func (w *Workspace) newestHostedConversation() string {
	if w.executionHost == nil {
		return ""
	}
	sessions := w.executionHost.Sessions()
	if sessions == nil {
		return ""
	}
	for _, c := range sessions.Conversations() {
		if c.Role != app.HostRoleSession {
			return c.ID
		}
	}
	return ""
}

// hostOwnerContext carries the owner's authority to a host in this process. A
// host behind a socket checks the credential of the connection instead.
func (w *Workspace) hostOwnerContext(ctx context.Context) context.Context {
	if w.executionHost == nil {
		return ctx
	}
	if source := w.controlSource(); source != nil {
		if a, _ := source.Authority.(*runtimeControlAuthority); a != nil && a.localControl != nil {
			return a.localControl.Context(ctx)
		}
	}
	return ctx
}

// follow reads the conversation and then everything new, until the stream of
// events ends. It subscribes first, so nothing falls between the two. An event
// only says that something changed; what changed is read from the last place. It
// reports whether the host could be read.
func (j *consoleJournal) follow(ctx context.Context, w *Workspace) (reached bool) {
	ctx = w.hostOwnerContext(ctx)
	events, err := j.client.Subscribe(ctx, control.Cursor{})
	if err != nil {
		return false
	}
	defer events.Close()
	if j.read(ctx, w) != nil {
		return false
	}
	for e := range events.Events() {
		news := j.concerns(e)
		// Take what has piled up at once.
		for more := true; more; {
			select {
			case e, more = <-events.Events():
				news = news || more && j.concerns(e)
			default:
				more = false
			}
		}
		if news && j.read(ctx, w) != nil {
			return true
		}
	}
	return true
}

func (j *consoleJournal) concerns(e control.Event) bool {
	return e.Kind == control.ResyncRequired || e.TargetID == j.id
}

func (j *consoleJournal) read(ctx context.Context, w *Workspace) error {
	handed := w.handedSaid() // before the queue is read
	err := j.catchUp(ctx, w)
	if err == nil {
		w.settleHanded(handed, j.log)
		w.recordHeldOrders(ctx, j.id)
	}
	if errors.Is(err, model.ErrNotFound) {
		return nil // nothing was said yet
	}
	if err != nil {
		return err
	}
	var facts *control.SessionFacts
	reply, err := j.ask(ctx, w, control.ReadFacts{})
	if err == nil {
		facts = reply.Facts
	}
	if j.log.know(facts) {
		w.requestRepaint()
	}
	return nil
}

func (j *consoleJournal) ask(ctx context.Context, w *Workspace, op control.SessionOperation) (control.SessionReply, error) {
	return j.client.SessionOperation(ctx, control.SessionCommand{ProjectID: w.runtime.ProjectIdentity(), Session: j.id, Operation: op})
}

func (j *consoleJournal) page(ctx context.Context, w *Workspace, op control.ReadJournal) (control.JournalPage, error) {
	op.Limit = consoleJournalPage
	reply, err := j.ask(ctx, w, op)
	if err != nil {
		return control.JournalPage{}, err
	}
	if reply.Journal == nil {
		return control.JournalPage{}, model.ErrUnavailable
	}
	return *reply.Journal, nil
}

// catchUp reads on from the last place to the end.
func (j *consoleJournal) catchUp(ctx context.Context, w *Workspace) error {
	for {
		after := j.log.place()
		if after == (control.JournalCursor{}) {
			if err := j.start(ctx, w); err != nil {
				return err
			}
			w.requestRepaint()
			after = j.log.place()
		}
		page, err := j.page(ctx, w, control.ReadJournal{After: after})
		if err != nil {
			return err
		}
		if page.Reset != control.JournalContinues {
			// Another run of the host, or a cut: what is shown is read again.
			if err := j.start(ctx, w); err != nil {
				return err
			}
			w.requestRepaint()
			continue
		}
		if j.log.follow(page) {
			w.requestRepaint()
		}
		if page.Next.Seq >= page.Head {
			return nil
		}
		if len(page.Records) == 0 {
			return errors.New("the host's journal gave an incomplete page")
		}
	}
}

// start reads the newest part of the conversation, back to where enough turns
// begin, and then shows it in place of what was there.
func (j *consoleJournal) start(ctx context.Context, w *Workspace) error {
	newest, err := j.window(ctx, w, math.MaxUint64)
	if err != nil {
		return err
	}
	j.log.replace(newest.log)
	return nil
}

// journalWindow is a part of the conversation. begins says that nothing is
// before it any more, and cut that this is so because it was not kept.
type journalWindow struct {
	log         *consoleThreadLog
	begins, cut bool
}

// window reads the turns that end right before a record.
func (j *consoleJournal) window(ctx context.Context, w *Workspace, before uint64) (journalWindow, error) {
	newest, err := j.page(ctx, w, control.ReadJournal{Before: before})
	if err != nil {
		return journalWindow{}, err
	}
	if newest.Next.HostEpoch == "" {
		return journalWindow{}, errors.New("the host does not say which run its journal belongs to")
	}
	records, oldest := newest.Records, newest
	for {
		next := newConsoleThreadLog()
		next.session, next.hosted, next.base = j.id, true, newest.Next.Seq
		if len(records) > 0 {
			next.base = records[0].Seq - 1
		}
		next.follow(control.JournalPage{Records: records, Head: newest.Next.Seq, Next: newest.Next, Generation: newest.Generation, Queue: newest.Queue})
		begins := len(records) == 0 || records[0].Seq <= oldest.CutThrough+1
		if begins || len(next.starts) >= consoleJournalTurns ||
			len(next.starts) > 0 && len(records) >= consoleThreadRecords {
			begins = begins && !next.trimmed
			return journalWindow{log: next, begins: begins, cut: begins && oldest.CutHere}, nil
		}
		if oldest, err = j.page(ctx, w, control.ReadJournal{Before: records[0].Seq}); err != nil {
			return journalWindow{}, err
		}
		if len(oldest.Records) == 0 || oldest.Records[len(oldest.Records)-1].Seq+1 != records[0].Seq || oldest.Next.HostEpoch != newest.Next.HostEpoch {
			return journalWindow{}, errors.New("the host's journal changed while it was read")
		}
		records = slices.Concat(oldest.Records, records)
	}
}

func (l *consoleThreadLog) place() control.JournalCursor {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.next
}

// replace takes over what next holds. The log stays the same one for its
// readers, and its numbers are the journal's, so their position stays too.
func (l *consoleThreadLog) replace(next *consoleThreadLog) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.records, l.base, l.lead, l.next, l.queue = next.records, next.base, next.lead, next.next, next.queue
	l.open, l.starts, l.bytes, l.last, l.lost = next.open, next.starts, next.bytes, next.last, next.lost
	if next.turn.id == l.turn.id {
		next.turn.times.FirstWords = l.turn.times.FirstWords // not in the journal
	}
	l.turn = next.turn
	l.speed = next.speed
	l.version++
}

// know notes what the host knows about the conversation, nil when it does not
// say.
func (l *consoleThreadLog) know(facts *control.SessionFacts) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	timed := l.turn.know(facts)
	if reflect.DeepEqual(l.facts, facts) {
		return timed
	}
	// A model choice can return before its journal event arrives.
	if l.facts != nil && facts != nil && l.facts.Model.Current != "" && facts.Model.Current != "" && l.facts.Model.Current != facts.Model.Current {
		l.speed.replies = nil
	}
	l.facts = facts
	l.version++
	return true
}

// follow adds a page that goes on where the log ends, and reports a change.
func (l *consoleThreadLog) follow(page control.JournalPage) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.open == nil {
		l.open = map[string]bool{}
	}
	started := false
	for _, r := range page.Records {
		if r.Seq <= l.next.Seq && l.next.HostEpoch != "" {
			continue
		}
		started = l.journalRecord(r) || started
	}
	l.next = page.Next
	changed := l.speed.process(page.Generation) || len(page.Records) > 0
	// The queue is the one of the end, and does not fit an earlier part.
	if page.Next.Seq >= page.Head && !reflect.DeepEqual(l.queue, page.Queue) {
		l.queue, changed = page.Queue, true
	}
	if n := len(l.starts); started && n > 1 && vm.ProjectThread(l.numbered()).Resync {
		// The projection stops at a record it cannot use. Without what is
		// before the newest turn, that turn is visible again.
		l.trim(l.starts[n-1])
	}
	if changed {
		l.version++
	}
	return changed
}

// journalRecord adds one record and reports the start of a turn.
func (l *consoleThreadLog) journalRecord(r control.JournalRecord) (start bool) {
	l.turn.follow(r)
	l.speed.follow(r)
	l.last = r.Seq
	turn, state := string(r.Turn), vm.ThreadState(r.State)
	begins := state == vm.ThreadQueued || state == vm.ThreadRunning || state == vm.ThreadRefused ||
		// Without its beginning this is only the end of a turn.
		state == vm.ThreadInterrupted && (len(l.records) > 0 || r.Seq == 1)
	start = begins && len(l.open) == 0
	switch {
	case state == vm.ThreadQueued || state == vm.ThreadRunning:
		l.open[turn] = true
	case state != "" || r.Kind == string(chattransport.EventResult) || r.Kind == string(chattransport.EventExit):
		delete(l.open, turn)
	}
	if len(l.records) == 0 && !start {
		if r.Seq == l.lead+1 && state == "" && turn == "" {
			l.lead = r.Seq // before the first message; nothing to show is lost
		}
		l.base = r.Seq // the display cannot begin inside a turn
		return false
	}
	next := journalThreadRecord(l.session, r)
	next.Seq = r.Seq
	if start {
		l.starts, l.lost = append(l.starts, len(l.records)), nil
	} else if l.leftOut(next) || l.gather(next) {
		return false
	}
	l.records = append(l.records, next)
	l.bytes += journalRecordBytes(next)
	if len(l.records) > consoleThreadRecords || l.bytes > consoleJournalBytes {
		size := l.bytes
		cut, from := 0, 0
		for _, at := range l.starts {
			for ; from < at; from++ {
				size -= journalRecordBytes(l.records[from])
			}
			cut = at
			if len(l.records)-at <= consoleThreadRecords && size <= consoleJournalBytes {
				break
			}
		}
		l.trim(cut)
		l.shorten()
	}
	return start
}

// trim forgets the records before the turn that starts at the given one.
func (l *consoleThreadLog) trim(at int) {
	if at == 0 {
		return
	}
	l.trimmed = true
	for _, r := range l.records[:at] {
		l.bytes -= journalRecordBytes(r)
	}
	if l.base = l.last; at < len(l.records) {
		l.base = l.records[at].Seq - 1
	}
	l.records = slices.Clone(l.records[at:])
	l.starts = slices.DeleteFunc(l.starts, func(start int) bool { return start < at })
	for i := range l.starts {
		l.starts[i] -= at
	}
}

// incomplete reports that there is more than the log holds, or that the host was
// not read yet. The caller holds mu.
func (l *consoleThreadLog) incomplete() bool {
	return l.hosted && (l.next.HostEpoch == "" || l.base > l.lead)
}

// waiting lists the owner's messages that the host has accepted and not settled.
// The caller holds mu.
func (l *consoleThreadLog) waiting() string {
	out := "\x00"
	if l.queue != nil {
		for _, m := range l.queue.Messages {
			if !m.FromMarshal && m.State != "refused" {
				out += string(m.ID) + "\x00"
			}
		}
	}
	return out
}

// tookHosted reports whether the host accepted a message of the owner after m.
// It does not compare the text, because the journal has it masked.
func (l *consoleThreadLog) tookHosted(m consoleThreadMark) bool {
	// The turn is recorded before the provider answers. A message that it then
	// refused was not taken.
	refused := map[string]bool{}
	if l.queue != nil {
		for _, q := range l.queue.Messages {
			refused[string(q.ID)] = q.State == "refused"
		}
	}
	for _, r := range l.records {
		if r.Seq > m.n && !r.Own && !r.FromMarshal && !refused[r.Turn.ID] && (r.State == vm.ThreadQueued || r.State == vm.ThreadRunning) {
			return true
		}
	}
	for _, id := range strings.Split(l.waiting(), "\x00") {
		if id != "" && !strings.Contains(m.waiting, "\x00"+id+"\x00") {
			return true
		}
	}
	return false
}

// numbered is a copy of the records as the projection takes them: from 1, with
// what is left out between them. The caller holds mu.
func (l *consoleThreadLog) numbered() []vm.ThreadRecord {
	records := slices.Clone(l.records)
	if !l.hosted {
		return records
	}
	last := uint64(0)
	for i := range records {
		r := &records[i]
		r.Seq -= l.base
		if r.Through != 0 {
			r.Through -= l.base
		}
		r.Skipped = r.Seq - last - 1
		last = max(r.Seq, r.Through)
	}
	return records
}

func journalRecordBytes(r vm.ThreadRecord) int {
	return len(r.Turn.Text) + len(r.Event.Text) + len(r.Detail)
}

// journalThreadRecord is a record of the journal as the projection takes it. One
// that the projection does not know keeps its place without being shown.
func journalThreadRecord(session string, r control.JournalRecord) vm.ThreadRecord {
	out := vm.ThreadRecord{SessionID: session, Own: r.Own}
	out.RecordDetail = vm.RecordDetail{At: r.At, Note: r.Note, Detail: string(r.Detail), Quiet: r.Quiet, HasOutput: r.HasOutput, OutputCut: r.HasOutput && r.Shortened,
		Engine: r.Engine, Model: r.Model, FirstWordsMs: r.FirstWordsMs}
	if u := r.Usage; u != nil {
		out.Usage = &chattransport.Usage{OutputTokens: u.OutputTokens, InputTokens: u.InputTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens}
		if u.ModelTime != nil {
			ms := u.ModelTime.Milliseconds()
			out.Usage.ModelMs = &ms
		}
	}
	if r.State != "" {
		out.Turn, out.State = chattransport.Turn{ID: string(r.Turn), Text: string(r.Text), Owner: !r.FromMarshal}, vm.ThreadState(r.State)
		out.CutBy, out.FromMarshal = r.CutBy, r.FromMarshal
		return out
	}
	e := chattransport.Event{Kind: chattransport.EventKind(r.Kind), TurnID: string(r.Turn), MessageID: string(r.Message), ToolID: string(r.Call), Text: string(r.Text), IsError: r.Failed}
	switch e.Kind {
	case chattransport.EventText, chattransport.EventTextDelta:
		out.ReplyCut = r.Shortened
		if e.Text == "" || e.IsError {
			e = chattransport.Event{Kind: chattransport.EventSession}
		}
	case chattransport.EventToolUse:
		e.ToolName = strings.TrimSpace(chattransport.OneLine(r.Tool, 100))
		if e.ToolName == "" || len(e.ToolName) > 128 {
			e.ToolName = "tool"
		}
	case chattransport.EventToolResult, chattransport.EventResult, chattransport.EventExit, chattransport.EventError, chattransport.EventHandOver:
	default:
		e = chattransport.Event{Kind: chattransport.EventSession}
		if r.Note != "" {
			e.TurnID = string(r.Turn) // a note can belong to a turn that has ended
		}
	}
	out.Event = e
	return out
}

// deliveries says for turns, by the number of their first record, how far their
// message got, as long as it is not settled. The transcript has a turn whose
// fate is not known as interrupted; only the queue knows the difference.
func (l *consoleThreadLog) deliveries() map[uint64]string {
	if l.queue == nil {
		return nil
	}
	out := map[uint64]string{}
	for _, m := range l.queue.Messages {
		if m.FromMarshal {
			continue
		}
		turn := ""
		for i := len(l.records) - 1; i >= 0; i-- {
			if r := l.records[i]; r.State != "" && consoleTurnMessage(r.Turn.ID, string(m.ID)) {
				turn = r.Turn.ID
				break
			}
		}
		if turn == "" {
			continue
		}
		first := slices.IndexFunc(l.records, func(r vm.ThreadRecord) bool { return r.Turn.ID == turn })
		out[l.records[first].Seq] = m.State
	}
	return out
}

// consoleTurnMessage reports whether a turn is an attempt to send a message. An
// edited message has "#revision" and a repeated attempt "~number" at the end.
func consoleTurnMessage(turn, message string) bool {
	rest, ok := strings.CutPrefix(turn, message)
	if !ok || message == "" {
		return false
	}
	for _, mark := range []string{"#", "~"} {
		if after, marked := strings.CutPrefix(rest, mark); marked {
			digits := strings.TrimLeft(after, "0123456789")
			if len(digits) == len(after) {
				return false
			}
			rest = digits
		}
	}
	return rest == ""
}

// uncertainMessage is the owner's message whose arrival is not known, or empty.
func (l *consoleThreadLog) uncertainMessage() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.queue == nil {
		return ""
	}
	for _, m := range l.queue.Messages {
		if m.State == "uncertain" && !m.FromMarshal {
			return string(m.Text)
		}
	}
	return ""
}

// consoleThreadPlaces gives the projected rows the journal's numbers, so that a
// row keeps its name when older ones leave the window.
func consoleThreadPlaces(t vm.Thread, base uint64) vm.Thread {
	for i := range t.Turns {
		if seq, err := strconv.ParseUint(strings.TrimPrefix(t.Turns[i].ID, "t"), 10, 64); err == nil {
			t.Turns[i].ID = "t" + strconv.FormatUint(seq+base, 10)
		}
		for k := range t.Turns[i].Blocks {
			t.Turns[i].Blocks[k].ID += base
		}
	}
	return t
}

// hostPermissionRules is what this Board lends to the host, so that a terminal
// of another process can show and answer the agent's requests.
func (w *Workspace) hostPermissionRules() app.HostPermissionRules {
	return app.HostPermissionRules{
		Decide: w.decidePermission,
		AsRoot: askRunsAsRoot,
	}
}

var _ app.HostBrowsers = (*HostBoard)(nil)

// OpenBrowsers is the number of browser pages that have the Board open now.
func (b *HostBoard) OpenBrowsers() (int, error) {
	if b.server == nil {
		return 0, nil
	}
	return b.server.OpenBrowsers(), nil
}

// webConversation adds to the source what only the host knows.
func (s consoleThreadSnapshot) webConversation(src *webboard.ThreadSource) {
	src.First, src.Delivery = s.first, s.delivery
	if s.hosted {
		src.Conversation, src.Queue, src.Facts = s.session, s.queue, s.facts
	}
}

// firstWords fills the live interval until the result records it. The
// projected turn key is relative to this snapshot until consoleThreadPlaces.
func (s consoleThreadSnapshot) firstWords(t *vm.Thread) {
	first := s.clock.times.FirstWords
	if first == nil || s.clock.id == "" {
		return
	}
	for i := range t.Turns {
		turn := &t.Turns[i]
		if turn.FirstWordsMs != nil {
			continue
		}
		seq, err := strconv.ParseUint(strings.TrimPrefix(turn.ID, "t"), 10, 64)
		if err == nil && slices.ContainsFunc(s.records, func(r vm.ThreadRecord) bool { return r.Seq == seq && r.Turn.ID == s.clock.id }) {
			ms := first.Milliseconds()
			turn.FirstWordsMs = &ms
			return
		}
	}
}
