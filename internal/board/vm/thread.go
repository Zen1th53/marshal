package vm

import (
	"regexp"
	"regexp/syntax"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/usage"
)

// ThreadRecord is a collector observation, not a provider event format.
// SessionID and Seq belong to the host replay stream. Supply either an
// observed owner Turn with State (queued, running, refused or interrupted)
// or a transport Event (session metadata and idle exits may lack a turn ID).
// A pending outbox alone proves no state.
type ThreadRecord struct {
	ReplyCut  bool
	SessionID string
	Seq       uint64
	Turn      chattransport.Turn
	State     ThreadState
	Event     chattransport.Event
	RecordDetail
	// Through is the last observation that this record gathers, 0 for a record
	// of one.
	Through uint64
	// Skipped is how many observations right before this one the source has left
	// out on purpose. Nothing that is still there belongs to them.
	Skipped uint64
	// Own is of a turn that Marshal answered itself, while another one can run.
	Own bool
	// FromMarshal is of a Turn that a notice of Marshal started. It is not the
	// owner's and has no text.
	FromMarshal bool
	// CutBy is of an interrupted Turn: the work mode, "manual" or "auto", whose
	// choice ended it, or CutByOwner.
	CutBy string
}

// Follows reports whether r can be read after the observation last, and up to
// which one it goes. A gap that r does not name ends the replay.
func (r ThreadRecord) Follows(last uint64) (through uint64, ok bool) {
	return max(r.Seq, r.Through), r.Seq != 0 && (r.Seq <= last+1 || r.Seq-last-1 == r.Skipped)
}

// CutByOwner is ThreadRecord.CutBy of an answer that the owner stopped.
const CutByOwner = "owner"

// CutOffWords says why an answer ends in the middle. mode is ThreadRecord.CutBy;
// the words are empty for anything else.
func CutOffWords(mode string) string {
	switch mode {
	case "manual":
		return "Cut off by the change to Manual"
	case "auto":
		return "Cut off by the change to Auto"
	case CutByOwner:
		return "Stopped by you"
	}
	return ""
}

// CutOffAdvice goes with the words for a mode change. Marshal never sends a message again by
// itself: the agent may have done part of the work.
const CutOffAdvice = "Send your message again if you still want an answer."

// CutOffAdviceFor is the advice that goes with words from CutOffWords. Who
// stopped the answer themselves needs none.
func CutOffAdviceFor(words string) string {
	if words == "" || words == CutOffWords(CutByOwner) {
		return ""
	}
	return CutOffAdvice
}

// CutOffLine is both in one line, or empty.
func CutOffLine(by string) string {
	words := CutOffWords(by)
	if words == "" {
		return ""
	}
	return strings.TrimSpace(words + ". " + CutOffAdviceFor(words))
}

type ThreadState string

const (
	ThreadQueued      ThreadState = "queued"
	ThreadRunning     ThreadState = "running"
	ThreadStreaming   ThreadState = "streaming"
	ThreadComplete    ThreadState = "complete"
	ThreadFailed      ThreadState = "failed"
	ThreadRefused     ThreadState = "refused"
	ThreadInterrupted ThreadState = "interrupted"
	ThreadUnavailable ThreadState = "unavailable"
)

// Thread is a snapshot of one session. The zero value has no source.
// Resync means only a contiguous prefix was usable. Truncated flags
// eviction of older turns, omitted middle blocks or clipped text.
type Thread struct {
	Available bool
	Resync    bool
	Truncated bool
	Turns     []ThreadTurn
}

// ThreadTurn.ID is an opaque session-local key derived from the first owner
// observation. Transport IDs are private and only used for correlation.
type ThreadTurn struct {
	ID     string
	State  ThreadState
	Prompt string
	// FromMarshal says that no message of the owner started the turn: the agent
	// tells the owner something after a notice of Marshal. Prompt is empty.
	FromMarshal bool `json:",omitempty"`
	Blocks      []ThreadBlock
	TurnFigures
	// Cut is CutOffWords for an interrupted turn, or empty.
	Cut string `json:",omitempty"`
	// Failure is why a failed turn failed, in the provider's words and one
	// line, or empty when the journal has none.
	Failure string `json:",omitempty"`
	// After is the line between this turn and the next one, where another
	// provider went on with the conversation, or empty.
	After string `json:",omitempty"`
}

// CutAdvice is what the owner can do about Cut, or empty.
func (t ThreadTurn) CutAdvice() string {
	if t.FromMarshal {
		return "" // there is no message to send again
	}
	return CutOffAdviceFor(t.Cut)
}

const ReplyCutNotice = "Reply truncated here. Check the agent’s own conversation history for the full reply. If it wasn’t saved, ask for the rest in smaller parts."

// ThreadBlock.ID is the first observation's sequence within this session.
// Kind is EventText (including streaming text), EventToolUse, BlockNote or
// BlockToolGroup. A tool block has the name, the outcome and one line of what the
// call does. Its output is asked for apart, and provider diagnostics have no
// display-safe source here.
type ThreadBlock struct {
	ReplyCut bool `json:",omitempty"`
	ID       uint64
	Kind     chattransport.EventKind
	State    ThreadState
	Text     string
	BlockDetail
}

const (
	threadTurns   = 16
	threadBlocks  = 16
	threadBytes   = 4096 // of a prompt, a tool name or a line of detail
	threadIDBytes = 128

	// threadTextBytes is the longest answer the host's journal keeps, so an
	// answer is shown whole.
	threadTextBytes = 128 << 10

	// Keep extra context for detection, never publish a partially scanned value.
	threadScanBytes     = threadTextBytes + 8*threadBytes
	threadTurnScan      = 1 << 20
	threadReplayTurns   = 4 * threadTurns
	threadToolIDs       = 4 * threadBlocks
	omittedTool         = -1
	resolvedOmittedTool = -2
)

// Omitted finals borrow replay text solely for the pre-clip safety scan.
type threadOmission struct {
	block   ThreadBlock
	message string
}

type turnReplay struct {
	ThreadTurn
	messageIDs [threadBlocks]string // retained after a final closes its stream
	messages   map[string]int
	tools      map[string]int
	streams    map[int]*strings.Builder // nil entry means provisional overflow
	order      []int                    // display order, independent of replay indices
	omitted    []threadOmission         // bounded by threadToolIDs, independent of visible slots
	quiet      map[int][]quietCall      // the calls of a BlockToolGroup, by its slot
	forgotten  map[string]bool          // messages let go by forgetOmitted
	incomplete bool                     // omitted source could not be scanned
	evicted    bool
	own        bool // see ThreadRecord.Own
}

// ProjectThread consumes a single session's ordered replay starting at 1.
// Replays must retain original sequence numbers, including for identical
// adjacent deltas. Rebuild from the source after a gap. No replay can be
// inferred from a last answer. Callers must apply their known-secret policy
// before display. Native session metadata does not identify a host session.
// Display eviction preserves active correlation up to threadReplayTurns.
// Excess active turns or open calls require resync. Terminal IDs outside the
// replay window and arbitrary incomplete credential fragments cannot be inferred.
func ProjectThread(records []ThreadRecord) Thread {
	return projectThread(records, nil)
}

