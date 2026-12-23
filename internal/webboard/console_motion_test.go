package webboard

import (
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Motion on the Web Board is held to two rules, read here from the stylesheets
// themselves because the page tests run without a layout engine:
//
//   - with the system's Reduce motion on, movement jumps to its end and only a
//     short fade may remain;
//   - only transform and opacity move, so a frame never waits for layout.

// reducedFadeCap is the longest fade, in milliseconds, under Reduce motion.
const reducedFadeCap = 150

// motionExceptions may animate one more property. An entry that no longer
// matches a rule fails the test, so it leaves together with its rule.
var motionExceptions = map[string]string{}

func TestStylesheetMotionIsGuardedAndCheap(t *testing.T) {
	unused := map[string]bool{}
	for key := range motionExceptions {
		unused[key] = true
	}
	for _, p := range readMotion(pageStylesheets(t)).problems() {
		key := p.file + "|" + p.selector + "|" + p.property
		if _, ok := motionExceptions[key]; ok {
			delete(unused, key)
			continue
		}
		t.Error(p)
	}
	for key := range unused {
		t.Errorf("motion exception %q matches no rule any more; remove it", key)
	}
}

func TestMotionTokens(t *testing.T) {
	m := readMotion(pageStylesheets(t))
	want := map[string]string{
		"--motion-fast": "120ms", "--motion-base": "180ms", "--motion-panel": "240ms", "--motion-slow": "320ms",
		"--motion-ease": "ease-out", "--motion-arrive": "cubic-bezier(.16,1,.3,1)", "--motion-soft": "cubic-bezier(.2,.7,.2,1)",
	}
	for name, value := range want {
		if got := m.tokens[name]; got != value {
			t.Errorf("%s is %q, want %q", name, got, value)
		}
		if value == "ease-out" || strings.HasPrefix(value, "cubic-bezier") {
			continue
		}
		if ms, ok := milliseconds(m.reducedToken(name)); !ok || ms > reducedFadeCap {
			t.Errorf("%s is %q under Reduce motion, want at most %dms", name, m.reducedToken(name), reducedFadeCap)
		}
	}
	for name := range m.tokens {
		if _, ok := want[name]; !ok {
			t.Errorf("%s is not one of the motion tokens", name)
		}
	}
}

// TestMotionCheckCatches proves the check itself: each sheet has one fault, or none.
func TestMotionCheckCatches(t *testing.T) {
	const tokens = `:root { --motion-fast:120ms; --motion-panel:240ms; --motion-ease:ease-out; }
@media (prefers-reduced-motion:reduce) { :root { --motion-panel:150ms; } }
@keyframes rise { from { opacity:0; transform:translateY(8px); } }
@keyframes fade { from { opacity:0; } }
@keyframes grow { from { height:0; } to { height:10px; } }
`
	const moving, unguarded = "only transform and opacity", "is not guarded"
	for _, tc := range []struct{ name, css, want string }{
		{"no motion", `.a { color:red; transform:none; }`, ""},
		{"transition none", `.a { transition:none; }`, ""},
		{"commented out", `/* .a { transition:all 1s; } */`, ""},
		{"text in a string", `.a::before { content:"} .b { transition:all 1s; }"; }`, ""},
		{"inside no-preference", `@media (prefers-reduced-motion: no-preference) { .a { transition:transform .12s ease, opacity .12s; } }`, ""},
		{"no-preference and a width", `@media (min-width:700px) and (prefers-reduced-motion:no-preference) { .a { animation:rise .2s; } }`, ""},
		{"no-preference nested in a rule", `.a { color:red; @media (prefers-reduced-motion:no-preference) { transition:opacity 1s; } }`, ""},
		{"overridden", `.a { transition:transform .12s; } @media (prefers-reduced-motion:reduce) { .a { transition:none; } }`, ""},
		{"overridden in a list", `.a, .b { transition:transform .12s; } @media (prefers-reduced-motion:reduce) { .b, .a { transition:none; } }`, ""},
		{"reduced to a short fade", `.a { animation:rise var(--motion-panel) var(--motion-ease); } @media (prefers-reduced-motion:reduce) { .a { animation:fade 120ms; } }`, ""},
		{"reduced to a fade with a capped token", `.a { transition:transform .2s; } @media (prefers-reduced-motion:reduce) { .a { transition:opacity var(--motion-panel); } }`, ""},
		{"a fade that hides at its end", `@media (prefers-reduced-motion:no-preference) { .a { transition:opacity .2s, visibility 0s .2s; } }`, ""},

		{"unguarded transition", `.a { transition:transform .12s; }`, unguarded},
		{"unguarded fade", `.a { transition:opacity .12s; }`, unguarded},
		{"unguarded token", `.a { transition:transform var(--motion-panel) var(--motion-ease); }`, unguarded},
		{"unguarded animation", `.a { animation:rise .2s ease-out; }`, unguarded},
		{"unguarded animation name", `.a { animation-name:rise; }`, unguarded},
		{"unguarded prefixed", `.a { -webkit-transition:opacity .2s; }`, unguarded},
		{"unguarded inside a width", `@media (max-width:640px) { .a { transition:opacity .2s; } }`, unguarded},
		{"override comes first", `@media (prefers-reduced-motion:reduce) { .a { transition:none; } } .a { transition:transform .12s; }`, unguarded},
		{"override of another selector", `.a { transition:transform .12s; } @media (prefers-reduced-motion:reduce) { .b { transition:none; } }`, unguarded},
		{"override of half the list", `.a, .b { transition:transform .12s; } @media (prefers-reduced-motion:reduce) { .a { transition:none; } }`, unguarded},
		{"override of the other kind", `.a { animation:rise .2s; } @media (prefers-reduced-motion:reduce) { .a { transition:none; } }`, unguarded},
		{"override only on wide screens", `.a { transition:transform .12s; } @media (min-width:700px) and (prefers-reduced-motion:reduce) { .a { transition:none; } }`, unguarded},
		{"override loses to important", `.a { transition:transform .12s !important; } @media (prefers-reduced-motion:reduce) { .a { transition:none; } }`, unguarded},
		{"no-preference or a width", `@media (prefers-reduced-motion:no-preference), (min-width:700px) { .a { transition:opacity .2s; } }`, unguarded},
		{"not no-preference", `@media not (prefers-reduced-motion:no-preference) { .a { transition:opacity .2s; } }`, unguarded},

		{"width", `@media (prefers-reduced-motion:no-preference) { .a { transition:width .4s ease; } }`, moving},
		{"second layer", `@media (prefers-reduced-motion:no-preference) { .a { transition:opacity .2s cubic-bezier(.2,0,0,1), height .2s; } }`, moving},
		{"all", `@media (prefers-reduced-motion:no-preference) { .a { transition:all .2s; } }`, moving},
		{"property left out", `@media (prefers-reduced-motion:no-preference) { .a { transition:.2s ease; } }`, moving},
		{"duration alone", `@media (prefers-reduced-motion:no-preference) { .a { transition-duration:.2s; } }`, moving},
		{"property longhand", `@media (prefers-reduced-motion:no-preference) { .a { transition-property:opacity, color; } }`, moving},
		{"property from a variable", `@media (prefers-reduced-motion:no-preference) { .a { transition:var(--what) .2s; } }`, moving},
		{"keyframes move layout", `@media (prefers-reduced-motion:no-preference) { .a { animation:grow .2s; } }`, moving},
		{"keyframes defined in the guard", `@media (prefers-reduced-motion:no-preference) { .a { animation:slide .2s; } @keyframes slide { to { left:0; } } }`, moving},
		{"unknown keyframes", `@media (prefers-reduced-motion:no-preference) { .a { animation:rize .2s; } }`, "no @keyframes"},

		{"movement under reduce", `@media (prefers-reduced-motion:reduce) { .a { transition:transform .1s; } }`, "under Reduce motion"},
		{"moving keyframes under reduce", `@media (prefers-reduced-motion:reduce) { .a { animation:rise .1s; } }`, "under Reduce motion"},
		{"long fade under reduce", `@media (prefers-reduced-motion:reduce) { .a { transition:opacity .2s; } }`, "under Reduce motion"},
		{"endless fade under reduce", `@media (prefers-reduced-motion:reduce) { .a { animation:fade .1s infinite; } }`, "under Reduce motion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := readMotion([]stylesheet{{"page/x.css", tokens + tc.css}}).problems()
			if tc.want == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected: %v", got)
				}
				return
			}
			if len(got) == 0 {
				t.Fatalf("nothing reported, want %q", tc.want)
			}
			for _, p := range got {
				if !strings.Contains(p.text, tc.want) {
					t.Errorf("reported %q, want %q", p.text, tc.want)
				}
			}
		})
	}
}

