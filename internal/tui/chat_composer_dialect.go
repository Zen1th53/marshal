package tui

import (
	"regexp"
	"strings"
	"sync"
)

// composerDialect is how one provider CLI draws its input box. Delivery uses
// it to tell three things apart that all show as text after the prompt: the
// owner's own typing (never touched), the provider's placeholder or hint
// text (an empty input), and the placeholder the provider shows for a paste
// it collapsed (ours, when we pasted it, and still unsent).
type composerDialect struct {
	provider string
	// collapsed matches one collapsed-paste placeholder.
	collapsed []*regexp.Regexp
	// hints match the whole of a placeholder or hint a provider draws in an
	// empty input. Whole-content matches only: a draft that merely starts
	// like a hint is still the owner's.
	hints []*regexp.Regexp
}

var (
	claudeCollapsedPaste   = regexp.MustCompile(`\[Pasted text #\d+(?: \+\d+ lines?)?\]`)
	codexCollapsedPaste    = regexp.MustCompile(`\[Pasted Content \d+ chars\]`)
	opencodeCollapsedPaste = regexp.MustCompile(`(?i)\[pasted ~?\d+ lines?\]`)
	agyCollapsedPaste      = regexp.MustCompile(`(?i)\[pasted text: \d+ lines?\]`)
)

// Hints every provider may draw beside a paste or a queued message; matched
// case-insensitively.
var commonComposerHints = []string{"paste again to expand", "press up to edit queued messages"}

func hintRE(s string) *regexp.Regexp { return regexp.MustCompile(`(?i)^(?:` + s + `)$`) }

var composerDialects = map[string]composerDialect{
	"claude": {provider: "claude", collapsed: []*regexp.Regexp{claudeCollapsedPaste},
		hints: []*regexp.Regexp{hintRE(`try "[^"\n]*"`), hintRE(`\? for shortcuts`)}},
	"codex": {provider: "codex", collapsed: []*regexp.Regexp{codexCollapsedPaste},
		hints: []*regexp.Regexp{hintRE(`ask codex to do anything`)}},
	"opencode": {provider: "opencode", collapsed: []*regexp.Regexp{opencodeCollapsedPaste, claudeCollapsedPaste},
		hints: []*regexp.Regexp{hintRE(`ask anything[^\n]*`)}},
	"agy": {provider: "agy", collapsed: []*regexp.Regexp{agyCollapsedPaste, claudeCollapsedPaste},
		hints: []*regexp.Regexp{hintRE(`type your message[^\n]*`)}},
}

// composerDialectFor returns the provider's dialect. An unknown or empty
// provider gets the union of all of them: every pattern is specific enough
// that no owner types it by accident.
func composerDialectFor(provider string) composerDialect {
	provider = canonicalNeutralProvider(provider)
	if provider == "antigravity" {
		provider = "agy"
	}
	if d, ok := composerDialects[provider]; ok {
		return d
	}
	u := composerDialect{provider: provider}
	for _, name := range []string{"claude", "codex", "opencode", "agy"} {
		u.collapsed = append(u.collapsed, composerDialects[name].collapsed...)
		u.hints = append(u.hints, composerDialects[name].hints...)
	}
	return u
}

// stripHints removes hint text the provider draws after a collapsed paste
// ("[Pasted text #1] paste again to expand") and returns the rest.
func (d composerDialect) stripHints(content string) string {
	low := strings.ToLower(content)
	for _, h := range commonComposerHints {
		if i := strings.Index(low, h); i >= 0 {
			content, low = strings.TrimSpace(content[:i]+content[i+len(h):]), strings.TrimSpace(low[:i]+low[i+len(h):])
		}
	}
	return strings.Trim(strings.TrimSpace(content), "·•-– ")
}

// collapsedPaste reports whether content is nothing but one or more of the
// provider's collapsed-paste placeholders.
func (d composerDialect) collapsedPaste(content string) bool {
	rest := d.stripHints(content)
	if rest == "" {
		return false
	}
	for _, re := range d.collapsed {
		rest = re.ReplaceAllString(rest, "")
	}
	return strings.TrimSpace(rest) == ""
}