func projectThread(records []ThreadRecord, known *threadKnown) Thread {
	var out Thread
	if len(records) == 0 || !threadID(records[0].SessionID) {
		return out
	}
	turns := make(map[string]*turnReplay)
	var order []*turnReplay
	var last uint64
	var waiting []ThreadRecord // notes about the conversation that no turn has yet
replay:
	for _, r := range records {
		through, ok := r.Follows(last)
		if r.SessionID != records[0].SessionID || !ok {
			out.Resync = true
			break
		}
		if r.Seq <= last {
			continue
		}
		last = through
		out.Truncated = out.Truncated || r.Skipped > 0
		if r.Turn == (chattransport.Turn{}) && r.State == "" {
			if r.Event.Kind == chattransport.EventSession {
				if t := noteTurn(r, turns, order); t != nil {
					t.note(r, &out)
				} else if r.Note != "" {
					waiting = append(waiting[max(0, len(waiting)-3):], r)
					for _, t := range order {
						waiting = t.take(waiting, &out)
					}
				}
				continue
			}
			if r.Event.Kind == chattransport.EventHandOver {
				if len(order) > 0 {
					order[len(order)-1].After = r.Event.Text
				}
				continue
			}
			if r.Event.Kind == chattransport.EventExit && r.Event.TurnID == "" {
				// A provider may exit before a send or after clearing its turn ID.
				for _, other := range turns {
					if other.State == ThreadRunning {
						out.Resync = true
						break replay
					}
				}
				continue
			}
		}
		id := r.Event.TurnID
		if r.Event.Kind == "" {
			id = r.Turn.ID
		}
		if !threadID(id) {
			out.Resync = true
			break
		}
		t := turns[id]
		if t == nil {
			if r.Event.Kind != "" {
				out.Resync = true
				break
			}
			t = &turnReplay{
				ThreadTurn: ThreadTurn{ID: "t" + strconv.FormatUint(r.Seq, 10)},
				messages:   make(map[string]int),
				tools:      make(map[string]int),
				streams:    make(map[int]*strings.Builder),
				own:        r.Own,
			}
		}
		if !t.apply(r, &out) {
			out.Resync = true
			break
		}
		waiting = t.take(waiting, &out)
		if turns[id] != nil {
			continue
		}
		if len(turns) == threadReplayTurns {
			for key, old := range turns {
				// The oldest visible turn leaves the window on this insertion.
				if (old.evicted || old == order[0]) && old.State != ThreadRunning && old.State != ThreadQueued {
					delete(turns, key)
				}
			}
			if len(turns) == threadReplayTurns {
				out.Resync = true
				break
			}
		}
		if len(order) == threadTurns {
			order[0].evicted = true
			order[0].streams = nil
			order = order[1:]
			out.Truncated = true
		}
		turns[strings.Clone(id)] = t
		order = append(order, t)
	}
	for _, t := range order {
		if out.Resync && (t.State == ThreadRunning || t.State == ThreadQueued) {
			t.finish(ThreadUnavailable)
		}
		t.sumQuiet()
		overflow := false
		var blocks []ThreadBlock
		groups := make(map[string][]int)
		// Text stays in first-observation order even when tools move ahead
		// of a draft. Restore folded text for detection, never for display.
		omitted := t.omitted
		addOmitted := func(before uint64) {
			for len(omitted) > 0 && (before == 0 || omitted[0].block.ID < before) {
				o := omitted[0]
				omitted = omitted[1:]
				groups[o.message] = append(groups[o.message], len(blocks))
				o.block.ID = 0 // replay sequence zero is invalid
				blocks = append(blocks, o.block)
			}
		}
		for _, i := range t.order {
			b := t.Blocks[i]
			if stream, pending := t.streams[i]; pending {
				if stream == nil {
					out.Truncated = true
					b.Text = redaction.Marker
					overflow = true
				} else {
					b.Text = stream.String()
				}
			}
			if b.Kind == chattransport.EventText {
				addOmitted(b.ID)
				id := t.messageIDs[i]
				groups[id] = append(groups[id], len(blocks))
			}
			blocks = append(blocks, b)
		}
		addOmitted(0)
		// Folded fields share the existing per-turn scan budget.
		budget := threadTurnScan
		for _, b := range blocks {
			if b.Kind != chattransport.EventText || len(t.omitted) == 0 {
				continue
			}
			if len(b.Text) > budget {
				t.incomplete = true
				break
			}
			budget -= len(b.Text)
		}
		var mask *threadTurnMask
		if known != nil {
			mask = known.prepare(t, blocks, groups, overflow || t.incomplete, out.Resync || out.Truncated)
		}
		t.Prompt = out.display(t.Prompt, "")
		t.Model = out.display(t.Model, "")
		if t.After != "" {
			t.After = out.display(t.After, "")
		}
		if t.Failure != "" {
			t.Failure = out.display(t.Failure, "")
		}
		for i := range blocks {
			if blocks[i].Detail != "" {
				blocks[i].Detail = out.display(blocks[i].Detail, "")
			}
			switch blocks[i].Kind {
			case chattransport.EventText:
			case chattransport.EventToolUse:
				blocks[i].Text = out.displayTool(blocks[i].Text)
			default:
				blocks[i].Text = out.display(blocks[i].Text, "")
			}
		}
		for _, indices := range groups {
			if t.incomplete {
				for _, i := range indices {
					blocks[i].Text = redaction.Marker
				}
				continue
			}
			out.displayFoldedMessage(blocks, indices)
		}
		if mask != nil {
			mask.apply(&out)
		}
		t.Blocks = slices.DeleteFunc(blocks, func(b ThreadBlock) bool { return b.ID == 0 })
		out.Turns = append(out.Turns, t.ThreadTurn)
	}
	out.Available = len(order) > 0
	return out
}

// Scan both readings from the original bytes. Removing a block can
// create a credential, and sanitizing one reading can erase the evidence
// needed to detect it in the other.
func (out *Thread) displayFoldedMessage(blocks []ThreadBlock, indices []int) {
	visible := make([]int, 0, threadBlocks)
	for _, i := range indices {
		if blocks[i].ID != 0 {
			visible = append(visible, i)
		}
	}
	if len(visible) < 2 || len(visible) == len(indices) {
		out.displayMessage(blocks, indices)
		return
	}
	var source [threadBlocks]string
	for n, i := range visible {
		source[n] = blocks[i].Text
	}
	folded := slices.Clone(blocks)
	out.displayMessage(folded, visible)
	out.displayMessage(blocks, indices)
	for n, i := range visible {
		if folded[i].Text != source[n] && folded[i].Text != blocks[i].Text {
			// A folded-only edit cannot safely be mapped onto the full scan.
			blocks[i].Text = redaction.Marker
		}
	}
}

// One message can end in several authoritative text blocks interleaved
// with tools. Scan the retained text together, then project the marks
// back onto the original blocks. Never carry a superseded draft forward.
func (out *Thread) displayMessage(blocks []ThreadBlock, indices []int) {
	if len(indices) == 1 {
		b := &blocks[indices[0]]
		b.Text = out.display(b.Text, b.State)
		return
	}
	input := []string{string(blocks[indices[len(indices)-1]].State)}
	for _, i := range indices {
		input = append(input, blocks[i].Text)
	}
	shown := remember(out, input, func(out *Thread) []string {
		out.maskMessage(blocks, indices)
		texts := make([]string, len(indices))
		for n, i := range indices {
			texts[n] = blocks[i].Text
		}
		return texts
	})
	for n, i := range indices {
		blocks[i].Text = shown[n]
	}
}