type stylesheet struct{ name, css string }

// pageStylesheets returns every stylesheet of the page in the order it loads.
func pageStylesheets(t *testing.T) []stylesheet {
	t.Helper()
	index, err := pageFS.ReadFile("page/index.html")
	if err != nil {
		t.Fatal(err)
	}
	names, err := fs.Glob(pageFS, "page/*.css")
	if err != nil || len(names) == 0 {
		t.Fatalf("no stylesheets: %v", err)
	}
	var sheets []stylesheet
	for _, link := range regexp.MustCompile(`<link rel="stylesheet" href="/([^"]+)">`).FindAllSubmatch(index, -1) {
		name := "page/" + string(link[1])
		raw, err := pageFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		sheets = append(sheets, stylesheet{name, string(raw)})
		names = slices.DeleteFunc(names, func(n string) bool { return n == name })
	}
	// A section brings its own sheet, and what that sheet imports, when it is
	// opened first: they come after the linked ones.
	for _, name := range slices.Clone(names) {
		module, err := pageFS.ReadFile(strings.TrimSuffix(name, ".css") + ".js")
		if err != nil || !strings.Contains(string(module), "export function mountConsoleView(") {
			continue
		}
		raw, err := pageFS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, link := range regexp.MustCompile(`(?m)^@import url\("([^"]+)"\);`).FindAllSubmatch(raw, -1) {
			imported := "page/" + string(link[1])
			if !slices.Contains(names, imported) {
				continue
			}
			shared, err := pageFS.ReadFile(imported)
			if err != nil {
				t.Fatal(err)
			}
			sheets = append(sheets, stylesheet{imported, string(shared)})
			names = slices.DeleteFunc(names, func(n string) bool { return n == imported })
		}
		sheets = append(sheets, stylesheet{name, string(raw)})
		names = slices.DeleteFunc(names, func(n string) bool { return n == name })
	}
	if len(names) != 0 {
		t.Fatalf("neither index.html nor a section loads %v", names)
	}
	return sheets
}