// hint reports whether content is only provider hint text: an empty input
// as far as the owner is concerned. Our own paste is never a hint.
func (d composerDialect) hint(content string) bool {
	content = strings.TrimSpace(content)
	if content == "" {
		return true
	}
	low := strings.ToLower(content)
	for _, h := range commonComposerHints {
		if low == h {
			return true
		}
	}
	for _, h := range d.hints {
		if h.MatchString(content) {
			return true
		}
	}
	return false
}

// ownPaste is what the Board last pasted into a pane and has not seen
// submitted: the message, and the composer content it produced (the text
// itself or the provider's collapsed placeholder for it).
type ownPaste struct {
	text, shown string
}

var ownPastes = struct {
	mu    sync.Mutex
	panes map[string]ownPaste
}{panes: map[string]ownPaste{}}

func rememberOwnPaste(pane, text, shown string) {
	ownPastes.mu.Lock()
	defer ownPastes.mu.Unlock()
	ownPastes.panes[pane] = ownPaste{text: text, shown: shown}
}

func forgetOwnPaste(pane string) {
	ownPastes.mu.Lock()
	defer ownPastes.mu.Unlock()
	delete(ownPastes.panes, pane)
}

func ownPasteFor(pane string) (ownPaste, bool) {
	ownPastes.mu.Lock()
	defer ownPastes.mu.Unlock()
	p, ok := ownPastes.panes[pane]
	return p, ok
}

// adoptOrphanPaste takes a collapsed-paste placeholder that no record in this
// process names as ours: the paste an earlier Board process (before a
// restart or rebind) made and never saw submitted. Callers use it only while
// the Board holds an undelivered or open request for the chat, and only for
// an input that is nothing but the provider's placeholder: text the owner
// typed is never a placeholder, so it is never adopted. The message behind
// it is unknown here (text is empty), so the caller delivers its own
// request again after submitting this one.
func adoptOrphanPaste(d composerDialect, pane, frame string) (ownPaste, bool) {
	if _, ok := ownPasteFor(pane); ok {
		return ownPaste{}, false
	}
	content, found := chatComposer(frame)
	if !found || !d.collapsedPaste(content) {
		return ownPaste{}, false
	}
	p := ownPaste{shown: content}
	rememberOwnPaste(pane, "", content)
	return p, true
}

// composerClear reports whether the frame shows an input box holding nothing
// the owner typed: empty, the provider's dimmed placeholder, or plain hint
// text. Busy and dialog words near the prompt still make it not clear.
func composerClear(d composerDialect, frame string) bool {
	// A finished dialog above the current composer is transcript. Keep
	// interrupt hints and overlays in the readiness check.
	surface, found := chatComposerSurface(d, frame)
	if chatWaitingFor(surface) != chatWaitNone || providerDialogOpen(surface) {
		return false
	}
	if found && !chatActiveWork(plainPaneLines(frame)) {
		frame = surface
	}
	if chatPromptIdle(frame) {
		return true
	}
	content, ok := chatComposer(frame)
	if !ok || !d.hint(content) || chatBusyNearPrompt(frame) {
		return false
	}
	return true
}

