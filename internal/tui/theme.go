package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
)

// ThemeMode specifies the visual style mode.
type ThemeMode string

const (
	ThemeDefault      ThemeMode = "default"
	ThemeMonochrome   ThemeMode = "monochrome"
	ThemeHighContrast ThemeMode = "high-contrast"
	ThemeNoColor      ThemeMode = "no-color"
	// ThemeLight is the default theme in the light column of the palette,
	// for a light terminal. It is chosen with --theme light.
	ThemeLight ThemeMode = "light"
)

// tokenCode is the 256-colour foreground code of a Board token, from the
// light or the dark map.
func tokenCode(name string, light bool) string {
	m := board256
	if light {
		m = board256Light
	}
	return fmt.Sprintf("\x1b[38;5;%dm", m[name])
}

// StripANSI removes all ANSI escape sequences from a string: each
// ESC [ digits-or-semicolons letter, the regexp \x1b\[[0-9;]*[a-zA-Z]. It scans by
// hand because it runs for nearly every cell a frame pads, and a string with
// no escape is returned as it is.
func StripANSI(str string) string {
	i := strings.IndexByte(str, '\x1b')
	if i < 0 {
		return str
	}
	var b strings.Builder
	b.Grow(len(str))
	for i >= 0 {
		b.WriteString(str[:i])
		if n := csiLen(str[i:]); n > 0 {
			str = str[i+n:]
		} else {
			b.WriteByte('\x1b')
			str = str[i+1:]
		}
		i = strings.IndexByte(str, '\x1b')
	}
	b.WriteString(str)
	return b.String()
}

// csiLen is the length of the escape sequence StripANSI removes at the
// start of s, or 0 when s does not start with one.
func csiLen(s string) int {
	if len(s) < 3 || s[0] != '\x1b' || s[1] != '[' {
		return 0
	}
	j := 2
	for j < len(s) && (s[j] >= '0' && s[j] <= '9' || s[j] == ';') {
		j++
	}
	if j < len(s) && (s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z') {
		return j + 1
	}
	return 0
}

// RuneWidth returns the display column width of a rune on a terminal (0, 1, or 2).
func RuneWidth(r rune) int {
	if r == 0 || r < 32 || (r >= 0x7f && r < 0xa0) {
		return 0 // non-printing control
	}
	// Combining characters and zero-width spaces
	if (r >= 0x0300 && r <= 0x036f) || (r >= 0x1ab0 && r <= 0x1aff) ||
		(r >= 0x1dc0 && r <= 0x1dff) || (r >= 0x20d0 && r <= 0x20ff) ||
		(r >= 0xfe20 && r <= 0xfe2f) || r == 0x200b || r == 0x200c || r == 0x200d {
		return 0
	}
	// Wide characters: CJK ideographs, Hangul, Fullwidth forms, Emojis
	if (r >= 0x1100 && r <= 0x115f) || // Hangul Jamo
		(r >= 0x2e80 && r <= 0xa4cf && r != 0x303f) || // CJK Radicals, Symbols, Kangxi, Hiragana, Katakana, Bopomofo, Hangul, CJK Unified
		(r >= 0xac00 && r <= 0xd7a3) || // Hangul Syllables
		(r >= 0xf900 && r <= 0xfaff) || // CJK Compatibility Ideographs
		(r >= 0xfe10 && r <= 0xfe19) || // Vertical forms
		(r >= 0xfe30 && r <= 0xfe6f) || // CJK Compatibility Forms
		(r >= 0xff01 && r <= 0xff60) || // Fullwidth Forms
		(r >= 0xffe0 && r <= 0xffe6) ||
		(r >= 0x1f300 && r <= 0x1faff) { // Misc Symbols and Pictographs, Emoticons, Transport, Supplemental Symbols
		return 2
	}
	if r >= 0x2600 && r <= 0x27bf {
		return miscSymbolWidth(r)
	}
	return 1
}

// miscSymbolWidth is the width of a rune in Misc Symbols and Dingbats. Only
// the East Asian Wide ones (emoji presentation) take two cells; text symbols
// such as ✓ or ✗ take one, as wcwidth and terminals draw them.
func miscSymbolWidth(r rune) int {
	switch {
	case r >= 0x2614 && r <= 0x2615, r >= 0x2648 && r <= 0x2653, r == 0x267f, r == 0x2693, r == 0x26a1,
		r >= 0x26aa && r <= 0x26ab, r >= 0x26bd && r <= 0x26be, r >= 0x26c4 && r <= 0x26c5, r == 0x26ce,
		r == 0x26d4, r == 0x26ea, r >= 0x26f2 && r <= 0x26f3, r == 0x26f5, r == 0x26fa, r == 0x26fd,
		r == 0x2705, r >= 0x270a && r <= 0x270b, r == 0x2728, r == 0x274c, r == 0x274e,
		r >= 0x2753 && r <= 0x2755, r == 0x2757, r >= 0x2795 && r <= 0x2797, r == 0x27b0, r == 0x27bf:
		return 2
	}
	return 1
}