type cssDecl struct {
	name, value string
	important   bool
}

type styleRule struct {
	file      string
	line      int
	at        []string // enclosing at-rules, lower case, without spaces
	selectors []string
	decls     []cssDecl
}

type motionSheet struct {
	rules           []styleRule         // in cascade order
	keyframes       map[string][]string // name to the properties it animates
	tokens, reduced map[string]string   // --motion-* on :root, plain and under Reduce motion
}

func readMotion(sheets []stylesheet) *motionSheet {
	m := &motionSheet{keyframes: map[string][]string{}, tokens: map[string]string{}, reduced: map[string]string{}}
	for _, s := range sheets {
		p := &cssParser{file: s.name, css: blankComments(s.css), out: m}
		p.block(nil, nil, "")
	}
	for _, r := range m.rules {
		if !slices.Equal(r.selectors, []string{":root"}) {
			continue
		}
		into := m.tokens
		if r.overridesUnderReduce() {
			into = m.reduced
		} else if len(r.at) != 0 {
			continue
		}
		for _, d := range r.decls {
			if strings.HasPrefix(d.name, "--motion-") {
				into[d.name] = d.value
			}
		}
	}
	return m
}

func (m *motionSheet) reducedToken(name string) string {
	if v, ok := m.reduced[name]; ok {
		return v
	}
	return m.tokens[name]
}