func (out *Thread) maskMessage(blocks []ThreadBlock, indices []int) {
	parts := make([]string, len(indices))
	for n, i := range indices {
		s := blocks[i].Text
		if len(s) > threadScanBytes || !utf8.ValidString(s) {
			out.Truncated = true
			for _, j := range indices {
				blocks[j].Text = redaction.Marker
			}
			return
		}
		parts[n] = s
	}
	// A CSI sequence can itself straddle a block edge. Preserve source
	// offsets until the controls have been removed from each part.
	source := strings.Join(parts, "")
	if threadCSI.MatchString(source) {
		source = threadCSI.ReplaceAllStringFunc(source, func(seq string) string {
			return strings.Repeat("\x00", len(seq))
		})
	}
	original := strings.ReplaceAll(source, "\r\n", "\n")
	raw := source
	labels := make(threadMarks, 0, len(source))
	for n, part := range parts {
		part, source = source[:len(part)], source[len(part):]
		parts[n] = redaction.StripDiagnosticControls(part)
		for range len(parts[n]) {
			labels = append(labels, byte(n))
		}
	}
	text := strings.Join(parts, "")
	state := blocks[indices[len(indices)-1]].State
	partial := state != ThreadComplete
	marks := threadScan(text)
	marks.boundaries(raw, text, labels)
	// The start of a block is also a possible line start. If a proposal
	// follows prose without a newline, suppress through its logical end.
	pos := 0
	for _, part := range parts {
		if pos > 0 && text[pos-1] != '\n' {
			line, _, newline := strings.Cut(text[pos:], "\n")
			if threadProposalLine(line, partial && !newline) {
				marks.hide(pos, pos+len(line), threadOmitMark)
			}
		}
		pos += len(part)
	}
	// Keep source labels aligned through the same line filtering as the
	// security marks. A removed proposal may occupy several entire blocks.
	originalLen := len(text)
	_, labels = threadProse(text, partial, labels)
	text, marks = threadProse(text, partial, marks)
	if threadWithhold(text) {
		marks.hide(0, len(text), threadSecretMark)
	}
	// Recheck the visible prose, since removing a line can form a new match.
	if len(text) != originalLen {
		for i, kind := range threadScan(text) {
			if kind != 0 {
				marks[i] = kind
			}
		}
	}
	marks.pending(text, partial)
	// A block that ended inside a URI password was withheld on its own.
	// Keep that decision unless the next block completes a host and port.
	for i := 1; i < len(labels); i++ {
		if labels[i] != labels[i-1] {
			if span := threadPendingSpan(text, i); span != nil {
				marks.hide(span[0], span[1], threadSecretMark)
			}
		}
	}
	pos = 0
	for n := range parts {
		start := pos
		for pos < len(labels) && labels[pos] == byte(n) {
			pos++
		}
		part := text[start:pos]
		local := marks[start:pos]
		// A block can also begin a standalone credential even when the
		// previous block ended in a word.
		weak := threadEmbeddedPrefix(text, start)
		context := threadFlagContext(text, start)
		for j, kind := range threadScan(text[context:pos])[start-context:] {
			if kind == threadTokenMark && j < weak {
				continue
			}
			if kind != 0 && local[j] == 0 {
				local[j] = kind
			}
		}
		// A single token crossing a tool has only one replacement.
		if start > 0 && marks[start-1] == threadTokenMark {
			for len(local) > 0 && local[0] == threadTokenMark {
				local, part = local[1:], part[1:]
			}
		}
		parts[n] = local.render(part)
	}
	threadFinishParts(parts)
	if len(original) != originalLen && threadAmbiguous(original, strings.Join(parts, ""), state) {
		for n := range parts {
			parts[n] = redaction.Marker
		}
	}
	for n, i := range indices {
		b := &blocks[i]
		// Do not reinterpret a cut through a safe URL, email or quoted
		// argument as the end of that value.
		if parts[n] == redaction.StripDiagnosticControls(b.Text) && !threadCSI.MatchString(b.Text) {
			b.Text = redaction.StripDiagnosticControls(out.prefix(b.Text, threadTextBytes))
		} else {
			b.Text = out.prefix(parts[n], threadTextBytes)
		}
	}
}

// Run the shared detectors on intact message text. Keep unchanged prose
// on its side of each tool, even when a replacement spans a block edge.
func threadFinishParts(parts []string) {
	text := strings.Join(parts, "")
	safe := threadFinish(text)
	if safe == text {
		return
	}
	// For account-only changes keep the masked local part and domain on
	// their original sides of each edge, including when case changes.
	if strings.Contains(text, "@") && threadEmail.ReplaceAllStringFunc(text, threadMaskAddress) == safe {
		threadAccountParts(parts, text, safe)
		return
	}
	// Shared transforms return text without offsets. Re-sanitize only the
	// prefixes ending at a block edge (including folded finals). An edit
	// crossing that edge may invalidate the tail of the prefix. Only take
	// the part confirmed by the full scan, always from its safe output.
	pos, prev := 0, 0
	for i, part := range parts {
		pos += len(part)
		end := len(safe)
		if pos < len(text) {
			prefix := threadFinish(text[:pos])
			end = prev
			for end < min(len(prefix), len(safe)) && prefix[end] == safe[end] {
				end++
			}
			for end > prev && end < len(safe) && !utf8.RuneStart(safe[end]) {
				end--
			}
		}
		parts[i] = safe[prev:end]
		prev = end
	}
}

// Translate cuts through the account mask by rune. The ellipsis belongs
// to the first withheld character. Domain clipping consumes no extra space.
func threadAccountParts(parts []string, text, safe string) {
	matches := threadEmail.FindAllStringIndex(text, -1)
	pos, prev, delta := 0, 0, 0
	for i, part := range parts {
		pos += len(part)
		for len(matches) > 0 && matches[0][1] <= pos {
			a, b := matches[0][0], matches[0][1]
			delta += len(threadMaskAddress(text[a:b])) - (b - a)
			matches = matches[1:]
		}
		end := pos + delta
		if len(matches) > 0 && matches[0][0] < pos {
			a, b := matches[0][0], matches[0][1]
			masked := threadMaskAddress(text[a:b])
			local, domain, ok := strings.Cut(masked, "@")
			end = a + delta
			if ok {
				left, right, at := strings.Cut(text[a:pos], "@")
				end += threadRuneOffset(local, utf8.RuneCountInString(left))
				if at {
					end += 1 + threadRuneOffset(domain, utf8.RuneCountInString(right))
				}
			}
		}
		parts[i] = safe[prev:end]
		prev = end
	}
}

func threadRuneOffset(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}

func threadID(s string) bool {
	return len(s) > 0 && len(s) <= threadIDBytes && utf8.ValidString(s) &&
		strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\n\t") &&
		redaction.StripDiagnosticControls(s) == s
}

// A port is ambiguous until the authority ends. Never include a path,
// query or fragment in the search for the userinfo delimiter.
const threadScheme = `(?i)\b[a-z][a-z0-9+.-]*://`
const threadPort = `(?:[^:/?#\s@]+|\[[0-9A-Fa-f:.]+\]):[0-9]+`

var threadPartialURI = regexp.MustCompile(threadScheme + `[^:/?#\s@]*:[^@/?#\s]*$`)
var threadHostPort = regexp.MustCompile(`^` + threadPort + `[.,;!?)\]}>"'\x60]*$`)
var threadUserinfo = regexp.MustCompile(threadScheme + `[^:/?#\s@]*:[^@/?#\s]*@`)
var threadPortPath = regexp.MustCompile(threadScheme + threadPort + `[/#?][^\s]*`)

func threadPendingPassword(s string) bool {
	uri := threadPartialURI.FindString(s)
	_, authority, ok := strings.Cut(uri, "://")
	return ok && !threadHostPort.MatchString(authority)
}

