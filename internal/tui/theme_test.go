package tui

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"testing"
)

func TestThemeRendering(t *testing.T) {
	th := NewTheme(ThemeDefault, true, true)
	if th.BoxTopLeft != "╭" {
		t.Errorf("expected unicode top left '╭', got %q", th.BoxTopLeft)
	}

	badge := th.RenderBadge("VERIFIED")
	if !strings.Contains(badge, "VERIFIED") || !strings.Contains(badge, "✓") {
		t.Errorf("unexpected badge for VERIFIED: %q", badge)
	}

	// Test NoColor
	thNoColor := NewTheme(ThemeNoColor, false, false)
	if thNoColor.BoxTopLeft != "+" {
		t.Errorf("expected ascii top left '+', got %q", thNoColor.BoxTopLeft)
	}
	colored := thNoColor.Colorize(th.Success, "test")
	if colored != "test" {
		t.Errorf("expected plain test in NoColor mode, got %q", colored)
	}

	// Test VisibleLen and Truncate
	styled := th.Colorize(th.Marshal, "Marshal")
	if VisibleLen(styled) != 7 {
		t.Errorf("expected visible len 7, got %d", VisibleLen(styled))
	}

	truncated := Truncate("1234567890", 5)
	if truncated != "1234…" {
		t.Errorf("expected '1234…', got %q", truncated)
	}

	padded := PadRight("abc", 5)
	if len(padded) != 5 || padded != "abc  " {
		t.Errorf("expected 'abc  ', got %q", padded)
	}
}

func TestUnicodeRuneWidth(t *testing.T) {
	// ASCII
	if VisibleLen("hello") != 5 {
		t.Errorf("expected len 5 for 'hello', got %d", VisibleLen("hello"))
	}
	// CJK (each character occupies 2 columns on terminal)
	if VisibleLen("你好") != 4 {
		t.Errorf("expected len 4 for '你好', got %d", VisibleLen("你好"))
	}
	// Emoji (2 columns)
	if VisibleLen("🚀") != 2 {
		t.Errorf("expected len 2 for '🚀', got %d", VisibleLen("🚀"))
	}
	// Truncate with wide characters
	trunc := Truncate("你好世界", 5)
	if VisibleLen(trunc) > 5 {
		t.Errorf("truncated string %q exceeds width 5: %d", trunc, VisibleLen(trunc))
	}
}

// ansiOracle is the pattern StripANSI and VisibleLen scan for by hand.
var ansiOracle = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

// StripANSI and VisibleLen agree with the regexp they replaced on every
// sequence the Board writes and on malformed ones.
func TestStripANSIMatchesTheRegexp(t *testing.T) {
	parts := []string{"", "a", "ab c", "✓", "日本", "⣾", "\x1b", "\x1b[", "\x1b[0m", "\x1b[38;5;111m", "\x1b[48;2;11;14;20m", "\x1b[1m", "\x1b[;m", "\x1b[12", "\x1b[3x", "\x1b[3;", "\x1b]0;t\a", "[0m", "\xff", "é", "\x1b\x1b[0m", "…"}
	var cases []string
	for _, a := range parts {
		for _, b := range parts {
			for _, c := range parts {
				cases = append(cases, a+b+c)
			}
		}
	}
	for _, s := range cases {
		want := ansiOracle.ReplaceAllString(s, "")
		if got := StripANSI(s); got != want {
			t.Fatalf("StripANSI(%q) = %q, want %q", s, got, want)
		}
		w := 0
		for _, r := range want {
			w += RuneWidth(r)
		}
		if got := VisibleLen(s); got != w {
			t.Fatalf("VisibleLen(%q) = %d, want %d", s, got, w)
		}
	}
}