// blankComments keeps every offset, so line numbers stay right.
func blankComments(css string) string {
	b := []byte(css)
	for i := 0; i < len(b); i++ {
		if b[i] == '"' || b[i] == '\'' {
			i = stringEnd(css, i)
		} else if strings.HasPrefix(css[i:], "/*") {
			end := len(b)
			if n := strings.Index(css[i+2:], "*/"); n >= 0 {
				end = i + 2 + n + 2
			}
			for ; i < end; i++ {
				if b[i] != '\n' {
					b[i] = ' '
				}
			}
			i--
		}
	}
	return string(b)
}

// stringEnd returns the offset of the quote that closes the one at i.
func stringEnd(s string, i int) int {
	for j := i + 1; j < len(s); j++ {
		if s[j] == '\\' {
			j++
		} else if s[j] == s[i] {
			return j
		}
	}
	return len(s) - 1
}

type cssParser struct {
	file, css string
	pos       int
	out       *motionSheet
}

// block reads up to the closing brace: declarations, nested rules and at-rules.
func (p *cssParser) block(at, selectors []string, keyframes string) {
	rule := styleRule{file: p.file, at: at, selectors: selectors}
	index := len(p.out.rules)
	start, depth := p.pos, 0
	declare := func() {
		name, value, ok := strings.Cut(p.css[start:p.pos], ":")
		if !ok {
			return
		}
		name = strings.TrimSpace(name)
		if !strings.HasPrefix(name, "--") {
			name = strings.ToLower(name)
		}
		value, important := strings.CutSuffix(strings.ReplaceAll(strings.Join(strings.Fields(value), " "), "! important", "!important"), "!important")
		if keyframes != "" {
			p.out.keyframes[keyframes] = append(p.out.keyframes[keyframes], name)
			return
		}
		if rule.line == 0 {
			rule.line = p.lineOf(start)
		}
		rule.decls = append(rule.decls, cssDecl{name, strings.TrimSpace(value), important})
	}
	for ; p.pos < len(p.css); p.pos++ {
		switch c := p.css[p.pos]; {
		case c == '"' || c == '\'':
			p.pos = stringEnd(p.css, p.pos)
		case c == '(':
			depth++
		case c == ')':
			depth--
		case depth > 0:
		case c == ';':
			declare()
			start = p.pos + 1
		case c == '{':
			prelude := strings.Join(strings.Fields(p.css[start:p.pos]), " ")
			p.pos++
			lower := strings.ToLower(prelude)
			switch {
			case strings.HasPrefix(lower, "@keyframes ") || strings.HasPrefix(lower, "@-webkit-keyframes "):
				name := strings.Trim(prelude[strings.Index(prelude, " ")+1:], `"'`)
				if _, ok := p.out.keyframes[name]; !ok {
					p.out.keyframes[name] = nil
				}
				p.block(at, nil, name)
			case keyframes != "":
				p.block(at, nil, keyframes)
			case strings.HasPrefix(lower, "@"):
				p.block(append(slices.Clone(at), strings.ReplaceAll(lower, " ", "")), selectors, "")
			default:
				p.block(at, nestSelectors(selectors, splitTop(prelude, ',')), "")
			}
			start = p.pos + 1
		case c == '}':
			declare()
			p.keep(index, rule)
			return
		}
	}
	p.keep(index, rule)
}

// keep places a rule before the rules nested in it, as the cascade does.
func (p *cssParser) keep(index int, rule styleRule) {
	if len(rule.decls) != 0 {
		p.out.rules = slices.Insert(p.out.rules, index, rule)
	}
}

func (p *cssParser) lineOf(offset int) int {
	text := p.css[offset:]
	offset += len(text) - len(strings.TrimLeft(text, " \t\r\n"))
	return 1 + strings.Count(p.css[:offset], "\n")
}

func nestSelectors(parents, own []string) []string {
	if len(parents) == 0 {
		return own
	}
	var out []string
	for _, parent := range parents {
		for _, s := range own {
			if strings.Contains(s, "&") {
				out = append(out, strings.ReplaceAll(s, "&", parent))
			} else {
				out = append(out, parent+" "+s)
			}
		}
	}
	return out
}