// Return the whole URI when text[:pos] ends inside a pending password and
// the joined authority is neither a host and port nor complete userinfo.
func threadPendingSpan(text string, pos int) []int {
	head := strings.TrimRightFunc(text[:pos], unicode.IsSpace)
	if !threadPendingPassword(head) {
		return nil
	}
	end := len(head)
	if end == pos {
		end = len(text)
		if i := strings.IndexAny(text[pos:], "/?#@ \t\n"); i >= 0 {
			end = pos + i
		}
		if end < len(text) && text[end] == '@' || !threadPendingPassword(text[:end]) {
			return nil
		}
	}
	return []int{threadPartialURI.FindStringIndex(head)[0], end}
}

// Shared credential detection treats even a path @ as ending userinfo.
// Escape it through that pass only. NUL cannot occur in normalized input.
// Keep dotted email addresses half-masked even inside URLs.
func threadEscapePath(uri string) string {
	uri = threadEmail.ReplaceAllStringFunc(uri, func(address string) string {
		_, domain, _ := strings.Cut(address, "@")
		if strings.Contains(domain, ".") {
			return threadMaskAddress(address)
		}
		return address
	})
	return strings.ReplaceAll(uri, "@", "\x00")
}

// The part after the @ of a package name with its version, such as 18.2.0, v4
// or 1.0.0-rc.1. Four plain numbers are an address, and the part before them an
// account.
var threadVersion = regexp.MustCompile(`^(?:v[0-9]+(?:\.[0-9]+)*|[0-9]+(?:\.[0-9]+){0,2})(?:-[0-9A-Za-z.-]*)?$`)

func threadMaskAddress(address string) string {
	if _, version, _ := strings.Cut(address, "@"); threadVersion.MatchString(version) {
		return address
	}
	if masked := usage.MaskEmail(address); masked != "" {
		return masked
	}
	return redaction.Marker
}

// Keep the shared netrc envelope intact when another match inside it
// would otherwise replace the machine or login before the shared pass.
var threadNetrc = regexp.MustCompile(`(?i)\b(?:machine\s+\S+|default)[\s\S]{0,100}?\bpassword\s+\S+`)

// Streaming snapshots can stop inside a short header value or a quoted
// assignment. Consume escaped delimiters and withhold through the matching
// quote or end of input before generic assignment redaction loses context.
var threadAuthorization = regexp.MustCompile(`(?i)\bauthorization\s*:\s*(?:basic|bearer)\s+[^\s,;]+`)

const threadSecretName = `(?:[a-z0-9]+[_-])*(?:secret|(?:access|refresh|auth)?token|(?:api|private)?key|credentials?|passwd|password|passphrase|authorization|auth|clientsecret)(?:[_-][a-z0-9]+)*`
const threadDoubleValue = `"(?:[^"\\]|\\.)*"?`
const threadQuotedValue = `(?:` + threadDoubleValue + `|'(?:[^'\\]|\\.)*'?)`

// Match heads independently of values. A flag may itself be inside a
// quoted argument, or it may introduce a shell word made of several parts.
const threadFlag = `-{1,2}(?:[a-z0-9]+[-_])*(?:token|e[-_]?mail|password|passwd|passphrase|secret|api[-_]?key|access[-_]?key|private[-_]?key|auth|credentials?|cookie|bearer)(?:[-_][a-z0-9]+)*`
const threadContinuation = `(?:\\\n[ \t]*)*`

var threadArrayFlag = regexp.MustCompile(`(?i)("` + threadFlag + `"\s*,\s*")(?:[^"\\]|\\.)+`)
var threadFlagHead = regexp.MustCompile(`(?i)(?:^|[\s"'\x60(\[{=,:;|&])` + threadFlag + `["']?(?:\\\n)*(?:=|[ \t]+)` + threadContinuation)
var threadAssignment = regexp.MustCompile(`(?i)\b(?:` + threadSecretName + `|(?:set-)?cookie)["']?\s*[:=]\s*` + threadContinuation)
var threadShellWord = regexp.MustCompile(`(?s)^(?:` + threadQuotedValue + `|[^\s"'\\;]|\\.)+`)
var threadStructuredValue = regexp.MustCompile(`(?s)^(?:` + threadQuotedValue + `|[^\s,}\]"'{\[]+)`)
var threadPropertyName = regexp.MustCompile(`(?i)^(?:` + threadSecretName + `|(?:set-)?cookie)$`)
var threadPropertySeparator = regexp.MustCompile(`^\s*:\s*`)
var threadFlagName = regexp.MustCompile(`(?i)^` + threadFlag + `$`)
var threadArrayValue = regexp.MustCompile(`^\s*,\s*"((?:[^"\\]|\\.)*)`)
var threadDouble = regexp.MustCompile(`(?s)` + threadDoubleValue)

// An apostrophe within a word cannot open a quoted argument. Keep byte
// positions in the original string, including for non-ASCII contractions.
func threadLiterals(s string) [][]int {
	var spans [][]int
	for i := 0; i < len(s); i++ {
		q := s[i]
		if q != '"' && q != '\'' {
			continue
		}
		if q == '\'' {
			prev, _ := utf8.DecodeLastRuneInString(s[:i])
			if unicode.IsLetter(prev) || unicode.IsDigit(prev) {
				continue
			}
		}
		start := i
		for i++; i < len(s) && s[i] != q; i++ {
			if s[i] == '\\' {
				i++
			}
		}
		spans = append(spans, []int{start, min(i+1, len(s))})
	}
	return spans
}

var threadKey = regexp.MustCompile(`(?is)-----BEGIN[ A-Z0-9_-]* PRIVATE KEY-----.*?(?:-----END[ A-Z0-9_-]* PRIVATE KEY-----|$)`)

// A byte belongs to the union of all matches. In particular a token inside
// a key body must never alter the input seen by the enclosure detector.
type threadMarks []byte

const (
	threadSecretMark byte = iota + 1
	threadFlagMark
	threadTokenMark
	threadOmitMark
)

func (m threadMarks) hide(start, end int, kind byte) {
	for i := start; i < end; i++ {
		m[i] = kind
	}
}

func (m threadMarks) render(s string) string {
	var out strings.Builder
	start := 0
	for i := 0; i < len(m); {
		if m[i] == 0 {
			i++
			continue
		}
		out.WriteString(s[start:i])
		omit := m[i] == threadOmitMark
		if m[i] == threadFlagMark {
			out.WriteString("[redacted]")
		} else if !omit {
			out.WriteString(redaction.Marker)
		}
		for i < len(m) && m[i] != 0 && (m[i] == threadOmitMark) == omit {
			i++
		}
		start = i
	}
	if start == 0 {
		return s
	}
	out.WriteString(s[start:])
	return out.String()
}

func threadScan(s string) threadMarks {
	m := threadDetect(s, true, true)
	m.continued(s, true)
	return m
}

// Run every detector on one representation. Only the outermost pass
// decodes JSON literals, so decoding never goes deeper than one layer.
// Open reports that the end of s is also the end of the input.
func threadDetect(s string, open, decode bool) threadMarks {
	m := make(threadMarks, len(s))
	// Run shared shape detection on intact candidates before a shorter
	// streaming match can remove the evidence for the rest of a token.
	for _, p := range threadToken.FindAllStringIndex(s, -1) {
		token := s[p[0]:p[1]]
		if strings.HasPrefix(token, "sk-") && threadPlainWord(s, p[0]+len("sk-"), p[1], open) {
			continue
		}
		if threadAccessKey.MatchString(token) && redaction.DetectCredentialShape(token) == "" {
			// Retain the streaming prefix rule without hiding ordinary
			// geographic names such as Asia and Asian.
			if strings.EqualFold(token[:4], "asia") && !strings.HasPrefix(token, "ASIA") {
				continue
			}
		}
		m.hide(p[0], p[1], threadTokenMark)
	}
	for _, re := range []*regexp.Regexp{threadKey, threadNetrc, threadAuthorization, threadCookie, threadUserinfo} {
		for _, p := range re.FindAllStringIndex(s, -1) {
			m.hide(p[0], p[1], threadSecretMark)
		}
	}
	for _, p := range threadQueries(s) {
		m.hide(p[0], p[1], threadSecretMark)
	}
	for _, p := range threadBearer.FindAllStringIndex(s, -1) {
		word := p[1] - len(strings.Fields(s[p[0]:p[1]])[1])
		if !threadPlainWord(s, word, p[1], open) && threadSensitiveBearer(s[p[0]:p[1]], open && p[1] == len(s)) {
			m.hide(p[0], p[1], threadSecretMark)
		}
	}
	m.arguments(s, open, decode)
	return m
}