// VisibleLen returns the printable terminal column width of a string ignoring ANSI codes.
func VisibleLen(str string) int {
	w := 0
	for i := 0; i < len(str); {
		if str[i] == '\x1b' {
			if n := csiLen(str[i:]); n > 0 {
				i += n
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(str[i:])
		w += RuneWidth(r)
		i += size
	}
	return w
}

// Theme encapsulates colors and box drawing characters for the TUI.
type Theme struct {
	Mode             ThemeMode
	Unicode          bool
	AnimationEnabled bool

	// ANSI color codes
	Reset     string
	Bold      string
	Dim       string
	Underline string
	Reverse   string

	// Semantic colors
	Marshal  string // Cyan/Magenta for brand
	Success  string // Green
	Warning  string // Yellow
	Danger   string // Red
	Accent   string // Purple / Contested / Challenge
	Muted    string // Gray
	Active   string // Bright Blue/Cyan
	Border   string // Subtle border color
	HeaderBg string // Inverted/header background

	// Box drawing symbols
	BoxTopLeft     string
	BoxTopRight    string
	BoxBottomLeft  string
	BoxBottomRight string
	BoxHoriz       string
	BoxVert        string
	BoxTDown       string
	BoxTUp         string
	BoxTRight      string
	BoxTLeft       string
	BoxCross       string

	// Glyphs
	GlyphCheck    string
	GlyphCross    string
	GlyphDotFull  string
	GlyphDotHalf  string
	GlyphDotEmpty string
	GlyphFailed   string // ▲ / x
	GlyphNeeds    string // !
	GlyphStopped  string // ■ / #
	GlyphPause    string // ‖ / =
	GlyphArrowR   string
	GlyphArrowD   string
	GlyphSpinner  []string
}

// NewTheme creates a Theme based on the specified mode, Unicode availability, and animation flag.
func NewTheme(mode ThemeMode, unicode bool, animation bool) *Theme {
	if mode == "" {
		mode = ThemeDefault
	}

	t := &Theme{
		Mode:             mode,
		Unicode:          unicode,
		AnimationEnabled: animation,
	}

	switch mode {
	case ThemeNoColor:
		t.Reset = ""
		t.Bold = ""
		t.Dim = ""
		t.Underline = ""
		t.Reverse = ""
		t.Marshal = ""
		t.Success = ""
		t.Warning = ""
		t.Danger = ""
		t.Accent = ""
		t.Muted = ""
		t.Active = ""
		t.Border = ""
		t.HeaderBg = ""

	case ThemeMonochrome:
		t.Reset = "\x1b[0m"
		t.Bold = "\x1b[1m"
		t.Dim = "\x1b[2m"
		t.Underline = "\x1b[4m"
		t.Reverse = "\x1b[7m"
		t.Marshal = "\x1b[1m"
		t.Success = "\x1b[1m"
		t.Warning = "\x1b[4m"
		t.Danger = "\x1b[7m"
		t.Accent = "\x1b[1m"
		t.Muted = "\x1b[2m"
		t.Active = "\x1b[1m"
		t.Border = "\x1b[2m"
		t.HeaderBg = "\x1b[7m"

	case ThemeHighContrast:
		t.Reset = "\x1b[0m"
		t.Bold = "\x1b[1m"
		t.Dim = ""
		t.Underline = "\x1b[4m"
		t.Reverse = "\x1b[7m"
		t.Marshal = "\x1b[1;97;44m" // Bold white on blue
		t.Success = "\x1b[1;92m"    // Bright green
		t.Warning = "\x1b[1;93m"    // Bright yellow
		t.Danger = "\x1b[1;91m"     // Bright red
		t.Accent = "\x1b[1;96m"     // Bright cyan
		t.Muted = "\x1b[97m"        // Bright white
		t.Active = "\x1b[1;96m"     // Bright cyan
		t.Border = "\x1b[1;97m"     // Bright white
		t.HeaderBg = "\x1b[1;97;40m"

	default: // ThemeDefault and ThemeLight: the Board's own tokens
		light := mode == ThemeLight
		t.Reset = "\x1b[0m"
		t.Bold = "\x1b[1m"
		t.Dim = "\x1b[2m"
		t.Underline = "\x1b[4m"
		t.Reverse = "\x1b[7m"
		t.Marshal = tokenCode("accent", light)
		t.Success = tokenCode("done", light)
		t.Warning = tokenCode("waiting", light)
		t.Danger = tokenCode("failed", light)
		t.Accent = tokenCode("review", light)
		t.Muted = tokenCode("dim", light)
		t.Active = tokenCode("accent", light)
		t.Border = tokenCode("faint", light)
		if light {
			t.HeaderBg = "\x1b[48;5;254m"
		} else {
			t.HeaderBg = "\x1b[48;5;236m"
		}
	}

	// Box characters & Glyphs
	if unicode {
		t.BoxTopLeft = "╭"
		t.BoxTopRight = "╮"
		t.BoxBottomLeft = "╰"
		t.BoxBottomRight = "╯"
		t.BoxHoriz = "─"
		t.BoxVert = "│"
		t.BoxTDown = "┬"
		t.BoxTUp = "┴"
		t.BoxTRight = "├"
		t.BoxTLeft = "┤"
		t.BoxCross = "┼"

		t.GlyphCross = "✕"
		t.GlyphDotHalf = "◐"
		t.GlyphPause = "‖"
		t.GlyphArrowR = "►"
		t.GlyphArrowD = "▼"
		t.GlyphSpinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	} else {
		t.BoxTopLeft = "+"
		t.BoxTopRight = "+"
		t.BoxBottomLeft = "+"
		t.BoxBottomRight = "+"
		t.BoxHoriz = "-"
		t.BoxVert = "|"
		t.BoxTDown = "+"
		t.BoxTUp = "+"
		t.BoxTRight = "+"
		t.BoxTLeft = "+"
		t.BoxCross = "+"

		t.GlyphCross = "x"
		t.GlyphDotHalf = "~"
		t.GlyphPause = "="
		t.GlyphArrowR = ">"
		t.GlyphArrowD = "v"
		t.GlyphSpinner = []string{"|", "/", "-", "\\"}
	}
	// The states every view shares, from the one table.
	t.GlyphDotEmpty = vm.MarkQueued.Sign(!unicode)
	t.GlyphDotFull = vm.MarkRunning.Sign(!unicode)
	t.GlyphCheck = vm.MarkDone.Sign(!unicode)
	t.GlyphFailed = vm.MarkFailed.Sign(!unicode)
	t.GlyphNeeds = vm.MarkNeedsYou.Sign(!unicode)
	t.GlyphStopped = vm.MarkStopped.Sign(!unicode)

	return t
}

// Colorize wraps text with color code and resets it.
func (t *Theme) Colorize(color, text string) string {
	if t.Mode == ThemeNoColor || color == "" {
		return text
	}
	return color + text + t.Reset
}

// RenderBadge renders a status badge with text and appropriate styling.
func (t *Theme) RenderBadge(state string) string {
	stateUpper := strings.ToUpper(strings.TrimSpace(state))
	switch stateUpper {
	case "VERIFIED", "SUCCESS", "PASS", "READY", "ACTIVE", "AUTHENTICATED", "AVAILABLE", "CLEAN":
		return t.Colorize(t.Success, fmt.Sprintf("%s %s", t.GlyphCheck, stateUpper))
	case "WARNING":
		return t.Colorize(t.Warning, fmt.Sprintf("%s %s", t.GlyphNeeds, stateUpper))
	case "PENDING":
		return t.Colorize(t.Warning, fmt.Sprintf("%s %s", t.GlyphDotEmpty, stateUpper))
	case "VERIFYING", "THINKING", "PLANNING", "EXECUTING", "EDITING":
		return t.Colorize(t.Warning, fmt.Sprintf("%s %s", t.GlyphDotFull, stateUpper))
	case "SUPPORTED":
		return t.Colorize(t.Warning, fmt.Sprintf("%s %s", t.GlyphDotHalf, stateUpper))
	case "CONTESTED", "CHALLENGE", "HANDOFF":
		return t.Colorize(t.Accent, fmt.Sprintf("%s %s", t.GlyphArrowR, stateUpper))
	case "FAILED":
		return t.Colorize(t.Danger, fmt.Sprintf("%s %s", t.GlyphFailed, stateUpper))
	case "CANCELLED":
		return t.Colorize(t.Danger, fmt.Sprintf("%s %s", t.GlyphStopped, stateUpper))
	case "INVALIDATED", "BLOCKED", "CRITICAL", "BLOCKED_BY_POLICY":
		return t.Colorize(t.Danger, fmt.Sprintf("%s %s", t.GlyphCross, stateUpper))
	case "PAUSED":
		return t.Colorize(t.Muted, fmt.Sprintf("%s %s", t.GlyphPause, stateUpper))
	case "DONE":
		return t.Colorize(t.Muted, fmt.Sprintf("%s %s", t.GlyphCheck, stateUpper))
	case "STALE", "UNSUPPORTED", "IDLE", "WAITING":
		return t.Colorize(t.Muted, fmt.Sprintf("%s %s", t.GlyphDotEmpty, stateUpper))
	case "UNAVAILABLE", "NOT_AVAILABLE", "NOT_RUN", "UNKNOWN", "UNRESOLVED":
		return t.Colorize(t.Muted, fmt.Sprintf("? %s", stateUpper))
	default:
		return t.Colorize(t.Muted, stateUpper)
	}
}

// RenderBadgeText colours a state word without prefixing a glyph. The
// statusline is width-constrained, so it carries the colour and the word while
// leaving the glyph to the roomier panes.
func (t *Theme) RenderBadgeText(state string) string {
	stateUpper := strings.ToUpper(strings.TrimSpace(state))
	switch stateUpper {
	case "VERIFIED", "SUCCESS", "PASS", "READY", "ACTIVE", "AUTHENTICATED", "AVAILABLE", "CLEAN", "DONE":
		return t.Colorize(t.Success, stateUpper)
	case "SUPPORTED", "VERIFYING", "WARNING", "PENDING", "THINKING", "PLANNING", "EXECUTING", "EDITING", "RUNNING_TOOL":
		return t.Colorize(t.Warning, stateUpper)
	case "CONTESTED", "CHALLENGE", "HANDOFF", "WAITING_AGENT":
		return t.Colorize(t.Accent, stateUpper)
	case "INVALIDATED", "BLOCKED", "FAILED", "CRITICAL", "BLOCKED_BY_POLICY", "CANCELLED":
		return t.Colorize(t.Danger, stateUpper)
	case "STALE", "UNSUPPORTED", "IDLE", "WAITING", "PAUSED":
		return t.Colorize(t.Muted, stateUpper)
	case "UNAVAILABLE", "NOT_AVAILABLE", "NOT_RUN", "UNKNOWN", "UNRESOLVED":
		return t.Colorize(t.Muted, stateUpper)
	default:
		return t.Colorize(t.Muted, stateUpper)
	}
}

// Truncate ensures text fits within width, adding an ellipsis if needed.
func Truncate(str string, width int) string {
	if width <= 0 {
		return ""
	}
	if VisibleLen(str) <= width {
		return str
	}
	return truncateVisible(str, width)
}

// PadRight pads a string with spaces up to the requested visible width.
func PadRight(str string, width int) string {
	vLen := VisibleLen(str)
	if vLen >= width {
		return str
	}
	return str + strings.Repeat(" ", width-vLen)
}

// PadCell lays a value into a fixed-width column, measuring by visible width and
// truncating anything longer so the column can never push its neighbours out of
// alignment.
//
// Use this instead of fmt's %-Ns for any value that may carry colour. A verb
// like %-12s counts the ANSI escape bytes as characters, so a six-character
// name wrapped in bold measures fourteen and receives no padding at all, which
// is what shifts every column to its right.
func PadCell(str string, width int) string {
	if width <= 0 {
		return ""
	}
	if VisibleLen(str) > width {
		return truncateVisible(str, width)
	}
	return PadRight(str, width)
}

// truncateVisible shortens a string to a visible width while copying escape
// sequences through untouched. Cutting by raw index would slice through an
// escape and leave the terminal painting the rest of the screen in a stray
// colour, so sequences are always emitted whole.
func truncateVisible(str string, width int) string {
	if width <= 0 {
		return ""
	}
	if VisibleLen(str) <= width {
		return str
	}

	limit := width
	ellipsis := ""
	ellipsisWidth := 0
	if width > 1 {
		ellipsis = "…"
		ellipsisWidth = RuneWidth('…')
		if ellipsisWidth < 1 {
			ellipsisWidth = 1
		}
		limit = width - ellipsisWidth
	}

	var b strings.Builder
	visible := 0
	runes := []rune(str)
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\x1b' {
			// Copy the whole escape sequence; it occupies no visible width.
			b.WriteRune(runes[i])
			for i+1 < len(runes) {
				i++
				b.WriteRune(runes[i])
				if runes[i] == 'm' {
					break
				}
			}
			continue
		}
		rw := RuneWidth(runes[i])
		if visible+rw > limit {
			break
		}
		b.WriteRune(runes[i])
		visible += rw
	}
	b.WriteString(ellipsis)

	// Close any colour left open by the truncation.
	if strings.Contains(str, "\x1b[") && !strings.HasSuffix(b.String(), "\x1b[0m") {
		b.WriteString("\x1b[0m")
	}
	return b.String()
}
