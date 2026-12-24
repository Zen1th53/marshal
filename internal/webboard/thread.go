package webboard

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/memo"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// Thread is an ordered display snapshot. IDs are UI keys only.
type Thread struct {
	Available bool         `json:"available"`
	Resync    bool         `json:"resync"`
	Truncated bool         `json:"truncated"`
	Turns     []ThreadTurn `json:"turns"`
	// Note is one line for the owner about a conversation without turns.
	Note string `json:"note,omitempty"`
}

type ThreadTurn struct {
	ID     string        `json:"id"`
	State  string        `json:"state"`
	Prompt string        `json:"prompt"`
	Blocks []ThreadBlock `json:"blocks"`
	// FromMarshal says that no message of the owner started the turn, so there
	// is no prompt: the agent tells the owner something after a notice.
	FromMarshal bool `json:"fromMarshal,omitempty"`
	vm.TurnFigures
	// Delivery is how far the message got while that is not settled, in the
	// words of QueuedMessage.State. "uncertain" means that nobody knows whether
	// it arrived; State is "interrupted" then, which alone does not say so.
	Delivery string `json:"delivery,omitempty"`
	// Cut says that the work mode changed while the answer was written, and
	// Advice what the owner can do. State is "interrupted" then. For a turn
	// whose State is "failed", Advice is why, in the provider's words.
	Cut    string `json:"cut,omitempty"`
	Advice string `json:"advice,omitempty"`
	// After is a line below the turn: here another provider went on with the
	// conversation, and this is what it was told.
	After string `json:"after,omitempty"`
}

type ThreadBlock struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	State string `json:"state"`
	Text  string `json:"text"`
	vm.BlockDetail
}

// threadKinds are the rows a page gets.
var threadKinds = []chattransport.EventKind{chattransport.EventText, chattransport.EventToolUse, vm.BlockNote, vm.BlockToolGroup}

const (
	threadDisplayBytes  = 4096                     // of a prompt, a tool name or a line of detail
	threadTextBytes     = 128 << 10                // the longest answer the host's journal keeps
	threadIdentityLimit = 8192                     // a full replay of tool calls holds thousands
	threadContextBytes  = threadTextBytes + 32<<10 // match the projection's detection budget
	threadFrameBytes    = 256 * 1024
)

// ThreadSource is the docked chat's replay. Session labels every record and
// is unique per chat launch, so rows of two chats never share a key. Version
// moves with every change of the replay. Truncated reports turns the replay
// no longer holds.
type ThreadSource struct {
	Session   string
	Version   uint64
	Records   []vm.ThreadRecord
	Truncated bool
	Secrets   []string
	Note      string // see Thread.Note

	// First is how many records of the conversation are before Records. With it
	// a row keeps its key when older ones leave.
	First uint64
	// Delivery is the unsettled delivery of messages, by the number of the first
	// record of their turn in the whole conversation.
	Delivery map[uint64]string

	// Conversation is the ID of a conversation that the host keeps, empty for
	// any other chat. Queue and Facts belong to it; nil is not known.
	Conversation string
	Queue        *control.MessageQueue
	Facts        *control.SessionFacts
}

// threadFeed keeps the last snapshot. Masking a long replay is expensive, so
// an unchanged conversation is not masked again, and a growing one only after
// a pause of four times what the last snapshot took.
type threadFeed struct {
	mu       sync.Mutex
	read     func() (ThreadSource, bool)
	last     *Thread       // never modified once published
	about    *Conversation // what the host knows, of the same moment as last
	session  string
	version  uint64
	secrets  []string
	next     time.Time             // earliest rebuild of the same session
	warned   []control.HostWarning // those in about
	warnedAt time.Time
}

// ConfigureThread supplies the conversation of display frames. read reports
// false when no chat with a replay is open; it runs on the server's
// goroutines and its records must not change afterwards.
func (s *Server) ConfigureThread(read func() (ThreadSource, bool)) {
	s.thread.mu.Lock()
	defer s.thread.mu.Unlock()
	s.thread.read, s.thread.last, s.thread.about = read, nil, nil
}

