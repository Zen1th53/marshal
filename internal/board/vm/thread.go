package vm

import (
	"regexp"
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
	SessionID string
	Seq       uint64
	Turn      chattransport.Turn
	State     ThreadState
	Event     chattransport.Event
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
// eviction of older turns, omitted trailing blocks or clipped text.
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
	Blocks []ThreadBlock
}

// ThreadBlock.ID is the first observation's sequence within this session.
// Kind is EventText (including streaming text) or EventToolUse. Tool blocks
// expose only the name and outcome. Arguments, output, duration and provider
// diagnostics have no display-safe source here.
type ThreadBlock struct {
	ID    uint64
	Kind  chattransport.EventKind
	State ThreadState
	Text  string
}

const (
	threadTurns   = 16
	threadBlocks  = 16
	threadBytes   = 4096
	threadIDBytes = 128

	// Keep extra context for detection, never publish a partially scanned value.
	threadScanBytes     = 8 * threadBytes
	threadReplayTurns   = 4 * threadTurns
	threadToolIDs       = 4 * threadBlocks
	omittedTool         = -1
	resolvedOmittedTool = -2
)

type turnReplay struct {
	ThreadTurn
	messageIDs [threadBlocks]string // retained after a final closes its stream
	messages   map[string]int
	tools      map[string]int
	streams    map[int]*strings.Builder // nil entry means provisional overflow
	order      []int                    // display order, independent of replay indices
	evicted    bool
}

