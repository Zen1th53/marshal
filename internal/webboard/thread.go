package webboard

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/constitution"
	"github.com/Zen1th53/marshal/internal/redaction"
)

// Thread is an ordered display snapshot. IDs are UI keys only.
type Thread struct {
	Available bool         `json:"available"`
	Resync    bool         `json:"resync"`
	Truncated bool         `json:"truncated"`
	Turns     []ThreadTurn `json:"turns"`
}

type ThreadTurn struct {
	ID     string        `json:"id"`
	State  string        `json:"state"`
	Prompt string        `json:"prompt"`
	Blocks []ThreadBlock `json:"blocks"`
}

type ThreadBlock struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	State string `json:"state"`
	Text  string `json:"text"`
}

const (
	threadIdentityLimit = 1024
	threadContextBytes  = 32 * 1024 // match the projection's detection budget
)

// threadForFrame requires an authorized host session and its original replay.
// A projected snapshot alone has lost the provider IDs that prose may echo.
// Supply a non-nil workspace secret list, even when checked and empty.
func (s *Server) threadForFrame(authorized string, records []vm.ThreadRecord, known []string) *Thread {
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
	return s.mapThread(authorized, snapshot, known, private, threadFinals(snapshot, records))
}

// A projected placeholder can erase an opening quote or part of a header.
// Keep references only for visible final text, for detection only. A final
// replacing deltas retains the sequence of the first delta.
func threadFinals(snapshot vm.Thread, records []vm.ThreadRecord) map[uint64]string {
	finals := make(map[uint64]string)
	for _, turn := range snapshot.Turns {
		for _, b := range turn.Blocks {
			if b.Kind == chattransport.EventText && b.State == vm.ThreadComplete {
				finals[b.ID] = ""
			}
		}
	}
	type message struct{ turn, id string }
	pending := make(map[message]uint64)
	var last uint64
	for _, r := range records {
		if r.Seq <= last {
			continue
		}
		if r.Seq != last+1 {
			break
		}
		last = r.Seq
		e := r.Event
		key := message{e.TurnID, e.MessageID}
		if _, visible := finals[r.Seq]; visible {
			pending[key] = r.Seq
		}
		if id, ok := pending[key]; ok && e.Kind == chattransport.EventText {
			finals[id] = e.Text
			delete(pending, key)
		}
	}
	return finals
}

// mapThread consumes only the verified projection and its full masking policy.
func (s *Server) mapThread(source string, snapshot vm.Thread, secrets, identities []string, finals map[uint64]string) *Thread {
	known := append([]string{source}, identities...)
	known = append(known, secrets...)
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
		row := ThreadTurn{
			ID:     s.threadKey(source, t.ID, ""),
			State:  threadState(t.State, "", out.Resync),
			Prompt: out.display(maskThreadText(redaction.Private(out.normalize(t.Prompt)), known, snapshot.Truncated), secrets),
			Blocks: []ThreadBlock{},
		}
		blocks := make(map[uint64]bool)
		var originals []string
		for i, b := range t.Blocks {
			if i == 16 {
				out.Truncated = true
				break
			}
			if b.ID == 0 || blocks[b.ID] || (b.Kind != chattransport.EventText && b.Kind != chattransport.EventToolUse) {
				out.Truncated = true
				continue
			}
			blocks[b.ID] = true
			originals = append(originals, finals[b.ID])
			row.Blocks = append(row.Blocks, ThreadBlock{
				ID:    s.threadKey(source, t.ID, strconv.FormatUint(b.ID, 10)),
				Kind:  string(b.Kind),
				State: threadState(b.State, b.Kind, out.Resync || row.State != "running"),
				Text:  out.normalize(b.Text),
			})
		}
		row.maskBlocks(out, known, secrets, originals)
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
			kind == chattransport.EventToolUse && state == vm.ThreadRunning) {
			return string(state)
		}
	}
	return string(vm.ThreadUnavailable)
}

// Private masks a home directory but leaves its descendants visible.
// Withhold path-bearing tokens, including relative and Windows paths.
var threadQuotedPath = regexp.MustCompile(`"[^"]*[/\\][^"]*(?:"|$)|'[^']*[/\\][^']*(?:'|$)|` +
	"`[^`]*[/\\\\][^`]*(?:`|$)")
var threadPath = regexp.MustCompile(`[^\s/\\]*[/\\]\S*`)

// Mask joined values at their original offsets, including partial links.
// A projected row can already end in a replacement marker when only the
// first part of a credential was visible to the projection.
var threadCredentials = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])--?(?:[a-z0-9]+[-_])*` +
		`(?:token|e[-_]?mail|password|passwd|passphrase|secret|api[-_]?key|access[-_]?key|private[-_]?key|auth|credentials?|cookie|bearer)` +
		`(?:[-_][a-z0-9]+)*(?:\s*=\s*|\s+)("(?:[^"\\]|\\.)*"?|'[^']*'?|(?:\\.|\S)+)`),
	regexp.MustCompile(`(?i)\bauthorization\s*:\s*(?:basic|bearer)\s+([^\s,;]+)`),
	regexp.MustCompile(`\?t=(…?[A-Za-z0-9_-]+)`),
	regexp.MustCompile(regexp.QuoteMeta(redaction.Marker) + `([^\s,;]+)`),
}