// frameThread is the open chat's conversation, nil without one. An open chat
// whose replay cannot be masked safely is reported as omitted content, never
// as a missing conversation.
func (s *Server) frameThread() *Thread {
	thread, _ := s.frameConversation()
	return thread
}

// frameConversation is frameThread together with what the host knows about the
// same conversation, both of one moment.
func (s *Server) frameConversation() (*Thread, *Conversation) {
	t := &s.thread
	t.mu.Lock()
	defer t.mu.Unlock()
	thread := s.readThread()
	if thread == nil {
		return nil, nil
	}
	return thread, t.about
}

// readThread needs t.mu.
func (s *Server) readThread() (out *Thread) {
	t := &s.thread
	if t.read == nil {
		return nil
	}
	// Like the Board source, a failure here must not end the process.
	defer func() {
		if recover() != nil {
			t.last, t.about, out = nil, nil, nil
		}
	}()
	src, ok := t.read()
	if !ok {
		t.last, t.about = nil, nil
		return nil
	}
	start := time.Now()
	if t.last != nil && t.last.Note == src.Note && t.session == src.Session && slices.Equal(t.secrets, src.Secrets) &&
		(t.version == src.Version || start.Before(t.next)) {
		if t.about != nil && t.warningsMoved(src, start) {
			t.tellAbout(src, start)
		}
		return t.last
	}
	if len(src.Records) == 0 {
		out = &Thread{Available: true, Turns: []ThreadTurn{}}
	} else if out = s.threadWindow(src, append([]string{}, src.Secrets...)); out == nil {
		out = &Thread{Available: true, Truncated: true, Turns: []ThreadTurn{}}
	}
	out.Truncated, out.Note = out.Truncated || src.Truncated, src.Note
	out.fit()
	t.last, t.session, t.version, t.secrets = out, src.Session, src.Version, slices.Clone(src.Secrets)
	t.tellAbout(src, start)
	end := time.Now()
	t.next = end.Add(4 * end.Sub(start))
	return out
}

// warningsEvery is how often a reading of the same warnings is renewed.
const warningsEvery = 5 * time.Second

// warningsMoved reports that the warnings of the machine are no longer the ones
// in about. They come and go with the machine, not with the conversation.
func (t *threadFeed) warningsMoved(src ThreadSource, now time.Time) bool {
	if src.Facts == nil {
		return false
	}
	if !slices.EqualFunc(t.warned, src.Facts.Signals.Warnings, func(a, b control.HostWarning) bool { return a.Rule == b.Rule }) {
		return true
	}
	return now.Sub(t.warnedAt) >= warningsEvery && !slices.Equal(t.warned, src.Facts.Signals.Warnings)
}

func (t *threadFeed) tellAbout(src ThreadSource, now time.Time) {
	t.about, t.warned, t.warnedAt = conversationForFrame(src), nil, now
	if src.Facts != nil {
		t.warned = slices.Clone(src.Facts.Signals.Warnings)
	}
}

// fit drops the oldest turns past the frame's share of text. The newest turn
// always stays; its own fields are already bounded.
func (out *Thread) fit() {
	size := 0
	for i := len(out.Turns) - 1; i >= 0; i-- {
		size += len(out.Turns[i].Prompt)
		for _, b := range out.Turns[i].Blocks {
			size += len(b.Text) + len(b.Detail)
		}
		if size > threadFrameBytes && i < len(out.Turns)-1 {
			out.Turns = out.Turns[i+1:]
			out.Truncated = true
			return
		}
	}
}

// threadForFrame requires an authorized host session and its original replay.
// A projected snapshot alone has lost the provider IDs that prose may echo.
// Supply a non-nil workspace secret list, even when checked and empty.
func (s *Server) threadForFrame(authorized string, records []vm.ThreadRecord, known []string) *Thread {
	return s.threadWindow(ThreadSource{Session: authorized, Records: records}, known)
}

