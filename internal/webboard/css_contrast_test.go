package webboard

import (
	"math"
	"regexp"
	"strconv"
	"testing"
)

// The Board palette is pinned the way the TUI goldens pin its colours: every
// text token must be AA on the page and on a panel, and every state colour
// must be AA on its own tint (chips and pills lay the tint over the panel colour).

type rgba struct{ r, g, b, a float64 }

func parseColor(t *testing.T, s string) rgba {
	t.Helper()
	if m := regexp.MustCompile(`^#([0-9a-fA-F]{6})$`).FindStringSubmatch(s); m != nil {
		v, _ := strconv.ParseUint(m[1], 16, 32)
		return rgba{float64(v >> 16 & 255), float64(v >> 8 & 255), float64(v & 255), 1}
	}
	m := regexp.MustCompile(`^rgba\((\d+),(\d+),(\d+),([0-9.]+)\)$`).FindStringSubmatch(s)
	if m == nil {
		t.Fatalf("unparsed colour %q", s)
	}
	r, _ := strconv.ParseFloat(m[1], 64)
	g, _ := strconv.ParseFloat(m[2], 64)
	b, _ := strconv.ParseFloat(m[3], 64)
	a, _ := strconv.ParseFloat(m[4], 64)
	return rgba{r, g, b, a}
}

func over(top, base rgba) rgba {
	mix := func(t, b float64) float64 { return t*top.a + b*(1-top.a) }
	return rgba{mix(top.r, base.r), mix(top.g, base.g), mix(top.b, base.b), 1}
}

func luminance(c rgba) float64 {
	lin := func(v float64) float64 {
		v /= 255
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.r) + 0.7152*lin(c.g) + 0.0722*lin(c.b)
}

func contrast(a, b rgba) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func tokenBlock(t *testing.T, css, opener string) map[string]string {
	t.Helper()
	m := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(opener) + ` \{([^}]*)\}`).FindStringSubmatch(css)
	if m == nil {
		t.Fatalf("token block %s missing", opener)
	}
	out := map[string]string{}
	for _, d := range regexp.MustCompile(`(--[a-z0-9-]+):([^;]+);`).FindAllStringSubmatch(m[1], -1) {
		out[d[1]] = regexp.MustCompile(`\s+`).ReplaceAllString(d[2], "")
	}
	return out
}

func TestPaletteContrast(t *testing.T) {
	raw, err := pageFS.ReadFile("page/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	dark := tokenBlock(t, css, ":root")
	light := tokenBlock(t, css, `[data-theme="light"]`)
	text := []string{"--text", "--muted", "--dim", "--accent", "--working", "--review", "--amber", "--red", "--ok", "--needs"}
	states := []string{"--working", "--review", "--amber", "--red", "--ok", "--needs", "--accent"}
	tint := map[string]string{"--working": "--working-bg", "--review": "--review-bg", "--amber": "--amber-bg", "--red": "--red-bg", "--ok": "--ok-bg", "--needs": "--needs-bg", "--accent": "--accent-bg"}
	for name, tokens := range map[string]map[string]string{"dark": dark, "light": light} {
		get := func(k string) rgba {
			v, ok := tokens[k]
			if !ok {
				t.Fatalf("%s: token %s missing", name, k)
			}
			return parseColor(t, v)
		}
		bg, panel, raised := get("--bg"), get("--panel"), get("--panel-2")
		for _, k := range text {
			for surface, c := range map[string]rgba{"--bg": bg, "--panel": panel} {
				if r := contrast(get(k), c); r < 4.5 {
					t.Errorf("%s: %s on %s is %.2f:1, want 4.5", name, k, surface, r)
				}
			}
		}
		for _, k := range states {
			for surface, c := range map[string]rgba{"--panel": panel} {
				fill := over(get(tint[k]), c)
				if r := contrast(get(k), fill); r < 4.5 {
					t.Errorf("%s: %s on its tint over %s is %.2f:1, want 4.5", name, k, surface, r)
				}
			}
		}
		if r := contrast(get("--accent-ink"), get("--accent")); r < 4.5 {
			t.Errorf("%s: button text on --accent is %.2f:1, want 4.5", name, r)
		}
		if r := contrast(get("--muted"), raised); r < 4.5 {
			t.Errorf("%s: --muted on --panel-2 is %.2f:1, want 4.5", name, r)
		}
	}
}

func TestConsolePaletteContrast(t *testing.T) {
	raw, err := pageFS.ReadFile("page/app.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, selector := range []string{"#console-shell", `[data-theme="light"] #console-shell`} {
		tokens := tokenBlock(t, string(raw), selector)
		for _, fg := range []string{"--text", "--muted", "--accent", "--warn", "--ok", "--bad"} {
			for _, bg := range []string{"--bg", "--panel", "--panel-2"} {
				if r := contrast(parseColor(t, tokens[fg]), parseColor(t, tokens[bg])); r < 4.5 {
					t.Errorf("%s: %s on %s is %.2f:1, want 4.5", selector, fg, bg, r)
				}
			}
		}
	}
}
