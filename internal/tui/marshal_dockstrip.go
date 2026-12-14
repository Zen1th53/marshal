package tui

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// dockStrip is what the Board v2 MARSHAL CHAT strip says, taken from one
// frame of the v2 view model: the chat pane's tmux title carries it, since
// the chat itself is a tmux pane the Board cannot draw over. Empty strings
// and a false known mean the collector has not said; that part is left out
// of the title rather than shown as a dash.
type dockStrip struct {
	provider string
	model    string
	effort   string
	known    bool // the chat collector filled the chat's state
	bound    bool
	clear    bool // input clear
	// inputKnown is set once the input box was looked at; until then the
	// strip says nothing about the input.
	inputKnown bool
	stage      string
	answered   int
	failure    string
	// result is the latest result line of a chat-ordered task, shown in the
	// strip until the owner types or the next line replaces it.
	result string
}

// dockStripOf reads the strip's fields out of a v2 frame.
func dockStripOf(b vm.Board) dockStrip {
	s := dockStrip{
		provider: dockTitleText(b.Marshal.Provider),
		model:    dockStripText(marshalModelWords(b.Marshal.Model, b.Marshal.ModelDefault)),
		effort:   dockTitleText(b.Marshal.Effort),
		stage:    dockStripText(b.Chat.Stage),
		answered: b.Chat.Answered,
		failure:  b.Chat.Error,
	}
	if s.stage == "live" || s.stage == "not bound" {
		// The binding mark already says it.
		s.stage = ""
	}
	s.known = b.Chat.Stage != chatCheckingBinding && (b.Chat != (vm.Chat{}) || b.Marshal.ChatBound || b.Marshal.InputClear || len(b.Requests) > 0)
	s.bound = b.Chat.Bound || b.Marshal.ChatBound
	s.inputKnown = b.Chat.InputKnown || b.Marshal.InputKnown
	s.clear = s.inputKnown && (b.Chat.InputClear || b.Marshal.InputClear)
	if s.answered == 0 {
		for _, r := range b.Requests {
			if r.Answer == "allow" || r.Answer == "decline" {
				s.answered++
			}
		}
	}
	return s
}

func (w *Workspace) monitorDockStrip() dockStrip {
	if strip := w.dock.strip.Load(); strip != nil && w.dock.docked.Load() {
		return *strip
	}
	return w.dockStripNow()
}

// dockStripNow is the strip for the chat's title now. It reads the chat,
// so the caller must hold neither w.mu nor dock.mu: the collectors read the
// workspace through GetUIState.
func (w *Workspace) dockStripNow() dockStrip {
	var b vm.Board
	// The strip uses only chat state and the Marshal model. In particular
	// it does not need the run history, manual attempts or decision cards.
	b.Marshal = buildV2Marshal(w.v2MarshalModelIn(boardNow()))
	w.collectV2Chat(&b)
	s := dockStripOf(b)
	s.result = w.chatResultShown()
	return s
}

// noteDockStrip is called with each painted v2 frame: when what the strip
// says has changed, the dock is kicked so the chat's title follows. The kick
// runs on its own goroutine so the paint never waits on dock.mu.
func (w *Workspace) noteDockStrip(b vm.Board) {
	if !w.dock.docked.Load() {
		return
	}
	s := dockStripOf(b)
	// The latest result line is shown in the strip until the owner types.
	s.result = w.chatResultSeen(s.inputKnown, s.clear)
	if old := w.dock.strip.Load(); old != nil && *old == s {
		return
	}
	w.dock.strip.Store(&s)
	go w.kickDock()
}

// dockStripText keeps a free-text field safe for a tmux title: printable,
// no '#' (tmux formats), at most 40 runes, trimmed.
func dockStripText(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= 40 {
			break
		}
		if r == '#' || !unicode.IsPrint(r) {
			continue
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// dockResultText keeps a result line safe for a tmux title: printable, no '#',
// at most 600 runes, trimmed (a failure's reason and the commands after it
// are never clipped here; the strip cuts to its own width).
func dockResultText(s string) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= 600 {
			break
		}
		if r == '#' || !unicode.IsPrint(r) {
			continue
		}
		b.WriteRune(r)
		n++
	}
	return strings.TrimSpace(b.String())
}