// threadWindow is threadForFrame for a part of a longer conversation.
func (s *Server) threadWindow(src ThreadSource, known []string) *Thread {
	authorized, records := src.Session, src.Records
	if len(s.actKey) == 0 || known == nil || !threadIdentity(authorized) || len(records) == 0 {
		return nil
	}
	// Include identities from evicted turns too. Fail closed if the replay
	// exceeds the masking budget instead of silently forgetting older IDs.
	seen := make(map[string]bool)
	var private []string
	for _, r := range records {
		if r.SessionID != authorized {
			return nil
		}
		for _, id := range []string{r.Turn.ID, r.Event.TurnID, r.Event.SessionID, r.Event.MessageID, r.Event.ToolID} {
			if id == "" || seen[id] {
				continue
			}
			if len(private) >= threadIdentityLimit || !threadIdentity(id) {
				return nil
			}
			seen[id] = true
			private = append(private, id)
		}
	}
	snapshot := vm.ProjectThread(records)
	return s.mapThreadWindow(src, snapshot, known, private, threadSources(snapshot, records))
}

// Keep detection inputs private and bounded to the VM's visible window.
// A block is keyed by its first observation, even when a final replaces
// several deltas or a tool appears ahead of it in display order.
type threadSource struct {
	message  string
	text     string
	complete bool
	stream   strings.Builder
	overflow bool
	answer   bool
}

// limit is how long the text can be on the page.
func (s *threadSource) limit() int {
	if s != nil && s.answer {
		return threadTextBytes
	}
	return threadDisplayBytes
}

// The VM labels turns with t followed by the first owner sequence.
// A missing association must never fall back to projected prose.
func threadOwnerSeq(id string) uint64 {
	seq, err := strconv.ParseUint(strings.TrimPrefix(id, "t"), 10, 64)
	if err != nil || id != "t"+strconv.FormatUint(seq, 10) {
		return 0
	}
	return seq
}

func threadSources(snapshot vm.Thread, records []vm.ThreadRecord) map[uint64]*threadSource {
	visible := make(map[uint64]*threadSource)
	for _, turn := range snapshot.Turns {
		if seq := threadOwnerSeq(turn.ID); seq != 0 {
			visible[seq] = &threadSource{}
		}
		for _, b := range turn.Blocks {
			visible[b.ID] = &threadSource{complete: b.State == vm.ThreadComplete}
		}
	}
	type message struct{ turn, id string }
	pending := make(map[message]*threadSource)
	var last uint64
	for _, r := range records {
		through, ok := r.Follows(last)
		if !ok {
			break
		}
		if r.Seq <= last {
			continue
		}
		last = through
		e := r.Event
		key := message{e.TurnID, e.MessageID}
		if src := visible[r.Seq]; src != nil {
			switch e.Kind {
			case "":
				src.text = r.Turn.Text
			case chattransport.EventToolUse:
				src.text = e.ToolName
			case chattransport.EventTextDelta, chattransport.EventText:
				src.message, src.answer = e.MessageID, true
				pending[key] = src
			}
		}
		src := pending[key]
		if src == nil {
			continue
		}
		switch e.Kind {
		case chattransport.EventText:
			if src.complete {
				src.text = e.Text
			}
			delete(pending, key)
		case chattransport.EventTextDelta:
			if src.complete || src.overflow {
				continue
			}
			if len(e.Text) > threadContextBytes-src.stream.Len() {
				src.overflow = true
				continue
			}
			src.stream.WriteString(e.Text)
			src.text = src.stream.String()
		}
	}
	return visible
}

// mapThread consumes only the verified projection and its full masking policy.
func (s *Server) mapThread(source string, snapshot vm.Thread, secrets, identities []string, sources map[uint64]*threadSource) *Thread {
	return s.mapThreadWindow(ThreadSource{Session: source}, snapshot, secrets, identities, sources)
}