func (out *Thread) normalize(text string) string {
	// Reject oversized inputs before scanning. ProjectThread already caps
	// each field, so an oversized value did not come from that projection.
	if len(text) > 4096 || !utf8.ValidString(text) {
		out.Truncated = true
		return ""
	}
	return constitution.HideMarshalProtocol(redaction.StripDiagnosticControls(text))
}

// Scan before Private can shorten a quoted flag value in the first
// row and lose the delimiter needed to recognize its continuation.
func (row *ThreadTurn) maskCredentials(known, originals []string) {
	var stream strings.Builder
	for _, b := range row.Blocks {
		if b.Kind == string(chattransport.EventText) {
			stream.WriteString(b.Text)
		}
	}
	text := stream.String()
	var masked []byte
	scan := func(left string, offset int) {
		input := left + text[offset:]
		boundary := len(left)
		for _, pattern := range threadCredentials {
			for _, span := range pattern.FindAllStringSubmatchIndex(input, -1) {
				if boundary != 0 && span[0] >= boundary {
					break
				}
				if span[3] <= boundary {
					continue
				}
				if masked == nil {
					masked = []byte(text)
				}
				start := max(span[2], boundary) - boundary
				end := span[3] - boundary
				clear(masked[offset+start : offset+end])
			}
		}
	}
	scan("", 0)
	// Recheck changed boundaries against the original left side. Only
	// offsets in the projected suffix may be masked, never copy source
	// bytes into a display row.
	offset := 0
	for i, b := range row.Blocks {
		if b.Kind != string(chattransport.EventText) {
			continue
		}
		offset += len(b.Text)
		left := originals[i]
		if left == "" || left == b.Text || offset == len(text) {
			continue
		}
		if len(left) > threadContextBytes || !utf8.ValidString(left) {
			if masked == nil {
				masked = []byte(text)
			}
			clear(masked[offset:])
			break
		}
		scan(redaction.StripDiagnosticControls(left), offset)
	}
	if masked == nil {
		return
	}
	// Preserve the full extent of overlapping identities, secrets and
	// paths before credential masking breaks their literal matches.
	for _, span := range threadMask.FindAllIndex(maskThreadText(text, known, false), -1) {
		part := masked[span[0]:span[1]]
		if bytes.IndexByte(part, 0) >= 0 {
			clear(part)
		}
	}
	for i := range row.Blocks {
		b := &row.Blocks[i]
		if b.Kind == string(chattransport.EventText) {
			n := len(b.Text)
			b.Text = string(masked[:n])
			masked = masked[n:]
		}
	}
}

// A message can span multiple final blocks, even around a tool call. Scan
// the text as one stream, then mask in place at the original byte offsets
// so replay and streaming keep the same rows. Controls were removed by normalize.
func (row *ThreadTurn) maskBlocks(out *Thread, known, secrets, originals []string) {
	row.maskCredentials(known, originals)
	var stream strings.Builder
	for i := range row.Blocks {
		b := &row.Blocks[i]
		b.Text = redaction.Private(b.Text)
		if b.Kind == string(chattransport.EventText) {
			stream.WriteString(b.Text)
		}
	}
	partial := out.Truncated || out.Resync || row.State != string(vm.ThreadComplete)
	masked := maskThreadText(stream.String(), known, partial)
	for i := range row.Blocks {
		b := &row.Blocks[i]
		if b.Kind == string(chattransport.EventToolUse) {
			b.Text = out.display(maskThreadText(b.Text, known, false), secrets)
			continue
		}
		n := len(b.Text)
		if out.Truncated || b.State != string(vm.ThreadComplete) {
			clear(masked[n-threadSuffix(b.Text, known) : n])
		}
		b.Text = out.display(masked[:n], secrets)
		masked = masked[n:]
	}
}

// Match against the original text so one replacement cannot hide part of
// an overlapping value. NUL marks withheld bytes until display splits rows.
func maskThreadText(text string, known []string, partial bool) []byte {
	masked := []byte(text)
	for _, value := range known {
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
	for _, span := range threadQuotedPath.FindAllStringIndex(text, -1) {
		clear(masked[span[0]:span[1]])
	}
	for _, span := range threadPath.FindAllStringIndex(text, -1) {
		if text[span[0]:span[1]] != "/marshal" {
			clear(masked[span[0]:span[1]])
		}
	}
	return masked
}

var threadMask = regexp.MustCompile("\x00+")

// A delta, final block or byte cap can end inside a known value.
func threadSuffix(text string, known []string) int {
	cut := 0
	for _, secret := range known {
		for n := min(len(text), len(secret)-1); n > cut; n-- {
			if strings.HasSuffix(text, secret[:n]) {
				cut = n
				break
			}
		}
	}
	return cut
}

func (out *Thread) display(masked []byte, secrets []string) string {
	text := threadMask.ReplaceAllString(string(masked), redaction.Marker)
	text = redaction.RedactContent(text, secrets)
	text = threadPath.ReplaceAllStringFunc(text, func(token string) string {
		if token == "/marshal" {
			return token
		}
		return redaction.Marker
	})
	if len(text) > 4096 {
		out.Truncated = true
		text = strings.ToValidUTF8(text[:4096], "")
	}
	return text
}
