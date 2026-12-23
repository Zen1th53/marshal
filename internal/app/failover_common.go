package app

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/marshal/driver"
	"github.com/Zen1th53/marshal/internal/opencodecli"
)

type providerDispatch struct {
	model    string
	modelErr error
	choice   *marshal.WorkerChoice
	commit   func(int64) (int64, error)
	// spent is the model this provider would run if it had limit left.
	spent string
}

// admitProviderDispatch records a provider change immediately for ordinary dispatch.
func (s *MarshalService) admitProviderDispatch(ctx context.Context, runID string, run *marshal.Run, rev int64, index int, brief string) (int64, providerDispatch, error) {
	admission, err := s.prepareProviderDispatch(ctx, runID, run, index, brief)
	if err != nil || admission.commit == nil {
		return rev, admission, err
	}
	rev, err = admission.commit(rev)
	admission.commit = nil
	return rev, admission, err
}

func modelHealthKey(provider, modelName string) string {
	return "model:" + marshalHarnessName(normalizeProvider(provider)) + "/" + modelName
}

func modelLimited(provider, modelName string, now time.Time) bool {
	_, cooling := providerHealth.Cooling(modelHealthKey(provider, modelName), now)
	return cooling
}

var (
	rxRetryAfter = regexp.MustCompile(`(?i)retry[- ]after[:\s]+(\d+)(?:s)?\b`)
	rxResetsIn   = regexp.MustCompile(`(?i)(?:resets?\s+in|retry[- ]after|try\s+again\s+in)[:\s]+(?:about\s+)?(\d+)\s*(seconds?|secs?|s|minutes?|mins?|m|hours?|hrs?|h|days?|d)\b`)
	rxResetsMore = regexp.MustCompile(`(?i)^[\s,]*(?:and\s+)?(\d+)\s*(seconds?|secs?|s|minutes?|mins?|m|hours?|hrs?|h|days?|d)\b`)
	rxResetsAt   = regexp.MustCompile(`(?i)resets?\s+at\s+([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?(?:Z|[+-][0-9]{2}:[0-9]{2}))`)
)

const defaultCooldown = 30 * time.Minute

type providerLimitError struct {
	error
	resetAt time.Time
}

func (e *providerLimitError) Unwrap() error { return e.error }

// workerStalledText begins the reason of a worker that hung. It is moved like a
// limited one, but it reached no limit.
const workerStalledText = "worker stalled: no output or worktree change for "

func workerStalled(reason string) bool {
	return strings.HasPrefix(strings.ToLower(reason), workerStalledText)
}

// classifyProviderLimit inspects worker execution error and output to determine
// if the run ended on a provider usage or rate limit, extracting the reason and cooldown.
func classifyProviderLimit(err error, handin marshal.HandIn, h *driver.Handle) (bool, string, time.Duration) {
	return classifyProviderLimitAt(err, handin, h, time.Now())
}

func classifyProviderLimitAt(err error, handin marshal.HandIn, h *driver.Handle, now time.Time) (bool, string, time.Duration) {
	// Detection reads the raw text; every reason that is kept is masked.
	fullText, failed := workerFailureTextFrom(err, handin, h, true)
	if isProviderAuthFailure(fullText) {
		return false, "", 0
	}
	lower := strings.ToLower(fullText)
	if failed && providerLimitFallback && strings.Contains(lower, workerStalledText) {
		maskedText, _ := workerFailureTextFrom(err, handin, h, false)
		for _, line := range strings.Split(maskedText, "\n") {
			if i := strings.Index(strings.ToLower(line), workerStalledText); i >= 0 {
				return true, redactWorkerDiagnostic(strings.TrimSpace(line[i:])), 0
			}
		}
	}

	// Only real limit text counts: informational JSON events such as a
	// rate_limit_event with status "allowed" are dropped first.
	limitText := providerLimitText(fullText)
	var limitErr *providerLimitError
	var streamErr *opencodecli.StreamError
	if !errors.As(err, &streamErr) && h != nil {
		_, runErr, _ := h.Outcome()
		errors.As(runErr, &streamErr)
	}
	isLimit := errors.As(err, &limitErr) || lineNamesLimit(strings.ToLower(limitText)) || streamErr != nil && streamErr.RateLimit

	if !isLimit || !failed {
		return false, "", 0
	}

	maskedFull, _ := workerFailureTextFrom(err, handin, h, false)
	reason := extractLimitReason(providerLimitText(maskedFull))
	if limitErr != nil && !limitErr.resetAt.IsZero() {
		return true, reason, max(limitErr.resetAt.Sub(now), 0)
	}
	if streamErr != nil && streamErr.RetryAfter > 0 {
		return true, reason, streamErr.RetryAfter
	}
	return true, reason, parseCooldown(limitText, now)
}