func (s *Server) mapThreadWindow(src ThreadSource, snapshot vm.Thread, secrets, identities []string, sources map[uint64]*threadSource) *Thread {
	source := src.Session
	known := threadKnown{ids: append([]string{source}, identities...), secrets: secrets}
	known.key = memo.Of(append(append([]string{strconv.Itoa(len(known.ids))}, known.ids...), secrets...)...)
	out := &Thread{Resync: snapshot.Resync, Truncated: snapshot.Truncated, Turns: []ThreadTurn{}}
	if !snapshot.Available || len(snapshot.Turns) == 0 {
		if snapshot.Resync {
			return out
		}
		return nil
	}

	// Keep the projection's window even if a future collector supplies more.
	turns := snapshot.Turns
	if len(turns) > 16 {
		turns = turns[len(turns)-16:]
		out.Truncated = true
	}
	// Projected turn keys are sequence labels. Only original replay
	// identities belong in the prose mask.
	seen := make(map[string]bool)
	for _, t := range turns {
		if !threadIdentity(t.ID) || seen[t.ID] {
			out.Truncated = true
			continue
		}
		seen[t.ID] = true
		seq := threadOwnerSeq(t.ID)
		if sources != nil && sources[seq] == nil {
			return nil
		}
		name := t.ID
		if src.First > 0 && seq != 0 {
			name = "t" + strconv.FormatUint(src.First+seq, 10)
		}
		row := ThreadTurn{
			ID:     s.threadKey(source, name, ""),
			State:  threadState(t.State, "", out.Resync),
			Blocks: []ThreadBlock{},

			FromMarshal: t.FromMarshal,
		}
		if !t.FromMarshal {
			row.Prompt = out.maskField(t.Prompt, sources[seq], known, secrets, snapshot.Truncated)
		}
		row.TurnFigures = t.TurnFigures
		row.Model = out.maskField(t.Model, nil, known, secrets, false)
		if seq != 0 {
			row.Delivery = src.Delivery[src.First+seq]
		}
		if t.After != "" {
			row.After = plainReply(out.maskField(t.After, nil, known, secrets, false))
		}
		if t.Cut != "" {
			row.Cut, row.Advice = t.Cut, t.CutAdvice()
		} else if t.State == vm.ThreadFailed && t.Failure != "" {
			row.Advice = out.maskField(t.Failure, nil, known, secrets, false)
		}
		blocks := make(map[uint64]bool)
		partial := snapshot.Truncated || out.Resync || t.State != vm.ThreadComplete
		type group struct {
			indices []int
			fields  []string
			inputs  []*threadSource
			pending bool
		}
		groups := make(map[string]*group)
		for i, b := range t.Blocks {
			if i == 16 {
				out.Truncated = true
				break
			}
			if b.ID == 0 || blocks[b.ID] || !slices.Contains(threadKinds, b.Kind) {
				out.Truncated = true
				continue
			}
			blocks[b.ID] = true
			origin := sources[b.ID]
			if sources != nil && origin == nil {
				return nil
			}
			var text string
			if b.Kind == chattransport.EventText && origin != nil {
				g := groups[origin.message]
				if g == nil {
					g = &group{}
					groups[origin.message] = g
				}
				g.indices = append(g.indices, len(row.Blocks))
				g.fields = append(g.fields, out.normalize(b.Text, origin.limit()))
				g.inputs = append(g.inputs, origin)
				g.pending = g.pending || !origin.complete
			} else {
				if b.Kind == vm.BlockNote || b.Kind == vm.BlockToolGroup {
					origin = nil // the words are Marshal's
				}
				text = out.maskField(b.Text, origin, known, secrets, b.Kind == chattransport.EventText && partial)
			}
			detail := b.BlockDetail
			detail.Detail = out.maskField(detail.Detail, nil, known, secrets, false)
			row.Blocks = append(row.Blocks, ThreadBlock{
				ID:    s.threadKey(source, name, strconv.FormatUint(src.First+b.ID, 10)),
				Kind:  string(b.Kind),
				State: threadState(b.State, b.Kind, out.Resync || row.State != "running"),
				Text:  text,

				BlockDetail: detail,
			})
		}
		for _, g := range groups {
			out.maskFields(g.fields, g.inputs, known, secrets, partial || g.pending, snapshot.Truncated)
			for j, i := range g.indices {
				row.Blocks[i].Text = plainReply(g.fields[j])
			}
		}
		for i := range row.Blocks {
			if t.Blocks[i].ReplyCut {
				row.Blocks[i].Text += "\n\n" + vm.ReplyCutNotice
			}
		}
		out.Turns = append(out.Turns, row)
	}
	if len(out.Turns) == 0 && !out.Resync {
		return nil
	}
	out.Available = len(out.Turns) != 0
	return out
}

