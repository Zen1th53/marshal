package usage

import (
	"strings"
	"time"
)

const windowLabelSeparator = " · "

// Some providers report one limit per model family (agy: "Gemini",
// "Claude and GPT", "Gemini 4 Argon", each with a 5-hour and a weekly
// window); others one limit for every model (codex, claude: "5h", "wk").
// A family window is labelled "<family> <kind>". The rule here is the one
// both the dispatcher and the Board use, so a provider the Board calls
// usable for a model is the provider the dispatcher sends that model's task
// to.

// SplitLabel is a window label as its family and its kind: "Claude and GPT
// wk" is ("Claude and GPT", "wk"), "5h" is ("", "5h").
func SplitLabel(label string) (family, kind string) {
	if name, window, ok := strings.Cut(label, windowLabelSeparator); ok {
		return name, window
	}
	if sp := strings.LastIndex(label, " "); sp >= 0 {
		return label[:sp], label[sp+1:]
	}
	return "", label
}

// KindName is a window kind in plain words: "wk" is "weekly"; "5h" and
// any other length ("90m") stay as they are.
func KindName(kind string) string {
	kind = HumaneWindow(kind)
	if kind == "wk" {
		return "weekly"
	}
	return kind
}

// ReasonNotSignedIn is the reason of a provider whose limits report asked
// for authentication instead (agy prints a sign-in URL and waits). Only
// this constant is kept, never what the CLI printed.
const ReasonNotSignedIn = "not signed in"

// agyAsksToSignIn reports whether agy's output is a sign-in prompt.
func agyAsksToSignIn(out []byte) bool {
	s := strings.ToLower(string(out))
	return strings.Contains(s, "authentication required") || strings.Contains(s, "please sign in") || strings.Contains(s, "not signed in")
}

// familyMatch is how many characters of model the family names (its longest
// covering part); 0 when it does not cover model.
func familyMatch(family, model string) int {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	if m == "" {
		return 0
	}
	best := 0
	for _, part := range strings.Split(strings.ToLower(family), " and ") {
		slug := strings.Join(strings.Fields(part), "-")
		if slug == "" {
			continue
		}
		if (m == slug || strings.HasPrefix(m, slug+"-") || strings.HasPrefix(m, slug+".")) && len(slug) > best {
			best = len(slug)
		}
	}
	return best
}

// grouped reports whether the quota's windows are per family.
func (q Quota) grouped() bool {
	if q.Provider == "codex" {
		// A named Codex bucket is not an agy-style model family.
		return false
	}
	for _, w := range q.Windows {
		if f, _ := SplitLabel(w.Label); f != "" {
			return true
		}
	}
	return false
}

// ModelWindows is the windows that limit model: every window of a provider
// whose limits are not per family; of one whose limits are, the windows of
// the most specific family that covers model. agy runs a Gemini 4 Argon
// model on its own "Gemini 4 Argon" group when that group is reported, any
// other gemini-* model on "Gemini", claude-* and gpt-* on "Claude and GPT".
// matched is false when the quota is per family and no family covers model
// (or model is ""): the windows then say nothing about it.
func (q Quota) ModelWindows(model string) (wins []Window, matched bool) {
	if q.Provider == "opencode" && len(q.Windows) > 0 && q.Windows[0].LimitID == "opencode-go" {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "opencode-go/") {
			return q.Windows, true
		}
		return nil, false
	}
	if !q.grouped() {
		return q.bucketWindows(model), true
	}
	best := 0
	for _, w := range q.Windows {
		if f, _ := SplitLabel(w.Label); f != "" {
			best = max(best, familyMatch(f, model))
		}
	}
	if best == 0 {
		return nil, false
	}
	for _, w := range q.Windows {
		if f, _ := SplitLabel(w.Label); f != "" && familyMatch(f, model) == best {
			wins = append(wins, w)
		}
	}
	return wins, true
}

// bucketWindows is, for a provider whose limits are buckets (Codex), the
// windows of the bucket whose model is model, else the main bucket's. A
// bucket's model matches only exactly: gpt-5.3-codex never takes the
// gpt-5.3-codex-spark bucket, nor the reverse.
func (q Quota) bucketWindows(model string) []Window {
	var own, main []Window
	slug := modelSlug(model)
	for _, w := range q.Windows {
		switch {
		case w.LimitID == "":
			main = append(main, w)
		case w.LimitModel != "" && slug != "" && modelSlug(w.LimitModel) == slug:
			own = append(own, w)
		}
	}
	if len(own) > 0 {
		return own
	}
	return main
}

// modelSlug is a model id compared across providers: lower case, without a
// vendor/ prefix.
func modelSlug(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	return m
}

// HasModelSpecificWindows reports whether the model has a family or a
// named bucket of its own, including when its figures have reset.
func (q Quota) HasModelSpecificWindows(model string) bool {
	windows, matched := q.ModelWindows(model)
	if q.grouped() {
		return matched
	}
	return len(windows) > 0 && windows[0].LimitID != ""
}

// ModelBinding is the known window closest to its limit among the windows
// that limit model, as Binding is for every window. ok is false when the
// quota is not known, no window limits model, or none of those is known.
func (q Quota) ModelBinding(model string) (Window, bool) {
	return q.ModelBindingAt(model, time.Time{})
}

// ModelBindingAt is ModelBinding among the windows that have not reset by
// now; a zero now skips no window.
func (q Quota) ModelBindingAt(model string, now time.Time) (Window, bool) {
	if !q.Known {
		return Window{}, false
	}
	wins, matched := q.ModelWindows(model)
	if !matched {
		return Window{}, false
	}
	return tightest(wins, now, true)
}

// SourceNotReported is the source of a limit the provider's CLI does not
// report: it is shown as not reported, never as a number.
const SourceNotReported = "not reported by the CLI"

// SourceNotChecked is the source of a provider whose limits MARSHAL does not
// read at all.
const SourceNotChecked = "not checked"

const (
	ReasonDisabled           = "disabled"
	ReasonQuotaDenied        = "usage access denied"
	ReasonQuotaFailed        = "usage request failed"
	ReasonQuotaCredentials   = "usage credentials unreadable"
	ReasonGoKeyRejected      = "OpenCode Go key rejected"
	ClaudeLimitsNotReported  = "Claude has not reported limits"
	OpencodeLimitsNotExposed = "Limits not exposed by opencode"
)

// Source is where the quota's figures came from, in a few words; for a quota
// with no figures, why there are none.
func (q Quota) Source() string {
	if q.Known && q.From != "" {
		return q.From
	}
	if q.Known {
		switch q.Provider {
		case "codex":
			return "codex session log"
		case "claude":
			return "claude usage report"
		case "agy":
			return "agy /usage"
		}
		return q.Provider
	}
	switch q.Reason {
	case ReasonDisabled:
		return "agy /usage"
	case NotExposed:
		if q.Provider == "opencode" {
			return OpencodeLimitsNotExposed
		}
		if len(q.Offer) > 0 {
			return "agy models"
		}
		return SourceNotChecked
	case "", ReasonNoFile, ReasonNotReported:
		if q.Provider == "claude" {
			return ClaudeLimitsNotReported
		}
		if len(q.Offer) > 0 {
			return "agy models"
		}
		return SourceNotReported
	case ReasonNotSignedIn:
		return "not signed in"
	case ReasonStale:
		return "last report too old"
	case ReasonReset:
		return "reset since last report"
	}
	return "unreadable: " + q.Reason
}