// threadPlainWord reports whether s[start:end] is a short word in small letters
// with more text after it, as in "the primary key: id of the row". No credential
// is that short. A word at an open end can still grow into one.
func threadPlainWord(s string, start, end int, open bool) bool {
	if end-start < 1 || end-start > 12 || end == len(s) && open {
		return false
	}
	if strings.IndexFunc(s[start:end], func(r rune) bool { return r < 'a' || r > 'z' }) >= 0 {
		return false
	}
	return end == len(s) || strings.IndexByte(" \t\n.,;:!?)", s[end]) >= 0
}

// The names of settings that prose also uses for other things. A password or a
// secret is never among them.
var threadProseName = regexp.MustCompile(`(?i)^(?:key|token|auth|cookie)\s*:[ \t]+$`)

// A shell continuation can split a sensitive flag or assignment name.
// Scan the joined command as well, mapping marks back over the removed
// bytes. Only an unescaped backslash before a line ending continues a
// line. A decoded literal can still hold the CR of a CRLF.
func (m threadMarks) continued(s string, open bool) {
	if !strings.Contains(s, "\\\n") && !strings.Contains(s, "\\\r\n") {
		return
	}
	joined := make([]byte, 0, len(s))
	offsets := make([]int, 0, len(s)+1)
	slashes := 0
	for i := 0; i < len(s); i++ {
		if slashes%2 == 1 && (s[i] == '\n' || s[i] == '\r' && i+1 < len(s) && s[i+1] == '\n') {
			joined, offsets = joined[:len(joined)-1], offsets[:len(offsets)-1]
			if s[i] == '\r' {
				i++
			}
			slashes = 0
			continue
		}
		slashes++
		if s[i] != '\\' {
			slashes = 0
		}
		offsets = append(offsets, i)
		joined = append(joined, s[i])
	}
	if len(joined) == len(s) {
		return
	}
	offsets = append(offsets, len(s))
	for j, kind := range threadDetect(string(joined), open, false) {
		for i := offsets[j]; kind != 0 && i < offsets[j+1]; i++ {
			if m[i] == 0 {
				m[i] = kind
			}
		}
	}
}

// Locate string delimiters before reading shell words. Decode one JSON
// layer even for a cut command string, keeping byte offsets for the original
// spelling. The raw and decoded scans contribute to the same mask.
func (m threadMarks) arguments(s string, open, decode bool) {
	if !strings.ContainsAny(s, "-=:\\") {
		return
	}
	for _, p := range threadArrayFlag.FindAllStringSubmatchIndex(s, -1) {
		m.hide(p[3], p[1], threadFlagMark)
	}
	literals := threadLiterals(s)
	m.words(s, literals, open)
	if !decode || !strings.Contains(s, `\`) {
		return
	}
	for _, p := range threadDouble.FindAllStringIndex(s, -1) {
		start := p[0] + 1
		lit := s[start:p[1]]
		if !strings.Contains(lit, `\`) {
			continue
		}
		var decoded strings.Builder
		var offsets []int
		i := 0
		for ; i < len(lit); i++ {
			if lit[i] == '"' {
				break
			}
			if lit[i] == '\\' {
				if r, _, rest, err := strconv.UnquoteChar(lit[i:], '"'); err == nil {
					for range utf8.RuneLen(r) {
						offsets = append(offsets, start+i)
					}
					decoded.WriteRune(r)
					i = len(lit) - len(rest) - 1
					continue
				}
			}
			offsets = append(offsets, start+i)
			decoded.WriteByte(lit[i])
		}
		offsets = append(offsets, start+i)
		value := decoded.String()
		// A property name and its value are separate literals. Follow the
		// original separator even if the object or value is still open.
		if i < len(lit) && threadPropertyName.MatchString(value) {
			if sep := threadPropertySeparator.FindStringIndex(s[p[1]:]); sep != nil {
				at := p[1] + sep[1]
				if word := threadStructuredValue.FindStringIndex(s[at:]); word != nil {
					m.hide(start, at+word[1], threadSecretMark)
				}
			}
		}
		// An escaped flag name in an argument array protects the next
		// element, even while that element or the array is still open.
		if i < len(lit) && threadFlagName.MatchString(value) {
			if v := threadArrayValue.FindStringSubmatchIndex(s[p[1]:]); v != nil {
				m.hide(p[1]+v[2], p[1]+v[3], threadFlagMark)
			}
		}
		// The decoded text gets the complete policy, including headers
		// whose separator or name was escaped, but is not decoded again.
		open := i == len(lit) && p[1] == len(s)
		inner := threadDetect(value, open, false)
		inner.continued(value, open)
		for i, kind := range inner {
			if kind != 0 {
				m.hide(offsets[i], offsets[i+1], kind)
			}
		}
	}
}

// Keep an opening flag quote and its dashes when a cut would turn the
// closing quote into an opening one in the independent block scan.
func threadFlagContext(s string, pos int) int {
	i := pos
	for i > 0 && pos-i < 2 && s[i-1] == '-' {
		i--
	}
	if i > 0 && (s[i-1] == '"' || s[i-1] == '\'') && i < len(s) && s[i] == '-' {
		return i - 1
	}
	return pos
}

// Each pass advances past the complete word, even on malformed input.
// A closing outer quote is never the start of a new quoted suffix.
func (m threadMarks) words(s string, literals [][]int, open bool) {
	for _, head := range []*regexp.Regexp{threadAssignment, threadFlagHead} {
		quotes := literals
		end := 0
		for _, p := range head.FindAllStringIndex(s, -1) {
			a, b := p[0], p[1]
			if a < end || b == len(s) {
				continue
			}
			for len(quotes) > 0 && quotes[0][1] <= a {
				quotes = quotes[1:]
			}
			limit := len(s)
			tight := false
			if len(quotes) > 0 && quotes[0][0] <= a && b < quotes[0][1] {
				q := quotes[0]
				limit = q[1]
				if s[limit-1] == s[q[0]] {
					limit--
				}
				tight = q[0] == a || q[0]+1 == a
			}
			if b >= limit {
				// A supposed closing quote may open the assignment value.
				limit, tight = len(s), false
			}
			matcher := threadShellWord
			if head == threadAssignment && strings.ContainsAny(s[a:b], `"'`) {
				matcher = threadStructuredValue
			}
			if tight {
				end = limit
				// A shell word can continue immediately after its closing
				// quote. Leave structured separators and later words intact.
				if limit+1 < len(s) && !strings.ContainsRune(",]}", rune(s[limit+1])) {
					if suffix := threadShellWord.FindStringIndex(s[limit+1:]); suffix != nil {
						end = limit + 1 + suffix[1]
						// Preserve the closing delimiter for the shared flag parser.
						m.hide(limit+1, end, threadSecretMark)
					}
				}
			} else if word := matcher.FindStringIndex(s[b:limit]); word != nil {
				end = b + word[1]
			} else {
				continue
			}
			if head == threadFlagHead {
				m.hide(b, min(limit, end), threadFlagMark)
			} else if threadProseName.MatchString(s[a:b]) && threadPlainWord(s, b, b+len(strings.TrimRight(s[b:end], ".,:!?)")), open) {
				continue
			} else if a == 0 || s[a-1] != '-' {
				m.hide(a, min(limit, end), threadSecretMark)
			}
		}
	}
}