// limitMarkers name a provider rate or usage limit in lowercased output;
// editionLimitMarkers adds edition-specific wording.
var limitMarkers = []string{"usage limit", "usage-limit", "rate limit", "rate-limit", "rate_limit", "quota"}

func lineNamesLimit(lower string) bool {
	for _, m := range append(limitMarkers, editionLimitMarkers...) {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

func extractLimitReason(text string) string {
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if lineNamesLimit(lower) {
			return boundedRedacted(redactWorkerDiagnostic(trimmed), 120)
		}
	}
	return "provider rate or usage limit exceeded"
}

func parseCooldown(text string, now time.Time) time.Duration {
	d, _ := parseCooldownFound(text, now)
	return d
}

// parseCooldownFound reads a provider's reset time from its message:
// "Resets in 103h", "Retry-After: 120", "resets at <RFC3339>", "reset at
// 5:03 AM" or "resets 3pm" (next such clock time, local unless it names a zone),
// "try again in 2 hours", "try again after 2026-10-30 05:03" and "today's free
// messages" without a time (next
// local midnight). It reports false and the default when none is named.
func parseCooldownFound(text string, now time.Time) (time.Duration, bool) {
	d, ok := parseCooldownText(text, now)
	if !ok {
		return defaultCooldown, false
	}
	return d, true
}

func parseCooldownText(text string, now time.Time) (time.Duration, bool) {
	// The private edition also reads a compound reset such as agy's
	// "Resets in 100h11m27s"; the public edition keeps its parsing.
	if providerLimitFallback {
		if d, ok := parseCompoundResetsIn(text); ok {
			return d, true
		}
	}
	if d, ok := parseTryAgainAfter(text, now); ok {
		return d, true
	}
	if d, ok := parseClockReset(text, now); ok {
		return d, true
	}
	d := parseCooldownLegacy(text, now)
	if d != defaultCooldown || rxResetsIn.MatchString(text) || rxRetryAfter.MatchString(text) {
		return d, true
	}
	if rxToday.MatchString(text) {
		y, m, day := now.Date()
		return time.Date(y, m, day+1, 0, 0, 0, 0, now.Location()).Sub(now), true
	}
	return defaultCooldown, false
}

// rxResetsInCompound matches a reset written as a Go-style duration with at
// least two units, e.g. "Resets in 100h11m27s" or "resets in 3m20s".
var rxResetsInCompound = regexp.MustCompile(`(?i)resets?\s+in[:\s]+((?:\d+h)?(?:\d+m)?(?:\d+s)?)\b`)

func parseCompoundResetsIn(text string) (time.Duration, bool) {
	m := rxResetsInCompound.FindStringSubmatch(text)
	if len(m) < 2 || m[1] == "" {
		return 0, false
	}
	units := 0
	for _, unit := range []string{"h", "m", "s"} {
		if strings.Contains(m[1], unit) {
			units++
		}
	}
	if units < 2 {
		return 0, false
	}
	d, err := time.ParseDuration(m[1])
	if err != nil || d <= 0 {
		return 0, false
	}
	return d, true
}

// rxTryAgainAfter matches a time with its date, e.g. "Try again after 2026-10-30
// 05:03". It is local unless it names a zone.
var rxTryAgainAfter = regexp.MustCompile(`(?i)\b(?:try\s+again|retry)\s+(?:after|at)[:\s]+(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2})(:\d{2})?(?:\.\d+)?\s*(Z\b|UTC\b|GMT\b|[+-]\d{2}:?\d{2}\b)?`)

func parseTryAgainAfter(text string, now time.Time) (time.Duration, bool) {
	m := rxTryAgainAfter.FindStringSubmatch(text)
	if m == nil {
		return 0, false
	}
	seconds, zone, where := m[3], strings.ToUpper(strings.ReplaceAll(m[4], ":", "")), now.Location()
	if seconds == "" {
		seconds = ":00"
	}
	layout, value := "2006-01-02 15:04:05", m[1]+" "+m[2]+seconds
	switch zone {
	case "":
	case "Z", "UTC", "GMT":
		where = time.UTC
	default:
		layout, value = layout+"-0700", value+zone
	}
	at, err := time.ParseInLocation(layout, value, where)
	if err != nil || !at.After(now) {
		return 0, false
	}
	return at.Sub(now), true
}

var (
	rxClockReset = regexp.MustCompile(`(?i)resets?\s+(?:at\s+)?(\d{1,2})(?::(\d{2}))?\s*(am|pm)?\b(?:\s*\(([A-Za-z]+(?:/[A-Za-z_+-]+)*)\))?`)
	rxToday      = regexp.MustCompile(`(?i)today'?s\s+(?:free\s+)?(?:messages|quota|limit)`)
)

func parseClockReset(text string, now time.Time) (time.Duration, bool) {
	m := rxClockReset.FindStringSubmatch(text)
	if len(m) < 5 || m[2] == "" && m[3] == "" {
		return 0, false // a number alone is no time of day
	}
	if m[4] != "" { // the time zone it is told in
		if zone, err := time.LoadLocation(m[4]); err == nil {
			now = now.In(zone)
		}
	}
	hour, _ := strconv.Atoi(m[1])
	minute, _ := strconv.Atoi(m[2])
	switch strings.ToLower(m[3]) {
	case "pm":
		if hour < 12 {
			hour += 12
		}
	case "am":
		if hour == 12 {
			hour = 0
		}
	}
	if hour > 23 || minute > 59 {
		return 0, false
	}
	y, mo, d := now.Date()
	at := time.Date(y, mo, d, hour, minute, 0, 0, now.Location())
	if !at.After(now) {
		at = at.AddDate(0, 0, 1)
	}
	return at.Sub(now), true
}

func parseCooldownLegacy(text string, now time.Time) time.Duration {
	if m := rxResetsIn.FindStringSubmatch(text); len(m) > 2 {
		if val, err := strconv.Atoi(m[1]); err == nil && val > 0 {
			wait := safeCooldown(val, cooldownUnit(m[2]))
			// "2 hours 15 minutes" names one wait.
			rest := text[rxResetsIn.FindStringIndex(text)[1]:]
			for m = rxResetsMore.FindStringSubmatch(rest); m != nil && wait < 366*24*time.Hour; m = rxResetsMore.FindStringSubmatch(rest) {
				if more, err := strconv.Atoi(m[1]); err == nil && more < 1000 {
					wait += time.Duration(more) * cooldownUnit(m[2])
				}
				rest = rest[len(m[0]):]
			}
			return wait
		}
	}
	if m := rxRetryAfter.FindStringSubmatch(text); len(m) > 1 {
		if secs, err := strconv.Atoi(m[1]); err == nil && secs > 0 {
			return safeCooldown(secs, time.Second)
		}
	}
	if m := rxResetsAt.FindStringSubmatch(text); len(m) > 1 {
		if t, err := time.Parse(time.RFC3339, m[1]); err == nil {
			if t.After(now) {
				return t.Sub(now)
			}
		}
	}
	return defaultCooldown
}

func cooldownUnit(name string) time.Duration {
	switch strings.ToLower(name)[:1] {
	case "s":
		return time.Second
	case "m":
		return time.Minute
	case "h":
		return time.Hour
	}
	return 24 * time.Hour
}

func safeCooldown(n int, unit time.Duration) time.Duration {
	if int64(n) > math.MaxInt64/int64(unit) {
		return defaultCooldown
	}
	return time.Duration(n) * unit
}