func hexLuminance(t *testing.T, h string) float64 {
	t.Helper()
	var r, g, b int
	if _, err := fmt.Sscanf(h, "%02x%02x%02x", &r, &g, &b); err != nil {
		t.Fatalf("bad hex %q", h)
	}
	lin := func(c int) float64 {
		x := float64(c) / 255
		if x <= 0.03928 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrast(t *testing.T, a, b string) float64 {
	la, lb := hexLuminance(t, a), hexLuminance(t, b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Every token is in all four maps, and the text colours are AA (4.5:1)
// against the page they are drawn on.
func TestBoardTokensCompleteAndContrast(t *testing.T) {
	for name := range boardHex {
		if _, ok := board256[name]; !ok {
			t.Errorf("token %q missing from board256", name)
		}
		if _, ok := boardHexLight[name]; !ok {
			t.Errorf("token %q missing from boardHexLight", name)
		}
		if _, ok := board256Light[name]; !ok {
			t.Errorf("token %q missing from board256Light", name)
		}
	}
	if len(boardHex) != len(board256) || len(boardHex) != len(boardHexLight) || len(boardHex) != len(board256Light) {
		t.Errorf("token maps differ in size: %d %d %d %d", len(boardHex), len(board256), len(boardHexLight), len(board256Light))
	}
	text := []string{"dim", "accent", "working", "waiting", "failed", "merged", "done", "verify", "review", "needs"}
	for _, c := range []struct {
		name, bg string
		hex      map[string]string
	}{{"dark", "0b0e14", boardHex}, {"light", "ffffff", boardHexLight}} {
		for _, tok := range text {
			if r := contrast(t, c.hex[tok], c.bg); r < 4.5 {
				t.Errorf("%s %s %s on #%s: contrast %.2f < 4.5", c.name, tok, c.hex[tok], c.bg, r)
			}
		}
	}
	if boardHex["dim"] != "8590a3" || board256["dim"] != 245 || board256["working"] != 75 || board256["faint"] != 239 {
		t.Errorf("dark tokens drifted from the design")
	}
}

// The light theme paints the light column; the default theme the dark one.
func TestBoardCodeFollowsLightTheme(t *testing.T) {
	t.Setenv("COLORTERM", "truecolor")
	dark := boardVisual{theme: NewTheme(ThemeDefault, true, true)}
	light := boardVisual{theme: NewTheme(ThemeLight, true, true)}
	if got := dark.code("dim", false); got != "\x1b[38;2;133;144;163m" {
		t.Errorf("dark dim = %q", got)
	}
	if got := light.code("dim", false); got != "\x1b[38;2;102;112;133m" {
		t.Errorf("light dim = %q", got)
	}
	t.Setenv("COLORTERM", "")
	t.Setenv("BOARD_TRUECOLOR", "")
	if got := light.code("accent", false); got != "\x1b[38;5;26m" {
		t.Errorf("light 256 accent = %q", got)
	}
}

// Every status glyph is one cell wide, with a one-cell ASCII form.
func TestStatusGlyphWidths(t *testing.T) {
	u, a := NewTheme(ThemeDefault, true, true), NewTheme(ThemeDefault, false, true)
	for name, pair := range map[string][2]string{
		"dot": {u.GlyphDotFull, a.GlyphDotFull}, "half": {u.GlyphDotHalf, a.GlyphDotHalf},
		"empty": {u.GlyphDotEmpty, a.GlyphDotEmpty}, "failed": {u.GlyphFailed, a.GlyphFailed},
		"cross": {u.GlyphCross, a.GlyphCross}, "check": {u.GlyphCheck, a.GlyphCheck},
		"needs": {u.GlyphNeeds, a.GlyphNeeds}, "stopped": {u.GlyphStopped, a.GlyphStopped}, "pause": {u.GlyphPause, a.GlyphPause},
	} {
		for i, g := range pair {
			if len([]rune(g)) != 1 || VisibleLen(g) != 1 {
				t.Errorf("%s glyph %d %q is not one cell", name, i, g)
			}
		}
		if len(pair[1]) != 1 {
			t.Errorf("%s ASCII form %q is not one byte", name, pair[1])
		}
	}
	if u.GlyphCross != "✕" || u.GlyphFailed != "▲" || a.GlyphNeeds != "!" || a.GlyphPause != "=" {
		t.Errorf("glyph set drifted from the design")
	}
}

func TestRuleAndSectionHead(t *testing.T) {
	v := boardVisual{theme: NewTheme(ThemeNoColor, true, true)}
	if got := v.sectionHead("Tasks", 1, 20); got != "TASKS  1 ───────────" {
		t.Errorf("sectionHead = %q", got)
	}
	if got := v.sectionHead("Activity", -1, 14); got != "ACTIVITY ─────" {
		t.Errorf("sectionHead without count = %q", got)
	}
	a := boardVisual{theme: NewTheme(ThemeNoColor, false, true)}
	if got := a.rule(4); got != "----" {
		t.Errorf("ascii rule = %q", got)
	}
	for _, w := range []int{1, 3, 8, 30} {
		if n := VisibleLen(v.sectionHead("Activity", 12, w)); n > w {
			t.Errorf("sectionHead width %d overflows %d", n, w)
		}
	}
}