// A standalone Bearer value may start or end with Base64 punctuation.
// Even a word that looks like prose can be the start of a longer credential.
var threadBearer = regexp.MustCompile(`(?i)\bbearer\s+[a-z0-9._~+/=-]+`)

func threadSensitiveBearer(match string, last bool) bool {
	if !last {
		switch strings.ToLower(strings.Fields(match)[1]) {
		case "of", "authentication", "authorization", "token", "header", "scheme":
			return false
		}
	}
	return true
}

// A terminal wrap can split either the query key or the value. The shared
// link detector needs a complete standalone parameter or a loopback URL.
const threadWrap = `(?:[ \t│┃║|]*\n[ \t│┃║|]*)*`

var threadQuery = regexp.MustCompile(`(?i)(?:[?&]|\\u0026)` + threadWrap + `t(?:` +
	threadWrap + `o` + threadWrap + `k` + threadWrap + `e` + threadWrap + `n)?` +
	threadWrap + `=(?:` + threadWrap + `[a-z0-9._~%+/=-])+`)

// The Board credential has the shared detector's fixed length. Once it is
// complete, a terminal wrap starts ordinary text. Other keys keep wrapping,
// and a longer value on the same line is still consumed whole.
const threadBoardValue = 43

func threadQueries(s string) [][]int {
	spans := threadQuery.FindAllStringIndex(s, -1)
	for _, p := range spans {
		match := s[p[0]:p[1]]
		eq := strings.IndexByte(match, '=')
		key := match[1:eq]
		if len(match) > 6 && strings.EqualFold(match[:6], `\u0026`) {
			key = match[6:eq]
		}
		if !strings.EqualFold(strings.TrimFunc(key, func(r rune) bool { return !unicode.IsLetter(r) }), "t") {
			continue
		}
		count, wrap := 0, -1
		for i, r := range match[eq+1:] {
			if r == '\n' && count >= threadBoardValue {
				if wrap < 0 {
					wrap = i
				}
				p[1] = p[0] + eq + 1 + wrap
				break
			}
			if strings.ContainsRune(" \t│┃║|\n", r) {
				if wrap < 0 {
					wrap = i
				}
			} else {
				count, wrap = count+1, -1
			}
		}
	}
	return spans
}

// Cookie and Set-Cookie values are session credentials from the first
// character; the shared detector waits for eight.
var threadCookie = regexp.MustCompile(`(?i)\b(?:set-)?cookie\s*:\s*[^\s][^\r\n]*`)

// Include unfinished domains so a split after @ cannot expose the local
// part while the ordinary email detector waits for the top-level domain.
var threadEmail = regexp.MustCompile(`[\pL\pN._%+-]+@(?:[\pL\pN-]+(?:\.[\pL\pN-]+)*)?`)

// A recognizable prefix remains sensitive after punctuation or prose
// arrives. Consume the entire token, including any trailing hyphen.
var threadToken = regexp.MustCompile(`(?i:\b(?:gh[pousr]|github_pat)_[0-9a-z_]*|\bsk-[0-9a-z_-]*|\bxox[baprs]-[0-9a-z-]*|\bya29\.[0-9a-z_-]*|\bAIza[0-9a-z_-]*)|(?i:\b(?:AKIA|ABIA|ACCA|ASIA)[0-9A-Z]*)|\beyJ[0-9A-Za-z_-]*(?:\.[0-9A-Za-z_-]*){0,2}`)

var threadLeadingToken = regexp.MustCompile(`^(?:` + threadToken.String() + `)`)
var threadHyphenatedWord = regexp.MustCompile(`^[a-zA-Z]+-[a-zA-Z-]*$`)
var threadAccessKey = regexp.MustCompile(`(?i)^(?:AKIA|ABIA|ACCA|ASIA)`)

// A block cut inside an ordinary word must not manufacture a standalone
// token prefix. A credential recognized by the shared detector is strong
// evidence even at such a cut. Only called at retained block edges.
func threadEmbeddedPrefix(text string, pos int) int {
	if pos == 0 || pos >= len(text) || !syntax.IsWordChar(rune(text[pos-1])) {
		return 0
	}
	token := threadLeadingToken.FindString(text[pos:])
	if !threadHyphenatedWord.MatchString(token) || redaction.DetectCredentialShape(token) != "" {
		return 0
	}
	return len(token)
}

var threadBlockBegin = regexp.MustCompile(`(?i)-----BEGIN`)

// threadUnfinishedKey is where a private key block without a complete END line
// begins, or -1. It may still be arriving, and the shared detector leaves a
// short last body line visible.
func threadUnfinishedKey(s string, partial bool) int {
	begins := threadBlockBegin.FindAllStringIndex(s, -1)
	if len(begins) == 0 {
		return -1
	}
	begin := begins[len(begins)-1][0]
	tail := s[begin:]
	if (partial || strings.Contains(strings.ToLower(tail), " private key-----")) && !threadBlockEnd.MatchString(tail) {
		return begin
	}
	return -1
}

var threadBlockEnd = regexp.MustCompile(`(?i)-----END[ A-Z0-9_-]* PRIVATE KEY-----`)

// Excerpts of both private protocols, the Manual one included, compared with
// whitespace collapsed so a re-wrapped or indented echo is still recognized.
// HideMarshalProtocol only knows the Marshal protocol's long lines. Sentences
// Marshal is told to say to the owner are not excerpts.
var threadProtocolLines = func() []string {
	var lines []string
	for _, load := range []func() (string, error){constitution.MarshalProtocol, constitution.ManualPlanningProtocol} {
		text, err := load()
		if err != nil {
			continue
		}
		lines = append(lines, constitution.ProtocolExcerpts(text, threadProtocolLine, threadProtocolPrefix)...)
	}
	return lines
}()

const (
	threadProtocolLine   = 40
	threadProtocolPrefix = 32
)

func threadSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// A source can stop partway through an instruction even on completion.
func threadProtocolExcerpt(s string) bool {
	flat := threadSpaces(s)
	if flat != "" && strings.TrimRightFunc(s, unicode.IsSpace) != s {
		flat += " "
	}
	for _, line := range threadProtocolLines {
		if strings.Contains(flat, line) {
			return true
		}
	}
	return false
}

const threadProposal = "MARSHAL_PROPOSAL"

func threadProposalLine(line string, partial bool) bool {
	trimmed := strings.TrimSpace(line)
	return strings.HasPrefix(trimmed, threadProposal) ||
		(partial && trimmed != "" && strings.HasPrefix(threadProposal, trimmed))
}

func threadProse(s string, partial bool, marks threadMarks) (string, threadMarks) {
	lines := strings.Split(s, "\n")
	keep := lines[:0]
	kept := marks[:0]
	pos := 0
	for i, line := range lines {
		if !threadProposalLine(line, partial && i == len(lines)-1) {
			if marks != nil {
				if len(keep) > 0 {
					kept = append(kept, marks[pos-1])
				}
				kept = append(kept, marks[pos:pos+len(line)]...)
			}
			keep = append(keep, line)
		}
		pos += len(line) + 1
	}
	return strings.Join(keep, "\n"), kept
}