// chatComposerSurface locates the provider's current empty input row,
// including placeholders. Dialog text above that row is transcript unless
// the rows below the composer show a dialog drawn over it.
func chatComposerSurface(d composerDialect, frame string) (string, bool) {
	raw := strings.Split(frame, "\n")
	for i := len(raw) - 1; i >= 0; i-- {
		line := strings.TrimSpace(strings.Trim(StripANSI(raw[i]), " │┃║|"))
		if isPromptLine(line) {
			content := strings.TrimSpace(stripPromptPrefix(line))
			if menuChoice.MatchString(content) || !(d.hint(content) || onlyDim(promptRest(raw[i]))) {
				break
			}
		} else {
			// OpenCode and Antigravity also show markerless input boxes.
			if (d.provider != "opencode" && d.provider != "agy") || !d.hint(line) || line == "" {
				continue
			}
		}
		surface := strings.Join(raw[i:], "\n")
		// A modal's title can sit above a background input row while
		// its choices or keyboard instructions sit below it.
		for _, line := range plainPaneLines(strings.Join(raw[i+1:], "\n")) {
			low := strings.ToLower(line)
			if menuChoice.MatchString(low) || linesContainAny([]string{low}, []string{
				"enter to continue", "enter to submit", "enter to confirm", "enter submit", "enter toggle",
				"enter confirm", "esc dismiss", "esc to cancel",
			}) {
				return frame, false
			}
		}
		return surface, true
	}
	return frame, false
}

// chatBusyNearPrompt reports busy or dialog words on the last prompt line or
// the few lines above it, as chatPromptIdle judges them.
func chatBusyNearPrompt(frame string) bool {
	raw := strings.Split(strings.TrimRight(StripANSI(frame), "\n"), "\n")
	at := -1
	for i := len(raw) - 1; i >= 0 && at < 0; i-- {
		// A clipped input's top rule stands where its scrolled-off prompt
		// row would be; a prompt row above it is the transcript.
		if above, _ := clippedRule(raw[i]); above {
			at = i
			break
		}
		body := strings.TrimLeft(raw[i], " │┃║|")
		for _, m := range promptMarkers {
			if strings.HasPrefix(body, m) {
				at = i
				break
			}
		}
	}
	if at < 0 {
		return true
	}
	for i := max(0, at-4); i < len(raw); i++ {
		low := strings.ToLower(raw[i])
		for _, word := range chatBusyWords {
			if strings.Contains(low, word) {
				return true
			}
		}
	}
	return false
}

// typedMarshalCommand reports whether the chat's input holds a /marshal
// command: the chat's own CLI does not know it.
func typedMarshalCommand(input string) bool {
	input = strings.TrimSpace(input)
	return input == "/marshal" || strings.HasPrefix(input, "/marshal ")
}

// chatAsked is, per chat pane, whether the monitor's last look saw the
// Marshal's turn end with a question to the owner while the input sat idle
// and clear. It is conservative: anything it cannot read is "not asked".
var chatAsked = struct {
	mu    sync.Mutex
	panes map[string]bool
}{panes: map[string]bool{}}

// chatAskedIn reports whether a chat frame shows the Marshal's turn ended
// with a question to the owner: no turn is running near the prompt, and the
// last line of text above the input box ends with a question mark or asks
// for a reply ("Reply 'allow the folder' or 'paste them'"). Box borders,
// blank lines and the provider's hint rows are skipped; only the last few
// lines above the prompt are read.
func chatAskedIn(frame string) bool {
	if chatBusyNearPrompt(frame) {
		return false
	}
	raw := strings.Split(strings.TrimRight(StripANSI(frame), "\n"), "\n")
	at := -1
	for i := len(raw) - 1; i >= 0 && at < 0; i-- {
		body := strings.TrimLeft(raw[i], " │┃║|")
		for _, m := range promptMarkers {
			if strings.HasPrefix(body, m) {
				at = i
				break
			}
		}
	}
	if at < 0 {
		return false
	}
	for i, seen := at-1, 0; i >= 0 && seen < 8; i, seen = i-1, seen+1 {
		line := strings.TrimSpace(strings.Trim(strings.TrimSpace(raw[i]), "│┃║|"))
		if line == "" || strings.Trim(line, "─━═╭╮╰╯┌┐└┘+-") == "" {
			continue
		}
		low := strings.ToLower(line)
		end := strings.TrimRight(line, " \"'”’)*_`")
		return strings.HasSuffix(end, "?") || strings.HasPrefix(strings.TrimLeft(low, "⏺●•*- "), "reply ")
	}
	return false
}