// ProjectThread consumes a single session's ordered replay starting at 1.
// Replays must retain original sequence numbers, including for identical
// adjacent deltas. Rebuild from the source after a gap. No replay can be
// inferred from a last answer. Callers must apply their known-secret policy
// before display. Native session metadata does not identify a host session.
// Display eviction preserves active correlation up to threadReplayTurns.
// Excess active turns or tool IDs require resync. Terminal IDs outside the
// replay window and arbitrary incomplete credential fragments cannot be inferred.
func ProjectThread(records []ThreadRecord) Thread {
	var out Thread
	if len(records) == 0 || !threadID(records[0].SessionID) {
		return out
	}
	turns := make(map[string]*turnReplay)
	var order []*turnReplay
	var last uint64
replay:
	for _, r := range records {
		if r.SessionID != records[0].SessionID || r.Seq == 0 || r.Seq > last+1 {
			out.Resync = true
			break
		}
		if r.Seq <= last {
			continue
		}
		last = r.Seq
		if r.Turn == (chattransport.Turn{}) && r.State == "" {
			if r.Event.Kind == chattransport.EventSession {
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
			}
		}
		if !t.apply(r, &out) {
			out.Resync = true
			break
		}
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
		t.Prompt = out.display(t.Prompt, "")
		var blocks []ThreadBlock
		groups := make(map[string][]int)
		for _, i := range t.order {
			b := t.Blocks[i]
			if stream, pending := t.streams[i]; pending {
				if stream == nil {
					out.Truncated = true
					b.Text = redaction.Marker
				} else {
					b.Text = stream.String()
				}
			}
			if b.Kind == chattransport.EventText {
				id := t.messageIDs[i]
				groups[id] = append(groups[id], len(blocks))
			} else {
				b.Text = out.display(b.Text, "")
			}
			blocks = append(blocks, b)
		}
		for _, indices := range groups {
			out.displayMessage(blocks, indices)
		}
		t.Blocks = blocks
		out.Turns = append(out.Turns, t.ThreadTurn)
	}
	out.Available = len(order) > 0
	return out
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
	var raw strings.Builder
	offsets := []int{0}
	for _, i := range indices {
		s := blocks[i].Text
		if len(s) > threadScanBytes || !utf8.ValidString(s) {
			out.Truncated = true
			for _, j := range indices {
				blocks[j].Text = redaction.Marker
			}
			return
		}
		if raw.Len() > 0 {
			raw.WriteByte(0) // a block edge is also a possible word boundary
		}
		part := threadCSI.ReplaceAllString(s, "\x00")
		raw.WriteString(part)
		offsets = append(offsets, offsets[len(offsets)-1]+len(redaction.StripDiagnosticControls(part)))
	}
	text := redaction.StripDiagnosticControls(raw.String())
	marks := threadScan(text)
	marks.boundaries(raw.String(), text)
	if threadProtocolExcerpt(text) || constitution.ContainsMarshalProtocol(text) {
		marks.hide(0, len(text), threadSecretMark)
	}
	for n, i := range indices {
		b := &blocks[i]
		b.Text = out.displayMarked(b.Text, b.State, marks[offsets[n]:offsets[n+1]])
	}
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

func threadMaskAddress(address string) string {
	if masked := usage.MaskEmail(address); masked != "" {
		return masked
	}
	return redaction.Marker
}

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
var threadFlagHead = regexp.MustCompile(`(?i)(?:^|[\s"'\x60(\[{=,:;|&])` + threadFlag + `(?:=|[ \t]+)` + threadContinuation)
var threadAssignment = regexp.MustCompile(`(?i)\b(?:` + threadSecretName + `|(?:set-)?cookie)["']?\s*[:=]\s*` + threadContinuation)
var threadShellWord = regexp.MustCompile(`(?s)^(?:` + threadQuotedValue + `|[^\s"'\\;]|\\.)+`)
var threadStructuredValue = regexp.MustCompile(`(?s)^(?:` + threadQuotedValue + `|[^\s,}\]"'{\[]+)`)
var threadDouble = regexp.MustCompile(`(?s)` + threadDoubleValue)
var threadLiteral = regexp.MustCompile(`(?s)` + threadQuotedValue)
var threadKey = regexp.MustCompile(`(?is)-----BEGIN[ A-Z0-9_-]* PRIVATE KEY-----.*?(?:-----END[ A-Z0-9_-]* PRIVATE KEY-----|$)`)

// A byte belongs to the union of all matches. In particular a token inside
// a key body must never alter the input seen by the enclosure detector.
type threadMarks []byte

const (
	threadSecretMark byte = iota + 1
	threadFlagMark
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
		if m[i] == threadFlagMark {
			out.WriteString("[redacted]")
		} else {
			out.WriteString(redaction.Marker)
		}
		for i < len(m) && m[i] != 0 {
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
	m := make(threadMarks, len(s))
	for _, re := range []*regexp.Regexp{threadKey, threadAuthorization, threadCookie, threadToken, threadQuery, threadUserinfo} {
		for _, p := range re.FindAllStringIndex(s, -1) {
			m.hide(p[0], p[1], threadSecretMark)
		}
	}
	for _, p := range threadBearer.FindAllStringIndex(s, -1) {
		if threadSensitiveBearer(s[p[0]:p[1]], p[1] == len(s)) {
			m.hide(p[0], p[1], threadSecretMark)
		}
	}
	m.arguments(s)
	return m
}

// Locate string delimiters before reading shell words. Decode one JSON
// layer even for a cut command string, keeping byte offsets for the original
// spelling. The raw and decoded scans contribute to the same mask.
func (m threadMarks) arguments(s string) {
	if !strings.ContainsAny(s, "-=:") {
		return
	}
	for _, p := range threadArrayFlag.FindAllStringSubmatchIndex(s, -1) {
		m.hide(p[3], p[1], threadFlagMark)
	}
	literals := threadLiteral.FindAllStringIndex(s, -1)
	m.words(s, literals)
	if !strings.Contains(s, `\`) {
		return
	}
	for _, p := range threadDouble.FindAllStringIndex(s, -1) {
		start := p[0] + 1
		lit := s[start:p[1]]
		if !strings.Contains(lit, `\`) || !strings.ContainsAny(lit, "-=:") {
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
		inner := make(threadMarks, len(value))
		inner.words(value, threadLiteral.FindAllStringIndex(value, -1))
		for i, kind := range inner {
			if kind != 0 {
				m.hide(offsets[i], offsets[i+1], kind)
			}
		}
	}
}

// Each pass advances past the complete word, even on malformed input.
// A closing outer quote is never the start of a new quoted suffix.
func (m threadMarks) words(s string, literals [][]int) {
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
				continue
			}
			matcher := threadShellWord
			if head == threadAssignment && strings.ContainsAny(s[a:b], `"'`) {
				matcher = threadStructuredValue
			}
			if tight {
				end = limit
			} else if word := matcher.FindStringIndex(s[b:limit]); word != nil {
				end = b + word[1]
			} else {
				continue
			}
			if head == threadFlagHead {
				m.hide(b, end, threadFlagMark)
			} else if a == 0 || s[a-1] != '-' {
				m.hide(a, end, threadSecretMark)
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

// Cookie and Set-Cookie values are session credentials from the first
// character; the shared detector waits for eight.
var threadCookie = regexp.MustCompile(`(?i)\b(?:set-)?cookie\s*:\s*[^\s][^\r\n]*`)

// Include unfinished domains so a split after @ cannot expose the local
// part while the ordinary email detector waits for the top-level domain.
var threadEmail = regexp.MustCompile(`[\pL\pN._%+-]+@(?:[\pL\pN-]+(?:\.[\pL\pN-]+)*)?`)

// A recognizable prefix remains sensitive after punctuation or prose
// arrives. Consume the entire token, including any trailing hyphen.
var threadToken = regexp.MustCompile(`(?i:\b(?:gh[pousr]|github_pat)_[0-9a-z_]*|\bsk-[0-9a-z_-]*|\bxox[baprs]-[0-9a-z-]*|\bya29\.[0-9a-z_-]*|\bAIza[0-9a-z_-]*)|\b(?:AKIA|ABIA|ACCA|ASIA)[0-9A-Z]*|\beyJ[0-9A-Za-z_-]*(?:\.[0-9A-Za-z_-]*){0,2}`)

func threadUnfinishedKey(s string, partial bool) bool {
	// A private key block without a complete END line may still be arriving,
	// and the shared detector leaves a short last body line visible.
	lower := strings.ToLower(s)
	begin := strings.LastIndex(lower, "-----begin")
	if begin < 0 {
		return false
	}
	tail := lower[begin:]
	return (partial || strings.Contains(tail, " private key-----")) && !threadBlockEnd.MatchString(tail)
}

var threadBlockEnd = regexp.MustCompile(`(?i)-----END[ A-Z0-9_-]* PRIVATE KEY-----`)

// Excerpts of both private protocols, the Manual one included, compared with
// whitespace collapsed so a re-wrapped or indented echo is still recognized.
// HideMarshalProtocol only knows the Marshal protocol's long lines.
var threadProtocolLines = func() []string {
	var lines []string
	for _, load := range []func() (string, error){constitution.MarshalProtocol, constitution.ManualPlanningProtocol} {
		text, err := load()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(text, "\n") {
			if line = threadSpaces(line); len(line) >= threadProtocolLine {
				lines = append(lines, line)
			}
		}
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
		if strings.Contains(flat, line[:threadProtocolPrefix]) {
			return true
		}
	}
	return false
}

func threadProse(s string, partial bool, marks threadMarks) (string, threadMarks) {
	const prefix = "MARSHAL_PROPOSAL"
	lines := strings.Split(s, "\n")
	keep := lines[:0]
	kept := marks[:0]
	pos := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, prefix) &&
			!(partial && i == len(lines)-1 && trimmed != "" && strings.HasPrefix(prefix, trimmed)) {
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
var threadStart = regexp.MustCompile(`(?i)^(?:marshal_|passw|passph|authorization|auth|cookie|set-cookie|bearer|secret|credentials?|token|key|api|access|refresh|private|client|gh[pousr]_|github_pat_|sk-|xox[baprs]-|ya29\.|AIza|AKIA|ABIA|ACCA|ASIA|eyJ|--)`)

func (m threadMarks) boundaries(raw, clean string) {
	var out strings.Builder
	var inserted []int
	pos, last := 0, 0
	for _, r := range raw {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
			if pos > last && threadStart.MatchString(clean[pos:min(len(clean), pos+32)]) {
				out.WriteString(clean[last:pos])
				inserted = append(inserted, out.Len())
				out.WriteByte(' ')
				last = pos
			}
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

func (out *Thread) display(s string, proseState ThreadState) string {
	return out.displayMarked(s, proseState, nil)
}

func (out *Thread) displayMarked(s string, proseState ThreadState, marks threadMarks) string {
	if len(s) > threadScanBytes || !utf8.ValidString(s) {
		out.Truncated = true
		return redaction.Marker
	}
	raw := threadCSI.ReplaceAllString(s, "\x00")
	clean := redaction.StripDiagnosticControls(raw)
	if clean != s {
		if marks == nil {
			marks = make(threadMarks, len(clean))
		}
		marks.boundaries(raw, clean)
	}
	safe := threadScrub(clean, proseState, marks)
	if clean != s {
		// A removed control can either join a split credential or erase
		// the word boundary before one. Check both readings independently.
		separated := strings.Map(func(r rune) rune {
			if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r)) {
				return ' '
			}
			return r
		}, raw)
		baseline := separated
		if proseState != "" {
			baseline, _ = threadProse(separated, proseState != ThreadComplete, nil)
		}
		if other := threadScrub(separated, proseState, nil); other != baseline && other != safe {
			return redaction.Marker
		}
	}
	// Controls still consume the original byte budget.
	if len(s) > threadBytes && safe == clean && !threadCSI.MatchString(s) {
		return redaction.StripDiagnosticControls(out.prefix(s))
	}
	return out.prefix(safe)
}

func threadScrub(safe string, proseState ThreadState, marks threadMarks) string {
	partial := proseState != "" && proseState != ThreadComplete
	if proseState != "" {
		safe, marks = threadProse(safe, partial, marks)
	}
	tail := strings.TrimSpace(safe)
	protocol := strings.LastIndex(tail, "MARSHAL P")
	if threadPendingPassword(tail) || threadUnfinishedKey(safe, partial) ||
		(protocol >= 0 && strings.HasPrefix("MARSHAL PROTOCOL", tail[protocol:])) || threadProtocolExcerpt(safe) {
		return redaction.Marker
	}
	if constitution.ContainsMarshalProtocol(safe) {
		return redaction.Marker
	}
	local := threadScan(safe)
	for i, kind := range marks {
		if kind != 0 {
			local[i] = kind
		}
	}
	safe = local.render(safe)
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

func (out *Thread) prefix(s string) string {
	if len(s) > threadBytes {
		out.Truncated = true
		s = s[:threadBytes]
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
		if !r.Turn.Owner || strings.TrimSpace(r.Turn.Text) == "" || (t.State != "" && r.Turn.Text != t.Prompt) {
			return false
		}
		if t.State == "" {
			// Borrow the original record for exact comparison until projection.
			t.Prompt = r.Turn.Text
		} else if t.State != ThreadQueued && !(t.State == ThreadRunning && r.State == ThreadInterrupted) {
			return false
		}
		t.finish(r.State)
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
	case chattransport.EventResult:
		if e.IsError {
			t.finish(ThreadFailed)
		} else {
			t.finish(ThreadComplete)
		}
	case chattransport.EventError:
		// A diagnostic alone does not end a turn.
	case chattransport.EventTextDelta, chattransport.EventText:
		if !threadID(e.MessageID) || e.IsError || e.Text == "" {
			return false
		}
		i, ok := t.messages[e.MessageID]
		if !ok {
			if len(t.Blocks) == threadBlocks {
				out.Truncated = true
				return true
			}
			i = len(t.Blocks)
			t.messageIDs[i] = strings.Clone(e.MessageID)
			t.messages[t.messageIDs[i]] = i
			t.order = append(t.order, i)
			if !t.evicted && e.Kind == chattransport.EventTextDelta {
				t.streams[i] = new(strings.Builder)
			}
			t.Blocks = append(t.Blocks, ThreadBlock{ID: r.Seq, Kind: chattransport.EventText, State: ThreadStreaming})
		}
		b := &t.Blocks[i]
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
		if _, ok := t.tools[e.ToolID]; ok || len(t.tools) == threadToolIDs {
			return false
		}
		// Determine display order before enforcing the bound. A tool
		// preceding provisional text may displace the last visible block.
		at := len(t.order)
		if pending, ok := t.messages[e.MessageID]; ok {
			at = slices.Index(t.order, pending)
		}
		i := len(t.Blocks)
		if i == threadBlocks {
			out.Truncated = true
			if at == threadBlocks {
				t.tools[strings.Clone(e.ToolID)] = omittedTool
				return true
			}
			i = t.order[threadBlocks-1]
			t.order = t.order[:threadBlocks-1]
			t.displace(i)
		} else {
			t.Blocks = append(t.Blocks, ThreadBlock{})
		}
		t.order = slices.Insert(t.order, at, i)
		t.tools[strings.Clone(e.ToolID)] = i
		t.Blocks[i] = ThreadBlock{ID: r.Seq, Kind: chattransport.EventToolUse, State: ThreadRunning, Text: e.ToolName}
	case chattransport.EventToolResult:
		i, ok := t.tools[e.ToolID]
		if !ok || i == resolvedOmittedTool {
			return false
		}
		if i == omittedTool {
			t.tools[e.ToolID] = resolvedOmittedTool
			return true
		}
		if t.Blocks[i].State != ThreadRunning {
			return false
		}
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

// Release only the displaced slot. Results for hidden calls still need
// correlation, including rejection of a second result after displacement.
func (t *turnReplay) displace(i int) {
	delete(t.streams, i)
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