// stripClausePrefix is the longest whole clause-prefix of text (cut before a
// "; ", ". ", " — " or " · ") of at most n runes, with no command in what
// goes. "" when no clause boundary leaves a prefix of at least 12 runes.
func stripClausePrefix(text string, n int) string {
	best := ""
	for _, sep := range []string{"; ", ". ", " — ", " · "} {
		for off := 0; ; {
			i := strings.Index(text[off:], sep)
			if i < 0 {
				break
			}
			i += off
			off = i + len(sep)
			head := strings.TrimSpace(text[:i])
			if r := []rune(head); len(r) >= 12 && len(r) <= n && len(head) > len(best) && !strings.Contains(text[i:], "/marshal ") {
				best = head
			}
		}
	}
	return best
}

// resultForms is a result line as it can be shown, longest first: the forms
// the line carries (chatResultFormSep), each made safe for a title.
func resultForms(text string) []string {
	var forms []string
	for _, f := range strings.Split(text, chatResultFormSep) {
		if f = dockResultText(f); f != "" {
			forms = append(forms, f)
		}
	}
	return forms
}

// The parts of the strip that give way, in the order they go.
const (
	stripTail     = iota // "  F11 Board"
	stripAnswered        // "3 requests answered"
	stripInput           // "input clear"
	stripStage           // "│ stage tasks · 6m"
	stripLabel           // "bound to run "
	stripProvider        // "claude" after the glyph
	stripEffort          // "· medium"
	stripSwitch          // " switch" after [m]
	stripModel           // "· opus-5.5"
	stripBrand           // "MARSHAL CHAT"
	stripBound           // "● live"
	stripParts
)

