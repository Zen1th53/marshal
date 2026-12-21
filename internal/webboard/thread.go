package webboard

import (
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

// threadForFrame requires the session authorized for this board and the
// session of the replay passed to vm.ProjectThread. The caller must supply
// the workspace secret list (explicitly empty if checked and none known).
// There is no live source yet. Never derive either identity from chat text.
func (s *Server) threadForFrame(authorized, source string, snapshot vm.Thread, known []string) *Thread {
	if len(s.actKey) == 0 || known == nil || authorized != source || !threadIdentity(source) {
		return nil
	}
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
			Prompt: out.display(t.Prompt, known, snapshot.Truncated),
			Blocks: []ThreadBlock{},
		}
		blocks := make(map[uint64]bool)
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
			row.Blocks = append(row.Blocks, ThreadBlock{
				ID:    s.threadKey(source, t.ID, strconv.FormatUint(b.ID, 10)),
				Kind:  string(b.Kind),
				State: threadState(b.State, b.Kind, out.Resync || row.State != "running"),
				Text:  out.display(b.Text, known, b.Kind == chattransport.EventText && (snapshot.Truncated || b.State != vm.ThreadComplete)),
			})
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
			kind == chattransport.EventToolUse && state == vm.ThreadRunning) {
			return string(state)
		}
	}
	return string(vm.ThreadUnavailable)
}

// Private masks a home directory but leaves its descendants visible.
// Withhold path-bearing tokens, including relative and Windows paths.
var threadPath = regexp.MustCompile(`[^\s/\\]*[/\\]\S*`)

func (out *Thread) display(text string, known []string, partial bool) string {
	// Reject oversized inputs before scanning. ProjectThread already caps
	// each field, so an oversized value did not come from that projection.
	if len(text) > 4096 || !utf8.ValidString(text) {
		out.Truncated = true
		return ""
	}
	text = constitution.HideMarshalProtocol(redaction.StripDiagnosticControls(text))
	text = redaction.RedactContent(text, known)
	// A delta or a VM byte cap may stop in the middle of a known value.
	// Withhold that suffix until the next authoritative snapshot.
	if partial {
		cut := 0
		for _, secret := range known {
			for n := min(len(text), len(secret)-1); n > cut; n-- {
				if strings.HasSuffix(text, secret[:n]) {
					cut = n
					break
				}
			}
		}
		if cut > 0 {
			text = text[:len(text)-cut] + redaction.Marker
		}
	}
	text = redaction.Private(text)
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