// Consume CSI parameters, intermediates and the final byte together,
// including colon colors, erase commands and incomplete snapshots.
var threadCSI = regexp.MustCompile(`(?:\x1b\[|\x{9b})[0-?]*[ -/]*(?:[@-~]|$)`)

// A control can precede a name as well as interrupt it. Check plausible
// starts on the joined text using fixed lookahead per removed boundary.
var threadStart = regexp.MustCompile(`(?i)^(?:machine|default|marshal_|passw|passph|authorization|auth|cookie|set-cookie|bearer|secret|credentials?|token|key|api|access|refresh|private|client|gh[pousr]_|github_pat_|sk-|xox[baprs]-|ya29\.|AIza|AKIA|ABIA|ACCA|ASIA|eyJ|--)`)

func (m threadMarks) boundaries(raw, clean string, labels threadMarks) {
	var out strings.Builder
	var inserted []int
	pos, last := 0, 0
	for _, r := range raw {
		control := r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
		edge := pos > 0 && pos < len(labels) && labels[pos-1] != labels[pos]
		if edge && !control {
			edge = threadFlagContext(clean, pos) == pos && threadEmbeddedPrefix(clean, pos) == 0
		}
		if (control || edge) && pos > last && threadStart.MatchString(clean[pos:min(len(clean), pos+32)]) {
			out.WriteString(clean[last:pos])
			inserted = append(inserted, out.Len())
			out.WriteByte(' ')
			last = pos
		}
		if control {
			continue
		}
		pos += utf8.RuneLen(r)
	}
	if len(inserted) == 0 {
		return
	}
	out.WriteString(clean[last:])
	skipped := 0
	for i, kind := range threadScan(out.String()) {
		if skipped < len(inserted) && inserted[skipped] == i {
			skipped++
		} else if kind != 0 {
			m[i-skipped] = kind
		}
	}
}

// display masks one text for the owner. Only an answer has a state.
func (out *Thread) display(s string, proseState ThreadState) string {
	if s == "" {
		return ""
	}
	return remember(out, []string{string(proseState), s}, func(out *Thread) []string {
		return []string{out.mask(s, proseState)}
	})[0]
}

// A name of this form is one word, so it cannot tell anything of Marshal's
// private instructions, which name some of Marshal's own tools.
var threadToolName = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)

func (out *Thread) displayTool(name string) string {
	if !threadToolName.MatchString(name) {
		return out.display(name, "")
	}
	return out.prefix(threadFinish(threadScan(name).render(name)), threadBytes)
}

func (out *Thread) mask(s string, proseState ThreadState) string {
	limit := threadBytes
	if proseState != "" {
		limit = threadTextBytes
	}
	var marks threadMarks
	if len(s) > threadScanBytes || !utf8.ValidString(s) {
		out.Truncated = true
		return redaction.Marker
	}
	raw := threadCSI.ReplaceAllString(s, "\x00")
	clean := redaction.StripDiagnosticControls(raw)
	if clean != s {
		marks = make(threadMarks, len(clean))
		marks.boundaries(raw, clean, nil)
	}
	safe := threadScrub(clean, proseState, marks)
	if clean != s && threadAmbiguous(raw, safe, proseState) {
		return redaction.Marker
	}
	// Controls still consume the original byte budget.
	if len(s) > limit && safe == clean && !threadCSI.MatchString(s) {
		return redaction.StripDiagnosticControls(out.prefix(s, limit))
	}
	return out.prefix(safe, limit)
}

// A removed control can either join a split credential or erase the word
// boundary before one. Check both readings independently. A CRLF is one
// line ending, including when it follows a shell continuation.
func threadAmbiguous(raw, safe string, state ThreadState) bool {
	separated := strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			return ' '
		}
		return r
	}, strings.ReplaceAll(raw, "\r\n", "\n"))
	baseline := separated
	if state != "" {
		baseline, _ = threadProse(separated, state != ThreadComplete, nil)
	}
	other := threadScrub(separated, state, nil)
	return other != baseline && other != safe
}

func threadScrub(safe string, proseState ThreadState, marks threadMarks) string {
	partial := proseState != "" && proseState != ThreadComplete
	if proseState != "" {
		safe, marks = threadProse(safe, partial, marks)
	}
	if threadWithhold(safe) {
		return redaction.Marker
	}
	local := threadScan(safe)
	local.pending(safe, partial)
	for i, kind := range marks {
		if kind != 0 {
			local[i] = kind
		}
	}
	return threadFinish(local.render(safe))
}

func threadWithhold(safe string) bool {
	return threadProtocolExcerpt(safe) || constitution.ContainsMarshalProtocol(safe)
}

// pending hides the end of a text from where something begins that must not be
// shown and is not complete: a key block, a password in a link, or the title of
// Marshal's own instructions. What was said before it stays.
func (m threadMarks) pending(s string, partial bool) {
	from := threadUnfinishedKey(s, partial)
	at := func(i int) {
		if i >= 0 && (from < 0 || i < from) {
			from = i
		}
	}
	tail := strings.TrimRightFunc(s, unicode.IsSpace)
	if threadPendingPassword(tail) {
		at(threadPartialURI.FindStringIndex(tail)[0])
	}
	if i := strings.LastIndex(tail, "MARSHAL P"); i >= 0 && strings.HasPrefix("MARSHAL PROTOCOL", tail[i:]) {
		at(i)
	}
	if from >= 0 {
		m.hide(from, len(s), threadSecretMark)
	}
}

func threadFinish(safe string) string {
	safe = threadPortPath.ReplaceAllStringFunc(safe, threadEscapePath)
	safe = redaction.RedactContent(redaction.RedactAll(safe), nil)
	safe = threadEmail.ReplaceAllStringFunc(safe, threadMaskAddress)
	// Use the shared command-line flag parser after half-masking addresses.
	// Private would otherwise replace ordinary account addresses wholesale.
	if strings.Contains(safe, "-") {
		safe = redaction.Private(safe)
	}
	return strings.ReplaceAll(safe, "\x00", "@")
}