// dockStripTitle lays the chat's title out as the v2 strip:
//
//	MARSHAL CHAT  ✳ claude · opus-5.5 · medium  │ bound to run ● live  │ stage tasks · 6m    3 requests answered · input clear   [m] switch  F11 Board
//
// A part with nothing to say is left out. Too wide, the parts give way from
// the right in the order of the strip* constants ("F11 Board", the requests
// answered, input clear, the stage, the "bound to run" label, the provider
// name, the effort, " switch", the model name, the brand, the binding); then
// the most important of those that went come back while they still fit. The
// glyph and [m] are never dropped; tmux cuts what is still too wide, and the
// title is always one row.
func dockStripTitle(s dockStrip, unicode bool, width int, pad bool) (string, int) {
	if s.stage == "failed" {
		return " MARSHAL CHAT · Failed · Enter on Board to retry · " + s.failure, -1
	}
	sep, bar, live, unbound := " · ", "│", "●", "○"
	if !unicode {
		sep, bar, live, unbound = " . ", "|", "*", "o"
	}
	fix := func(t string) string {
		if !unicode {
			t = strings.ReplaceAll(t, "·", ".")
		}
		return t
	}
	name := s.provider
	if name == "" {
		name = "chat"
	}
	glyph := providerGlyph(name, unicode)
	provider, model, effort, stage := name, fix(s.model), s.effort, fix(s.stage)
	if glyph == "" {
		// The provider name is the only mark there is; it stays.
		glyph, provider = name, ""
	}
	answered := ""
	if s.answered > 0 {
		answered = strconv.Itoa(s.answered) + " requests answered"
		if s.answered == 1 {
			answered = "1 request answered"
		}
	}
	forms := resultForms(s.result)
	result := ""
	if len(forms) > 0 {
		result = forms[0]
	}
	input := ""
	if s.inputKnown {
		input = "input waiting"
		if s.clear {
			input = "input clear"
		}
	}
	var off [stripParts]bool
	use := func(k int, v string) string {
		if off[k] {
			return ""
		}
		return v
	}
	build := func() (string, int) {
		head := " "
		if !off[stripBrand] {
			head = " MARSHAL CHAT  "
		}
		head += glyph
		first := true
		for _, p := range []string{use(stripProvider, provider), use(stripModel, model), use(stripEffort, effort)} {
			if p == "" {
				continue
			}
			if first {
				head += " " + p
			} else {
				head += sep + p
			}
			first = false
		}
		if s.known && !off[stripBound] {
			mark := live + " live"
			if !s.bound {
				mark = unbound + " not bound"
			}
			if off[stripLabel] {
				head += "  " + mark
			} else {
				head += "  " + bar + " bound to run " + mark
			}
		}
		if st := use(stripStage, stage); st != "" {
			head += "  " + bar + " stage " + st
		}
		// The result line never gives way whole; it is cut to fit below.
		if result != "" {
			head += "  " + bar + " " + result
		}
		info := use(stripAnswered, answered)
		if in := use(stripInput, input); in != "" {
			if info != "" {
				info += sep
			}
			info += in
		}
		keys := "[m]" + use(stripSwitch, " switch") + use(stripTail, "  F11 Board") + " "
		right := keys
		if info != "" {
			right = info + "   " + keys
		}
		gap := 4
		if pad && width > 0 {
			gap = max(2, width-dockMarkerW-VisibleLen(head)-VisibleLen(right))
		}
		at := VisibleLen(head) + gap + VisibleLen(right) - VisibleLen(keys)
		return head + strings.Repeat(" ", gap) + right, at
	}
	title, at := build()
	if width <= 0 {
		return title, at
	}
	avail := width - dockMarkerW
	fits := func() bool {
		t, _ := build()
		return VisibleLen(t) <= avail
	}
	// cut shortens the result line to at most n runes. A line with a command
	// in it first gives up its words and keeps the command whole ("Next:
	// /marshal merge a, then /marshal merge b"); only a line with no command
	// is cut with an ellipsis.
	// An ellipsis cut lands on the shortest form (the one with the advice gone),
	// never inside the advice.
	full := []rune(result)
	if len(forms) > 1 {
		full = []rune(forms[len(forms)-1])
	}
	cut := func(n int) {
		for _, f := range forms {
			if len([]rune(f)) <= n {
				result = f
				return
			}
		}
		if last := forms[len(forms)-1]; strings.Contains(last, "/marshal ") {
			// Never cut the command: tmux cuts the title only when even this
			// cannot fit.
			result = last
			return
		}
		if n >= len(full) {
			result = string(full)
			return
		}
		n = max(n, 8)
		if n >= len(full) {
			result = string(full)
			return
		}
		// "task: reason" with no clause to give up: the front of the reason
		// goes (a file frame, a test name), its end stays, since a failure's
		// last words are what it asserts ("AssertionError: 2 != 3").
		if id, reason, ok := strings.Cut(string(full), ": "); ok && len(forms) > 1 && id != "" && !strings.ContainsAny(id, " ") && len([]rune(id)) <= 24 && !strings.Contains(reason, "/marshal ") {
			dots := "…"
			if !unicode {
				dots = "..."
			}
			rr := []rune(reason)
			keep := n - len([]rune(id)) - 2 - len([]rune(dots))
			if keep >= 8 && keep < len(rr) {
				tail := string(rr[len(rr)-keep:])
				if rr[len(rr)-keep-1] != ' ' {
					if i := strings.IndexByte(tail, ' '); i >= 0 {
						tail = tail[i+1:]
					}
				}
				result = id + ": " + dots + tail
				return
			}
		}
		// The prose gives up whole clauses first ("…; it reaches your branch
		// when…" goes), so the line still reads as a sentence.
		if clause := stripClausePrefix(string(full), n); clause != "" {
			result = clause
			return
		}
		// Else it is cut at a word, never in the middle of one.
		cutAt := n - 1
		if !unicode {
			cutAt = n - 3
		}
		head := string(full[:cutAt])
		if full[cutAt] != ' ' {
			if i := strings.LastIndexByte(head, ' '); i > 0 {
				head = head[:i]
			}
		}
		result = strings.TrimRight(strings.TrimSpace(head), ",;:") + "…"
		if !unicode {
			result = strings.TrimRight(strings.TrimSpace(head), ",;:") + "..."
		}
	}
	if result != "" && len(forms) > 0 {
		// The longest whole form that fits once the other parts have given way
		// is kept; the parts then come back as far as they still fit. No form
		// is cut here: an ellipsis is the last resort, below.
		for k := range off {
			off[k] = true
		}
		chosen := false
		for _, f := range forms {
			result = f
			if fits() {
				chosen = true
				break
			}
		}
		for k := range off {
			off[k] = false
		}
		if !chosen {
			result = forms[len(forms)-1]
		}
	}
	var gone []int
	for k := 0; k < stripParts && !fits(); k++ {
		off[k] = true
		gone = append(gone, k)
	}
	for i := len(gone) - 1; i >= 0; i-- {
		off[gone[i]] = false
		if !fits() {
			off[gone[i]] = true
		}
	}
	// Still too wide with everything else gone: the result line gives up its
	// own tail, never all of itself.
	for n := len(result); result != "" && !fits() && n > 8; n -= 4 {
		cut(n)
	}
	return build()
}