func threadIdentity(id string) bool {
	return len(id) <= 128 && utf8.ValidString(id) && strings.TrimSpace(id) != "" &&
		!strings.ContainsAny(id, "\n\t") && redaction.StripDiagnosticControls(id) == id
}

// Identifiers reject NUL, so the parts are unambiguous. Empty block
// identifies the turn. Keep the full sequence out of JSON numbers.
func (s *Server) threadKey(source, turn, block string) string {
	m := hmac.New(sha256.New, s.actKey)
	m.Write([]byte("thread\x00" + source + "\x00" + turn + "\x00" + block))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func threadState(state vm.ThreadState, kind chattransport.EventKind, inactive bool) string {
	switch state {
	case vm.ThreadComplete, vm.ThreadInterrupted:
		return string(state)
	case vm.ThreadRefused:
		if kind == "" {
			return string(state)
		}
	case vm.ThreadFailed:
		if kind != chattransport.EventText {
			return string(state)
		}
	case vm.ThreadQueued, vm.ThreadRunning, vm.ThreadStreaming:
		if !inactive && (kind == "" && state != vm.ThreadStreaming ||
			kind == chattransport.EventText && state == vm.ThreadStreaming ||
			kind != chattransport.EventText && kind != "" && state == vm.ThreadRunning) {
			return string(state)
		}
	}
	return string(vm.ThreadUnavailable)
}

// Mask joined values at their original offsets, including partial links.
var threadCredentials = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])--?(?:[a-z0-9]+[-_])*` +
		`(?:token|e[-_]?mail|password|passwd|passphrase|secret|api[-_]?key|access[-_]?key|private[-_]?key|auth|credentials?|cookie|bearer)` +
		`(?:[-_][a-z0-9]+)*(?:\s*=\s*|\s+)("(?:[^"\\]|\\.)*"?|'[^']*'?|(?:\\.|\S)+)`),
	regexp.MustCompile(`(?i)\bauthorization\s*:\s*(?:basic|bearer)\s+([^\s,;]+)`),
	regexp.MustCompile(`\?t=(…?[A-Za-z0-9_-]+)`),
	regexp.MustCompile(regexp.QuoteMeta(redaction.Marker) + `([^\s,;]+)`),
}

// Private masks a home folder inside one row. One that starts in a row and
// ends in the next is only visible in the joined text.
var threadHome = regexp.MustCompile("(?:^|[\\s\"'`=:(\\[,])(/(?:Users|home)/[A-Za-z0-9_.@%+~-]+)")

func threadSplitHomes(text string, rows []string, masked []byte) {
	for _, span := range threadHome.FindAllStringSubmatchIndex(text, -1) {
		edge := 0
		for _, row := range rows {
			edge += len(row)
			if span[2] < edge && edge < span[3] {
				clear(masked[span[2]:span[3]])
				break
			}
		}
	}
}

func (out *Thread) normalize(text string, limit int) string {
	// Reject oversized inputs before scanning. ProjectThread already caps
	// each field, so an oversized value did not come from that projection.
	if len(text) > limit || !utf8.ValidString(text) {
		out.Truncated = true
		return ""
	}
	return constitution.HideMarshalProtocol(redaction.StripDiagnosticControls(text))
}

var threadControlSequence = regexp.MustCompile(`(?:\x1b\[|\x{9b})[0-?]*[ -/]*(?:[@-~]|$)`)

