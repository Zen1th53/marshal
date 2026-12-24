package console

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/board/vm"
	"github.com/Zen1th53/marshal/internal/redaction"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/rivo/uniseg"
)

// StatusEditor starts with the caller's decoded preference. Selection follows
// the segment being moved, including when that segment is disabled.
type StatusEditor struct {
	Preference settingscatalog.ConsolePreference
	Open       bool
	Selected   int
}

// Update takes normalized keys after higher-priority handlers. Only edited
// indicates a preference change. The caller owns permissions and persistence.
func (e StatusEditor) Update(keys bool, key string) (next StatusEditor, handled, edited bool) {
	if !keys {
		return e, false, false
	}
	if key == "S" || e.Open && key == "esc" {
		e.Open = !e.Open
		return e, true, false
	}
	if !e.Open {
		return e, false, false
	}
	layout := e.Preference.Layout
	if len(key) == 1 && key[0] >= '1' && key[0] <= '4' {
		e.Preference.Layout = vm.StatusPresets()[key[0]-'1'].Layout
		e.Selected = 0
		return e, true, !slices.Equal(layout, e.Preference.Layout)
	}
	i := e.Selected
	if i < 0 || i >= len(layout) {
		return e, false, false
	}
	switch key {
	case " ":
		e.Preference.Layout = slices.Clone(layout)
		e.Preference.Layout[i].Enabled = !layout[i].Enabled
	case "up", "down", "j", "k", "J", "K", "shift+up", "shift+down":
		delta := 1
		if key == "up" || key == "k" || key == "K" || key == "shift+up" {
			delta = -1
		}
		j := min(len(layout)-1, max(0, i+delta))
		e.Selected = j
		if i == j || key == "up" || key == "down" || key == "j" || key == "k" {
			return e, true, false
		}
		l := slices.Clone(layout)
		l[i], l[j] = l[j], l[i]
		e.Preference.Layout = l
	default:
		return e, false, false
	}
	return e, true, true
}

type StatusView struct {
	Cells func(id string, start, end int) // relative to the body after the focus badge
	Spots func(StatusSpot)                // relative to the rows of Panel
	StatusEditor
	Keys, ASCII, Light, Plain bool
	// Checkout facts that replace those of the Board, when given. The delivery
	// target may differ.
	Branch string
	Dirty  *int
}

func (v StatusView) glyph(s, ascii string) string {
	if v.ASCII {
		return ascii
	}
	return s
}

var statusFlagBoundary = regexp.MustCompile(`[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]+-`)

func compactStatusText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, s)
}

func statusText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	// A partial loopback match can consume the prefix needed to recognize
	// the full credential. Compare independent masks before flattening rows.
	if strings.Contains(s, "?") {
		masked := redaction.RedactBoardLinks(s)
		for _, normalize := range []func(string) string{redaction.StripDiagnosticControls, compactStatusText} {
			if redaction.RedactBoardLinks(normalize(s)) != normalize(masked) {
				return redaction.Marker
			}
		}
		s = masked
	}
	singleLine := func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}
	line := strings.Map(singleLine, s)
	// A control can separate a flag from its prefix or interrupt a token.
	// Strip invisible formatting both with and without those boundaries.
	// Also check the original rows for independently valid JSON labels.
	strippedLine := redaction.StripDiagnosticControls(line)
	forms := []string{line, strippedLine, redaction.StripDiagnosticControls(s), s}
	// The same control can precede a flag and split its name. Keep the
	// leading boundary while joining the interrupted name for detection.
	// Separators kept above can also split a credential without a flag.
	var bounded string
	if line != s || strippedLine != line {
		bounded = s
		var splits []string
		if strings.Contains(s, "-") {
			bounded = statusFlagBoundary.ReplaceAllString(s, " -")
			// A control can also end the joined name before its value.
			var ok bool
			if splits, ok = statusFlagSplits(bounded); !ok {
				return redaction.Marker
			}
		}
		forms = append(forms, compactStatusText(bounded))
		forms = append(forms, splits...)
	}
	result, found := line, false
	for i, form := range forms {
		if slices.Contains(forms[:i], form) {
			continue
		}
		masked := redaction.PrivateWithoutHome(form)
		if masked == form {
			continue
		}
		if found {
			// Different matches have no reliable shared offsets.
			if redaction.StripDiagnosticControls(strings.Map(singleLine, masked)) != redaction.StripDiagnosticControls(result) {
				return redaction.Marker
			}
			continue
		}
		if strings.ContainsRune(s, '\u200d') && !strings.ContainsRune(form, '\u200d') {
			source, strip := s, redaction.StripDiagnosticControls
			if form == strippedLine {
				source = line
			} else if bounded != "" && form == compactStatusText(bounded) {
				source, strip = bounded, compactStatusText
			}
			masked = preserveStatusEmoji(source, masked, strip)
		}
		result = strings.Map(singleLine, masked)
		if result != masked {
			// Flattening a masked row can expose another flag boundary.
			result = redaction.PrivateWithoutHome(result)
		}
		found = true
	}
	return strings.TrimSpace(result)
}