func (out *Thread) prefix(s string, limit int) string {
	if len(s) > limit {
		out.Truncated = true
		s = s[:limit]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return strings.Clone(s)
}

func (t *turnReplay) apply(r ThreadRecord, out *Thread) bool {
	e := r.Event
	if e.Kind == "" {
		switch r.State {
		case ThreadQueued, ThreadRunning, ThreadRefused, ThreadInterrupted:
		default:
			return false
		}
		// Both transports refuse a blank prompt; the exact text stays for comparison.
		if r.Turn.Owner == r.FromMarshal || (strings.TrimSpace(r.Turn.Text) == "") != r.FromMarshal || (t.State != "" && r.Turn.Text != t.Prompt) {
			return false
		}
		if t.State == "" {
			// Borrow the original record for exact comparison until projection.
			t.Prompt, t.FromMarshal = r.Turn.Text, r.FromMarshal
		} else if t.State != ThreadQueued && !(t.State == ThreadRunning && r.State == ThreadInterrupted) {
			return false
		}
		if t.finish(r.State); r.State == ThreadInterrupted {
			t.Cut = CutOffWords(r.CutBy)
		}
		if r.State == ThreadRunning {
			t.StartedAt = recordTime(r)
		}
		return true
	}
	if r.Turn != (chattransport.Turn{}) || r.State != "" {
		return false
	}
	if t.State != ThreadRunning {
		// A process may exit after delivering its terminal result.
		return e.Kind == chattransport.EventExit && (t.State == ThreadComplete || t.State == ThreadFailed || t.State == ThreadInterrupted)
	}
	switch e.Kind {
	case chattransport.EventExit:
		t.finish(ThreadInterrupted)
		t.FinishedAt = recordTime(r)
	case chattransport.EventResult:
		t.figures(r)
		if e.IsError {
			t.finish(ThreadFailed)
			t.Failure = r.Detail
		} else {
			t.finish(ThreadComplete)
		}
	case chattransport.EventError:
		// A diagnostic alone does not end a turn.
		if r.Note != "" {
			t.note(r, out)
		}
	case chattransport.EventTextDelta, chattransport.EventText:
		if !threadID(e.MessageID) || e.IsError || e.Text == "" {
			return false
		}
		// A message that goes on after its earlier part was let go cannot be
		// scanned as a whole.
		t.incomplete = t.incomplete || t.forgotten[e.MessageID]
		i, ok := t.messages[e.MessageID]
		if !ok {
			i = t.insert(len(t.order), out)
			t.messageIDs[i] = strings.Clone(e.MessageID)
			t.messages[t.messageIDs[i]] = i
			if !t.evicted && e.Kind == chattransport.EventTextDelta {
				t.streams[i] = new(strings.Builder)
			}
			t.Blocks[i] = ThreadBlock{ID: r.Seq, Kind: chattransport.EventText, State: ThreadStreaming}
		}
		b := &t.Blocks[i]
		b.ReplyCut = r.ReplyCut
		if e.Kind == chattransport.EventText {
			delete(t.streams, i)
			b.Text = e.Text
			b.State = ThreadComplete
			delete(t.messages, e.MessageID) // a message may contain several final blocks
		} else if stream := t.streams[i]; stream != nil {
			if len(e.Text) > threadScanBytes-stream.Len() {
				t.streams[i] = nil
			} else {
				stream.WriteString(e.Text)
			}
		}
	case chattransport.EventToolUse:
		if !threadID(e.ToolID) || !threadID(e.ToolName) || e.IsError {
			return false
		}
		if _, ok := t.tools[e.ToolID]; ok {
			return false
		}
		if len(t.tools) >= threadToolIDs {
			t.forgetEnded()
			if len(t.tools) >= threadToolIDs {
				return false
			}
		}
		at := len(t.order)
		if pending, ok := t.messages[e.MessageID]; ok {
			at = slices.Index(t.order, pending)
		}
		if t.addQuiet(r, at) {
			return true
		}
		i := t.insert(at, out)
		t.tools[strings.Clone(e.ToolID)] = i
		if i == omittedTool {
			return true
		}
		t.Blocks[i] = ThreadBlock{ID: r.Seq, Kind: chattransport.EventToolUse, State: ThreadRunning, Text: e.ToolName,
			BlockDetail: BlockDetail{Detail: r.Detail, At: recordTime(r)}}
		if r.Note != "" { // a call that is shown as what it means
			t.Blocks[i].Kind, t.Blocks[i].Text, t.Blocks[i].Note = BlockNote, "", r.Note
			if r.Detail == "" {
				t.Blocks[i].Detail = noteWords[r.Note]
			}
		} else if r.Quiet != "" {
			t.startQuiet(i, r)
		}
	case chattransport.EventToolResult:
		i, ok := t.tools[e.ToolID]
		if !ok || i == resolvedOmittedTool {
			return false
		}
		if i == omittedTool {
			t.tools[e.ToolID] = resolvedOmittedTool
			return true
		}
		if t.quiet[i] != nil {
			return t.endQuiet(i, r, out)
		}
		if t.Blocks[i].State != ThreadRunning {
			return false
		}
		t.Blocks[i].ends(r)
		if e.IsError {
			t.Blocks[i].State = ThreadFailed
		} else {
			t.Blocks[i].State = ThreadComplete
		}
	default:
		return false
	}
	return true
}

// Insert in display order first, then fold the middle of the 17 blocks.
// Prefer a nearby settled slot over breaking an open stream's identity.
func (t *turnReplay) insert(at int, out *Thread) int {
	i := len(t.Blocks)
	t.order = slices.Insert(t.order, at, i)
	if i < threadBlocks {
		t.Blocks = append(t.Blocks, ThreadBlock{})
		return i
	}
	out.Truncated = true
	mid := threadBlocks / 2
	cut := mid
search:
	for d := 0; d < mid; d++ {
		for _, pos := range []int{mid - d, mid + d} {
			if pos == at || t.Blocks[t.order[pos]].State != ThreadStreaming {
				cut = pos
				break search
			}
		}
	}
	slot := t.order[cut]
	t.order[at] = slot
	t.order = slices.Delete(t.order, cut, cut+1)
	if cut == at {
		return omittedTool
	}
	t.displace(slot)
	return slot
}

// forgetEnded makes room for more calls of a long turn: a call that has ended
// and has no row of its own needs no correlation any more.
func (t *turnReplay) forgetEnded() {
	for id, i := range t.tools {
		if i == resolvedOmittedTool {
			delete(t.tools, id)
		}
	}
	for _, calls := range t.quiet {
		for _, c := range calls {
			if c.block.State != ThreadRunning {
				delete(t.tools, c.id)
			}
		}
	}
}

// forgetOmitted makes room for one more hidden text: it lets go of the hidden text
// that is farthest from what is shown. A message of which another part is shown
// or kept stays, because its parts are scanned together.
func (t *turnReplay) forgetOmitted() bool {
	parts := make(map[string]int)
	for n, b := range t.Blocks {
		if b.Kind == chattransport.EventText {
			parts[t.messageIDs[n]]++
		}
	}
	for _, o := range t.omitted {
		parts[o.message]++
	}
	mid := len(t.omitted) / 2
	for d := range mid + 1 {
		for _, at := range []int{mid - d, mid + d} {
			if at >= len(t.omitted) || parts[t.omitted[at].message] != 1 {
				continue
			}
			if t.forgotten == nil {
				t.forgotten = make(map[string]bool)
			}
			t.forgotten[t.omitted[at].message] = true
			t.omitted = slices.Delete(t.omitted, at, at+1)
			return true
		}
	}
	return false
}

// Release only the displaced slot. Results for hidden calls still need
// correlation, including rejection of a second result after displacement.
func (t *turnReplay) displace(i int) {
	if b := t.Blocks[i]; b.Kind == chattransport.EventText {
		if b.State != ThreadComplete || len(t.omitted) == threadToolIDs && !t.forgetOmitted() {
			t.incomplete = true
		} else {
			pos := len(t.omitted)
			for pos > 0 && t.omitted[pos-1].block.ID > b.ID {
				pos--
			}
			t.omitted = slices.Insert(t.omitted, pos, threadOmission{b, t.messageIDs[i]})
		}
	}
	delete(t.streams, i)
	delete(t.quiet, i)
	t.messageIDs[i] = ""
	for id, index := range t.messages {
		if index == i {
			delete(t.messages, id)
		}
	}
	for id, index := range t.tools {
		if index == i {
			t.tools[id] = omittedTool
			if t.Blocks[i].State != ThreadRunning {
				t.tools[id] = resolvedOmittedTool
			}
		}
	}
}

func (t *turnReplay) finish(state ThreadState) {
	t.State = state
	for i, b := range t.Blocks {
		if b.State == ThreadStreaming || b.State == ThreadRunning {
			t.Blocks[i].State = ThreadUnavailable
			if state == ThreadInterrupted {
				t.Blocks[i].State = ThreadInterrupted
			}
		}
	}
}