func (out *Thread) maskField(text string, src *threadSource, known threadKnown, secrets []string, partial bool) string {
	field := out.normalize(text, src.limit())
	if src == nil {
		if field == "" {
			return ""
		}
		// Projection-only callers have no original offsets.
		return out.remember(known, partial, false, []string{field}, func(out *Thread) []string {
			return []string{out.display(maskThreadText(redaction.Private(field), known, partial), secrets, threadDisplayBytes)}
		})[0]
	}
	fields := []string{field}
	out.maskFields(fields, []*threadSource{src}, known, secrets, partial, partial)
	return fields[0]
}

// Detect on both sides of each original boundary before clipping, sanitizing
// or replacing any matches. Only bytes from the verified display can survive.
func (out *Thread) maskFields(fields []string, sources []*threadSource, known threadKnown, secrets []string, partial, clipped bool) {
	input := slices.Clone(fields)
	for _, src := range sources {
		input = append(input, src.text, fmt.Sprint(src.complete, src.overflow, src.answer, src.stream.Len() != 0))
	}
	copy(fields, out.remember(known, partial, clipped, input, func(out *Thread) []string {
		masked := slices.Clone(fields)
		out.maskSources(masked, sources, known, secrets, partial, clipped)
		return masked
	}))
}

// Masking for the page costs as much as the projection's own, and a page gets
// the whole conversation again for every few words of an answer. The rows that
// did not change come from here.
var threadMasked = memo.New[threadShown](16 << 20)

type threadShown struct {
	texts     []string
	truncated bool
}

func (out *Thread) remember(known threadKnown, partial, clipped bool, input []string, mask func(*Thread) []string) []string {
	key := memo.Of(append(input, string(known.key[:]), fmt.Sprint(partial, clipped, out.Resync))...)
	shown, ok := threadMasked.Get(key)
	if !ok {
		own := Thread{Resync: out.Resync}
		shown.texts = mask(&own)
		shown.truncated = own.Truncated
		size := 0
		for _, s := range shown.texts {
			size += len(s)
		}
		threadMasked.Put(key, shown, size)
	}
	out.Truncated = out.Truncated || shown.truncated
	return shown.texts
}

func (out *Thread) maskSources(fields []string, sources []*threadSource, known threadKnown, secrets []string, partial, clipped bool) {
	original := make([]string, len(fields))
	for i, src := range sources {
		// A malformed observation can stop the VM before a later delta
		// even without a sequence gap. Do not infer its accepted length.
		uncertain := out.Resync && src.stream.Len() != 0 && src.text != fields[i]
		if uncertain || src.overflow || len(src.text) == 0 || len(src.text) > threadContextBytes || !utf8.ValidString(src.text) {
			out.Truncated = true
			for j := range fields {
				fields[j] = redaction.Marker
			}
			return
		}
		original[i] = redaction.StripDiagnosticControls(threadControlSequence.ReplaceAllString(src.text, ""))
	}
	text := strings.Join(original, "")
	masked := maskThreadText(text, known, partial)
	for _, pattern := range threadCredentials {
		for _, span := range pattern.FindAllStringSubmatchIndex(text, -1) {
			clear(masked[span[2]:span[3]])
		}
	}
	threadSplitHomes(text, original, masked)
	display := maskThreadText(strings.Join(fields, ""), known, partial)
	for i, field := range fields {
		raw := original[i]
		part := display[:len(field)]
		threadApplyMask(part, field, raw, masked[:len(raw)], sources[i].limit())
		if clipped || !sources[i].complete && partial {
			clear(part[len(field)-threadSuffix(field, known):])
		}
		fields[i] = redaction.Private(threadMask.ReplaceAllString(string(part), "[redacted]"))
		display = display[len(field):]
		masked = masked[len(raw):]
	}
	// Private may shorten text. Recheck the resulting literals and enforce
	// the wire limit after all substitutions, including marker expansion.
	display = maskThreadText(strings.Join(fields, ""), known, partial)
	for i, field := range fields {
		fields[i] = out.display(display[:len(field)], secrets, sources[i].limit())
		display = display[len(field):]
	}
}