// statusFlagMaxSplits bounds the forms checked for one label. A label
// with more interrupted flag names is masked whole.
const statusFlagMaxSplits = 16

func isStatusControl(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}

func isStatusFlagName(c byte) bool {
	return c == '_' || c == '-' || c >= '0' && c <= '9' || c|0x20 >= 'a' && c|0x20 <= 'z'
}

// statusFlagSplits returns one form per control run inside a flag token,
// with that run read as the name-to-value boundary and the other runs in
// flag tokens removed. Runs elsewhere, such as joiners in emoji, stay.
func statusFlagSplits(s string) ([]string, bool) {
	var runs [][2]int
	for i := 0; i < len(s); i++ {
		if s[i] != '-' || i > 0 && !unicode.IsSpace(rune(s[i-1])) && strings.IndexByte("\"'`([{=,:;|&", s[i-1]) < 0 {
			continue
		}
		j := i
		for j < len(s) {
			if isStatusFlagName(s[j]) {
				j++
				continue
			}
			k := j
			for k < len(s) {
				r, n := utf8.DecodeRuneInString(s[k:])
				if r == ' ' || !isStatusControl(r) {
					break
				}
				k += n
			}
			if k == j || k == len(s) || !isStatusFlagName(s[k]) {
				break
			}
			runs = append(runs, [2]int{j, k})
			j = k
		}
		i = j
	}
	if len(runs) > statusFlagMaxSplits {
		return nil, false
	}
	var forms []string
	for _, boundary := range runs {
		var b strings.Builder
		start := 0
		for _, run := range runs {
			b.WriteString(s[start:run[0]])
			if run == boundary {
				b.WriteByte(' ')
			}
			start = run[1]
		}
		b.WriteString(s[start:])
		forms = append(forms, b.String())
	}
	return forms, true
}

// Keep joiners inside emoji only if the result agrees with the fully
// stripped mask. A joiner can also be part of a concealed credential.
func preserveStatusEmoji(s, masked string, strip func(string) string) string {
	var b strings.Builder
	g := uniseg.NewGraphemes(s)
	for g.Next() {
		cluster := g.Str()
		if g.Width() == 2 && strings.ContainsRune(cluster, '\u200d') {
			b.WriteString(cluster)
		} else {
			b.WriteString(strip(cluster))
		}
	}
	if candidate := redaction.PrivateWithoutHome(b.String()); strip(candidate) == masked {
		return candidate
	}
	return masked
}

// statusLinkMarker is the indicator RedactBoardLinks leaves for a hidden
// Board credential.
const statusLinkMarker = "?t=…"

// label masks a field. In ASCII mode the generated link indicator uses
// ASCII too, before any width is measured.
func (v StatusView) label(s string) string {
	s = statusText(s)
	if v.ASCII {
		s = strings.ReplaceAll(s, statusLinkMarker, "?t="+v.glyph("…", "~"))
	}
	return s
}

type statusReadings struct {
	text               map[string]string
	status             vm.ConsoleStatus
	shortTask, workers string
	shortTurn          string
	// The branch element: its name, then the parts that give way first.
	branch, dirty, added, removed, pull string
	answer                              string // what the last answer took
	atCap                               bool   // no worker place is free
}

// branchText joins the parts of the branch element.
func (r statusReadings) branchText(short bool) string {
	s := r.branch + r.dirty
	if !short {
		s += r.added + r.removed + r.pull
	}
	return s
}

// checkout reads the branch element. A figure that is not known, or that is
// nothing, is left out.
func (v StatusView) checkout(r *statusReadings) {
	var repo vm.RepoStatus
	if r.status.Repo != nil {
		repo = *r.status.Repo
	}
	if v.Branch != "" {
		repo = vm.RepoStatus{Branch: v.Branch, Dirty: v.Dirty}
	}
	if r.branch = v.label(repo.Branch); r.branch == "" {
		return
	}
	figure := func(sign string, n *int) string {
		if n == nil || *n <= 0 {
			return ""
		}
		return fmt.Sprintf(" %s%d", sign, *n)
	}
	r.dirty, r.added, r.removed = figure("?", repo.Dirty), figure("+", repo.Added), figure(v.glyph("−", "-"), repo.Removed)
	if repo.PullRequest > 0 {
		r.pull = v.glyph(" · ", " - ") + fmt.Sprintf("PR #%d", repo.PullRequest)
	}
}

// The projection already selected the account, masked its name and checked
// access and freshness. Only translate generated glyphs for ASCII terminals.
func (v StatusView) quotaText(s string) string {
	if v.ASCII {
		return strings.NewReplacer(" · ", " - ", "·", " ", "…", "~").Replace(s)
	}
	return s
}