// splitTop splits outside of brackets and strings and drops empty parts.
func splitTop(s string, sep byte) []string {
	var out []string
	start, depth := 0, 0
	add := func(end int) {
		if part := strings.TrimSpace(s[start:end]); part != "" {
			out = append(out, part)
		}
		start = end + 1
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\'':
			i = stringEnd(s, i)
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			depth--
		case c == sep && depth == 0:
			add(i)
		}
	}
	if start < len(s) {
		add(len(s))
	}
	return out
}

// onlyWithMotion: the rule applies only while the system does not ask for less motion.
func (r styleRule) onlyWithMotion() bool {
	return slices.ContainsFunc(r.at, func(a string) bool {
		return strings.HasPrefix(a, "@media") && strings.Contains(a, "(prefers-reduced-motion:no-preference)") &&
			!strings.Contains(a, ",") && !strings.Contains(a, ")or(") && !strings.Contains(a, "not")
	})
}

func (r styleRule) underReduce() bool {
	return slices.ContainsFunc(r.at, func(a string) bool {
		return strings.Contains(a, "(prefers-reduced-motion:reduce)") || strings.Contains(a, "(prefers-reduced-motion)")
	})
}

// overridesUnderReduce: the rule applies whenever Reduce motion is on, with no other condition.
func (r styleRule) overridesUnderReduce() bool {
	return len(r.at) == 1 && (r.at[0] == "@media(prefers-reduced-motion:reduce)" || r.at[0] == "@media(prefers-reduced-motion)")
}

// cssMotion is what one rule sets for transitions or for animations.
type cssMotion struct {
	set       bool
	names     []string // transitioned properties, or keyframes; none when switched off
	durations []string
	endless   bool
	important bool
}

var motionKeywords = map[string]bool{
	"ease": true, "linear": true, "ease-in": true, "ease-out": true, "ease-in-out": true, "step-start": true, "step-end": true,
	"allow-discrete": true, "infinite": true, "normal": true, "reverse": true, "alternate": true, "alternate-reverse": true,
	"forwards": true, "backwards": true, "both": true, "running": true, "paused": true,
}

// motion reads the rule's "transition" or "animation" declarations, longhands included.
func (m *motionSheet) motion(r styleRule, kind string) cssMotion {
	var out cssMotion
	token := m.tokens
	if r.underReduce() {
		token = map[string]string{}
		for name := range m.tokens {
			token[name] = m.reducedToken(name)
		}
	}
	resolve := func(word string) string {
		if inner, ok := strings.CutPrefix(word, "var("); ok {
			name, _, _ := strings.Cut(strings.TrimSuffix(inner, ")"), ",")
			if v, ok := token[strings.TrimSpace(name)]; ok {
				return v
			}
		}
		return word
	}
	longhand := map[string]string{"transition": "transition-property", "animation": "animation-name"}[kind]
	for _, d := range r.decls {
		switch strings.TrimPrefix(strings.TrimPrefix(d.name, "-webkit-"), "-moz-") {
		case kind:
			out = cssMotion{set: true, important: out.important || d.important}
			for _, layer := range splitTop(d.value, ',') {
				name, duration := "", ""
				for _, word := range splitTop(layer, ' ') {
					word = resolve(word)
					if _, ok := milliseconds(word); ok {
						if duration == "" {
							duration = word
						}
						continue
					}
					out.endless = out.endless || word == "infinite"
					_, err := strconv.ParseFloat(word, 64)
					isEasing := strings.Contains(word, "(") && !strings.HasPrefix(word, "var(")
					if !motionKeywords[word] && !isEasing && err != nil {
						name = word
					}
				}
				if name == "none" {
					continue
				}
				if name == "" && kind == "transition" {
					name = "all"
				}
				out.names = append(out.names, name)
				out.durations = append(out.durations, duration)
			}
		case longhand:
			out.set, out.important = true, out.important || d.important
			out.names = slices.DeleteFunc(splitTop(d.value, ','), func(n string) bool { return n == "none" })
		case kind + "-duration":
			out.important = out.important || d.important
			out.durations = nil
			for _, v := range splitTop(d.value, ',') {
				out.durations = append(out.durations, resolve(v))
			}
			if !out.set && kind == "transition" {
				// Without a property of its own the rule times every property.
				out.set, out.names = true, []string{"all"}
			}
		case "animation-iteration-count":
			out.endless = kind == "animation" && strings.Contains(d.value, "infinite")
		}
	}
	return out
}