var threadPlaceholder = regexp.MustCompile(`\[redacted\]|` + regexp.QuoteMeta(redaction.Marker))

// Intersect source marks with unchanged display bytes. A VM substitution
// can change length or remove a quote. Withhold the changed region instead
// of searching for a missing delimiter in the following projected block.
// A clipped display has no trustworthy right anchor.
func threadApplyMask(dst []byte, field, raw string, masked []byte, limit int) {
	if bytes.IndexByte(masked, 0) < 0 {
		return
	}
	// A placeholder can also occur literally in the input. Only align
	// interior runs with a unique source position.
	apply := func(start, end, offset int) {
		for i := start; i < end; i++ {
			if masked[offset+i-start] == 0 {
				dst[i] = 0
			}
		}
	}
	if strings.HasPrefix(raw, field) {
		apply(0, len(field), 0)
		return
	}
	left, right := 0, len(field)
	for left < min(len(raw), right) && field[left] == raw[left] {
		left++
	}
	for left > 0 && !utf8.RuneStart(field[left]) {
		left--
	}
	apply(0, left, 0)
	end := len(raw)
	if len(field) <= limit-utf8.UTFMax && len(raw) <= limit {
		for right > left && end > left && field[right-1] == raw[end-1] {
			right--
			end--
		}
		for right < len(field) && !utf8.RuneStart(field[right]) {
			right++
			end++
		}
		apply(right, len(field), end)
	}
	previous := left
	for _, span := range threadPlaceholder.FindAllStringIndex(field[left:right], -1) {
		start, stop := left+span[0], left+span[1]
		if previous == left {
			clear(dst[left:start])
		} else if previous < start {
			literal := field[previous:start]
			at := strings.Index(raw[left:end], literal)
			if at >= 0 && at == strings.LastIndex(raw[left:end], literal) {
				apply(previous, start, left+at)
			} else {
				clear(dst[previous:start])
			}
		}
		clear(dst[start:stop])
		previous = stop
	}
	clear(dst[previous:right])
}

// Match against the original text so one replacement cannot hide part of
// an overlapping value. NUL marks withheld bytes until display splits rows.
func maskThreadText(text string, known threadKnown, partial bool) []byte {
	masked := []byte(text)
	for _, value := range slices.Concat(known.ids, known.secrets) {
		if value == "" {
			continue
		}
		for start := 0; start < len(text); {
			i := strings.Index(text[start:], value)
			if i < 0 {
				break
			}
			start += i
			clear(masked[start : start+len(value)])
			start++ // include overlapping occurrences
		}
	}
	if partial {
		clear(masked[len(text)-threadSuffix(text, known):])
	}
	return masked
}

var threadMask = regexp.MustCompile("\x00+")

// threadKnown holds the literals a conversation must not show: the chat's own
// identities and the project's known secrets.
type threadKnown struct {
	ids, secrets []string
	key          memo.Key // of both
}

// The first letters of an identity, such as the "i" of "item_3", are also
// the end of an ordinary word. They tell nothing until they are this long.
const threadIDPrefix = 4

// A delta, final block or byte cap can end inside a known value.
func threadSuffix(text string, known threadKnown) int {
	return max(threadCut(text, known.ids, threadIDPrefix), threadCut(text, known.secrets, 1))
}

func threadCut(text string, values []string, least int) int {
	cut := 0
	for _, value := range values {
		for n := min(len(text), len(value)-1); n > cut && n >= least; n-- {
			if strings.HasSuffix(text, value[:n]) {
				cut = n
				break
			}
		}
	}
	return cut
}

func (out *Thread) display(masked []byte, secrets []string, limit int) string {
	text := threadMask.ReplaceAllString(string(masked), redaction.Marker)
	text = redaction.RedactContent(text, secrets)
	if len(text) > limit {
		out.Truncated = true
		text = strings.ToValidUTF8(text[:limit], "")
	}
	return text
}