func (v StatusView) quota(status vm.ConsoleStatus, tier vm.StatusTier, beside bool) (limits, resets string, tone vm.Tone) {
	l, r := status.Limits, status.Resets
	if l != nil {
		limits = v.quotaText([...]string{l.Full, l.Medium, l.Short}[tier])
	}
	if r == nil {
		return limits, "", vm.ToneNone
	}
	if beside && l != nil && l.Timed && tier == vm.StatusFull {
		if alt := r.BesideLimits; alt != nil {
			return limits, v.quotaText(alt.Full), alt.Tone
		}
		return limits, "", vm.ToneNone
	}
	return limits, v.quotaText([...]string{r.Full, r.Medium, r.Short}[tier]), r.Tone
}

// values is shared by the editor previews and the fitted line.
func (v StatusView) values(b vm.Board) statusReadings {
	r := statusReadings{status: vm.ProjectConsole(b).Status}
	m, p, h := b.Marshal, b.Plan, b.System
	// Each field can be structured JSON. Check the join too, since a
	// flag in the provider can take its value from the model.
	engine := statusText(m.Provider) + " " + statusText(m.Model)
	if strings.TrimSpace(m.Model) != "" && strings.TrimSpace(m.Effort) != "" {
		engine += v.glyph(" · ", " - ") + statusText(m.Effort)
	}
	if connection := statusText(m.Connection); strings.TrimSpace(connection) != "" {
		engine += v.glyph(" · ", " - ") + connection
	}
	v.checkout(&r)
	out := map[string]string{
		"engine": v.label(engine),
		"path":   v.label(b.Top.Project),
		"branch": r.branchText(false),
	}
	r.text = out
	out["limits"], out["resets"], _ = v.quota(r.status, vm.StatusFull, false)
	if rate := r.status.Rate; rate != nil {
		out["rate"] = fmt.Sprintf("%d t/s", *rate)
		if *rate == 0 {
			out["rate"] = "<1 t/s"
		}
	}
	if t := r.status.Turn; t != nil && !b.Now.IsZero() {
		full, short := vm.TurnText(*t, b.Now)
		out["turn"], r.shortTurn = v.quotaText(full), short
	}
	if b.Top.ChooseWorkMode {
		out["mode"] = "choose mode"
	} else if b.Top.WorkMode == "auto" || b.Top.WorkMode == "manual" {
		out["mode"] = b.Top.WorkMode
	}
	if m.Provider != "" {
		for _, l := range b.Limits {
			if l.Provider == m.Provider && l.Dispatch {
				if l.State != vm.LimitNotSignedIn && l.State != vm.LimitNotInstalled && !l.Stale && l.Err == "" {
					out["plan"] = v.label(l.Plan)
				}
				break
			}
		}
	}
	if out["mode"] == "manual" && !b.LastRun && r.status.Tasks != nil {
		_, short := b.Top.DoneCounts(p.Done, p.Total)
		r.shortTask = short
		out["task"] = short
		if b.Top.Built == 0 && b.Top.Failed == 0 {
			n := int(math.Round(5 * float64(p.Done) / float64(p.Total)))
			out["task"] += " " + strings.Repeat(v.glyph("█", "#"), n) + strings.Repeat(v.glyph("░", "-"), 5-n)
		}
		if b.Top.Workers > 0 && b.Lanes.Max > 0 {
			r.workers = v.glyph(" · ", " - ") + fmt.Sprintf("workers %d/%d", b.Top.Workers, b.Lanes.Max)
			out["task"] += r.workers
			r.atCap = b.Top.Workers >= b.Lanes.Max
		}
	}
	if r.status.ContextPct != nil {
		n := (6*m.ContextPct + 50) / 100
		bar := v.glyph("━", "-")
		out["ctx"] = fmt.Sprintf("%s%d%%%s", strings.Repeat(bar, n), m.ContextPct, strings.Repeat(bar, 6-n))
	}
	if r.status.Tokens != nil {
		out["tokens"] = vm.TokenCount(*r.status.Tokens) + " tok"
		r.answer = v.quotaText(r.status.Answer)
	}
	// Use the host view's warm range. A guard without a reading is not
	// a temperature measurement.
	switch {
	case h.TempC >= 70 || h.ThermalGuard && h.TempC > 0:
		out["host"] = strconv.Itoa(h.TempC) + v.glyph("°C", "C")
	case h.CPUPct >= 75 && h.CPUPct <= 100:
		out["host"] = fmt.Sprintf("cpu %d%%", h.CPUPct)
	}
	clock := b.Top.Clock
	if clock.IsZero() {
		clock = b.Now
	}
	if !clock.IsZero() {
		out["time"] = clock.Format("15:04")
	}
	return r
}