func milliseconds(s string) (float64, bool) {
	scale := 1.0
	number, ok := strings.CutSuffix(s, "ms")
	if !ok {
		if number, ok = strings.CutSuffix(s, "s"); !ok {
			return 0, false
		}
		scale = 1000
	}
	v, err := strconv.ParseFloat(number, 64)
	return v * scale, err == nil
}

type motionProblem struct {
	file               string
	line               int
	selector, property string
	text               string
}

func (p motionProblem) String() string {
	return fmt.Sprintf("%s:%d %s: %s", p.file, p.line, p.selector, p.text)
}

func (m *motionSheet) problems() []motionProblem {
	var out []motionProblem
	for i, r := range m.rules {
		for _, kind := range []string{"transition", "animation"} {
			mo := m.motion(r, kind)
			if len(mo.names) == 0 {
				continue
			}
			selector := strings.Join(r.selectors, ", ")
			report := func(property, format string, args ...any) {
				out = append(out, motionProblem{r.file, r.line, selector, property, fmt.Sprintf(format, args...)})
			}
			properties, known := m.moved(mo, kind)
			if !known {
				report("", "the animation has no @keyframes: %s", strings.Join(mo.names, ", "))
				continue
			}
			if r.underReduce() {
				if !shortFade(mo, properties) {
					report("", "under Reduce motion a %s may only be none or one fade of at most %dms", kind, reducedFadeCap)
				}
				continue
			}
			for _, property := range properties {
				// translate is transform by another name. visibility moves nothing:
				// it only keeps what fades out in place until the fade is over.
				if !slices.Contains([]string{"transform", "translate", "opacity", "visibility"}, property) {
					report(property, "the %s moves %s; only transform and opacity may move", kind, property)
				}
			}
			if !r.onlyWithMotion() && !m.overridden(i, kind, mo.important) {
				report("", "the %s is not guarded for Reduce motion: put it in @media (prefers-reduced-motion:no-preference), or set the same selector to none under reduce, later", kind)
			}
		}
	}
	return out
}

// moved lists the properties a motion changes; known is false for a missing @keyframes.
func (m *motionSheet) moved(mo cssMotion, kind string) (properties []string, known bool) {
	if kind == "transition" {
		return mo.names, true
	}
	for _, name := range mo.names {
		frames, ok := m.keyframes[strings.Trim(name, `"'`)]
		if !ok {
			return nil, false
		}
		for _, property := range frames {
			// These two say how a keyframe plays, not what it moves.
			if property != "animation-timing-function" && property != "animation-composition" && !slices.Contains(properties, property) {
				properties = append(properties, property)
			}
		}
	}
	return properties, true
}

func shortFade(mo cssMotion, properties []string) bool {
	if mo.endless || len(mo.durations) == 0 {
		return false
	}
	for _, d := range mo.durations {
		if ms, ok := milliseconds(d); !ok || ms > reducedFadeCap {
			return false
		}
	}
	return !slices.ContainsFunc(properties, func(p string) bool { return p != "opacity" })
}

// overridden: every selector of rule i is set again under Reduce motion, later in
// the cascade. What it is set to is checked where that rule is read.
func (m *motionSheet) overridden(i int, kind string, important bool) bool {
	for _, selector := range m.rules[i].selectors {
		if !slices.ContainsFunc(m.rules[i+1:], func(r styleRule) bool {
			if !r.overridesUnderReduce() || !slices.Contains(r.selectors, selector) {
				return false
			}
			mo := m.motion(r, kind)
			return mo.set && (mo.important || !important)
		}) {
			return false
		}
	}
	return true
}
