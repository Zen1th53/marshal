package vm

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/usage"
)

// RoomState is whether an account can take work, as far as its last reading
// proves.
type RoomState string

const (
	RoomAvailable RoomState = "room"
	RoomLimited   RoomState = "limited"
	RoomUnknown   RoomState = "unknown"
)

// AccountRoom is one account's limits in brief. It is only shown: nothing
// chooses an account by it.
type AccountRoom struct {
	Provider string
	// Account, with Provider, finds the account's ProviderLimits. It can be
	// a path and is never shown.
	Account string
	// Label names the account among several of one provider: its masked
	// email, else "Codex 2". It is empty when the provider has one account,
	// which needs no name, and never a folder or a whole email.
	Label    string
	Email    string // already masked
	Plan     string // "" not reported
	Dispatch bool   // the account Marshal's workers run with
	State    RoomState
	// Used5h and UsedWk are percent used, -1 unknown; Reset5h and ResetWk
	// are when those windows reset, zero unknown.
	Used5h, UsedWk   int
	Reset5h, ResetWk time.Time
	// ReturnsAt is when a limited account has every spent window back; zero
	// when that is not known, and for every other state.
	ReturnsAt    time.Time
	ResetsNext   bool // among several accounts of one provider, the limited one that is back first
	ResetCredits *int // limit resets left to use; nil unknown
	ReadAt       time.Time
	Stale        bool // the reading is old or failed
}

// Accounts is every account whose limits Marshal reads: the accounts work
// is sent to first, then those with room by most weekly limit left, then
// limited ones by when they are back, then the unknown. A provider that is
// not installed has no account, and OpenCode reports no account limits.
func Accounts(limits []ProviderLimits, now time.Time) []AccountRoom {
	var out []AccountRoom
	folders := map[string][]string{} // the home folders of each provider's accounts, in their order
	for _, l := range limits {
		if l.Provider == "" || l.Provider == "opencode" || l.State == LimitNotInstalled {
			continue
		}
		out = append(out, accountRoom(l, now))
		folders[l.Provider] = append(folders[l.Provider], l.Label)
	}
	for provider, labels := range folders {
		if len(labels) < 2 {
			continue
		}
		var group []*AccountRoom
		var next *AccountRoom
		for i := range out {
			a := &out[i]
			if a.Provider != provider {
				continue
			}
			group = append(group, a)
			if a.State == RoomLimited && a.ReturnsAt.After(now) && (next == nil || a.ReturnsAt.Before(next.ReturnsAt)) {
				next = a
			}
		}
		if next != nil {
			next.ResetsNext = true
		}
		nameAccounts(group, labels)
	}
	slices.SortStableFunc(out, compareAccounts)
	return out
}

// nameAccounts names several accounts of one provider by masked email. An
// account with no email, or whose masked email is also another's, is
// numbered: by its folder ("~/.codex-2" is "Codex 2", "~/.codex" is
// "Codex 1"), else with the first free number. Neither depends on which
// account is in use or on any limit, so a name stays with its account.
func nameAccounts(accounts []*AccountRoom, folders []string) {
	emails := map[string]int{}
	for _, a := range accounts {
		emails[a.Email]++
	}
	order := make([]int, len(accounts)) // by folder, whichever is in use
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return strings.Compare(folders[i], folders[j]) })
	numbers := make([]int, len(accounts))
	taken := map[int]bool{}
	for _, i := range order {
		rest, ok := strings.CutPrefix(folders[i], "~/."+accounts[i].Provider)
		n := 1
		if ok && rest != "" {
			n, _ = strconv.Atoi(strings.TrimPrefix(rest, "-"))
		}
		if ok && n > 0 && !taken[n] {
			numbers[i], taken[n] = n, true
		}
	}
	free := 1
	for _, i := range order {
		a := accounts[i]
		if numbers[i] == 0 {
			for taken[free] {
				free++
			}
			numbers[i], taken[free] = free, true
		}
		if a.Email != "" && emails[a.Email] == 1 {
			a.Label = a.Email
			continue
		}
		a.Label = strings.ToUpper(a.Provider[:1]) + a.Provider[1:] + " " + strconv.Itoa(numbers[i])
	}
}

func compareAccounts(a, b AccountRoom) int {
	if a.Dispatch || b.Dispatch {
		switch {
		case a.Dispatch && b.Dispatch:
			return 0
		case a.Dispatch:
			return -1
		}
		return 1
	}
	rank := map[RoomState]int{RoomAvailable: 0, RoomLimited: 1, RoomUnknown: 2}
	if a.State != b.State {
		return rank[a.State] - rank[b.State]
	}
	switch a.State {
	case RoomAvailable:
		// An unknown weekly figure goes after every known one.
		if (a.UsedWk < 0) != (b.UsedWk < 0) {
			return b.UsedWk - a.UsedWk
		}
		return a.UsedWk - b.UsedWk
	case RoomLimited:
		if a.ReturnsAt.IsZero() != b.ReturnsAt.IsZero() {
			if a.ReturnsAt.IsZero() {
				return 1
			}
			return -1
		}
		return a.ReturnsAt.Compare(b.ReturnsAt)
	}
	return 0
}

func accountRoom(l ProviderLimits, now time.Time) AccountRoom {
	if l.State == "" {
		// An account no work is sent to carries no state and no model. A
		// window with a family limits one model, not the account.
		l.Rows = slices.Clone(l.Rows)
		for i := range l.Rows {
			l.Rows[i].OtherModel = l.Rows[i].OtherModel || l.Rows[i].Family != ""
		}
	}
	a := AccountRoom{Provider: l.Provider, Account: l.Account, Email: l.Email, Plan: l.Plan, Dispatch: l.Dispatch,
		ResetCredits: l.ResetCredits, ReadAt: l.ReadAt,
		Stale: l.Stale || l.Err != "" || !l.AsOf.IsZero() && now.Sub(l.AsOf) >= usage.FreshFor}
	if !strings.Contains(a.Email, "…@") {
		a.Email = "" // not masked, so not shown
	}
	a.Used5h, a.Reset5h = accountWindow(l.Rows, "5h", now)
	a.UsedWk, a.ResetWk = accountWindow(l.Rows, "weekly", now)

	var known, passed, spent, undated bool
	var back time.Time // the latest reset among the spent windows
	for _, r := range l.Rows {
		switch {
		case r.OtherModel || r.left() < 0:
			continue
		case r.resetPassed(now):
			passed = true
			continue
		case r.left() == 0:
			spent = true
			at := datedReset(r.ResetsAt)
			undated = undated || at.IsZero()
			if at.After(back) {
				back = at
			}
		}
		known = true
	}
	a.State = RoomUnknown
	switch {
	case a.Stale || l.State == LimitNotChecked || l.State == LimitNotSignedIn:
	case spent:
		// One spent window is enough, whatever the others say.
		a.State = RoomLimited
		if !undated {
			a.ReturnsAt = back
		}
	case passed:
		// The period is over, but no reading of the new one has arrived.
	case l.State == LimitOut:
		// The provider reported a limit without saying which window.
		a.State = RoomLimited
	case known && (l.UsageAllowed == nil || *l.UsageAllowed):
		a.State = RoomAvailable
	}
	return a
}

// accountWindow is percent used and reset time of the tightest window of
// that length that limits the account; -1 and zero when there is no current
// figure.
func accountWindow(rows []LimitRow, window string, now time.Time) (int, time.Time) {
	used, best := -1, LimitRow{}
	for _, r := range rows {
		if r.OtherModel || limitWindowName(r.Window) != window || r.PercentLeft < 0 || r.PercentLeft > 100 {
			continue
		}
		if r.resetPassed(now) {
			return -1, time.Time{}
		}
		if u := 100 - r.PercentLeft; u > used || u == used && r.ResetsAt.After(best.ResetsAt) {
			used, best = u, r
		}
	}
	if best.NotStarted {
		return used, time.Time{}
	}
	return used, datedReset(best.ResetsAt)
}

// datedReset is at, or zero when it is no real date: a provider can report
// milliseconds as seconds, and a countdown of centuries is not a reading.
func datedReset(at time.Time) time.Time {
	if at.Year() > 9999 {
		return time.Time{}
	}
	return at
}

// resetPassed reports whether the row's period is over and its figure is not
// a reading of the new one. The collector writes such a window as not
// started, with its whole limit left and no reset time.
func (r LimitRow) resetPassed(now time.Time) bool {
	return r.expired(now) || r.NotStarted && r.ResetsAt.IsZero()
}

// StatusTier is how much of a status-line element is written. A line that is
// too narrow tries the next tier before it drops the element.
type StatusTier int

const (
	StatusFull StatusTier = iota
	StatusMedium
	StatusShort
)

// ResetsText is the "Who resets next" element at a tier. engine is the
// provider the Marshal runs on. limitsTimed is whether the limits element is
// on the same line at a tier that has reset times (LimitsText says so): a
// time that is already there is not written twice.
//
// With one account per provider it is only when the engine's tighter window
// resets, "resets 1h05m (14:05)". Accounts are counted and named only for a
// provider that has several: "room 2/3 · next dev…@example.com 1h05m
// (14:05) · 2 resets Codex 3". When that is not the engine, its name comes
// first. The text is empty when there is nothing to say.
func ResetsText(accounts []AccountRoom, engine string, limitsTimed bool, tier StatusTier, now time.Time, ascii bool) (string, Tone) {
	group := accountGroup(accounts, engine)
	if len(group) < 2 {
		if len(group) == 0 || limitsTimed {
			return "", ToneNone
		}
		return resetText(group[0], tier, now)
	}
	var room, limited, unknown, credits, holders int
	var next, holder AccountRoom
	for _, a := range group {
		switch a.State {
		case RoomAvailable:
			room++
		case RoomLimited:
			limited++
		default:
			unknown++
		}
		if a.ResetsNext {
			next = a
		}
		if a.ResetCredits != nil && *a.ResetCredits > 0 {
			credits += *a.ResetCredits
			holders++
			holder = a
		}
	}
	roomText := fmt.Sprintf("room %d/%d", room, len(group))
	if unknown > 0 && tier != StatusShort {
		roomText += fmt.Sprintf(" ?%d", unknown)
	}
	var nextText, creditText string
	if next.ResetsNext {
		// The limits element is about the engine's dispatch account.
		timed := limitsTimed && next.Dispatch && next.Provider == engine
		if tier != StatusShort {
			nextText = "next " + next.Label
			if !timed {
				nextText += " " + resetTime(next.ReturnsAt, tier, now)
			}
		} else if !timed {
			nextText = "next " + resetTime(next.ReturnsAt, tier, now)
		}
	}
	if credits > 0 {
		creditText = countResets(credits)
		if tier == StatusFull {
			if holders == 1 {
				creditText += " " + holder.Label
			} else {
				creditText += fmt.Sprintf(" on %d accounts", holders)
			}
		}
	}
	var text string
	if tier == StatusShort {
		text = roomText
		if nextText != "" {
			text = nextText
		}
		if credits > 0 {
			text += statusGlyph(ascii, "·", " ") + strconv.Itoa(credits) + "r"
		}
	} else {
		text = joinStatus(ascii, roomText, nextText, creditText)
	}
	if group[0].Provider != engine {
		text = group[0].Provider + " " + text
	}
	if ascii {
		text = strings.ReplaceAll(text, "…", "~")
	}
	switch {
	case limited == len(group):
		return text, ToneBad
	case room == 0:
		return text, ToneWarn
	}
	return text, ToneNone
}

// accountGroup is the accounts the resets element is about: the engine's
// when it has several, else those of a provider that has, else the engine's
// one account.
func accountGroup(accounts []AccountRoom, engine string) []AccountRoom {
	groups := map[string][]AccountRoom{}
	for _, a := range accounts {
		groups[a.Provider] = append(groups[a.Provider], a)
	}
	if len(groups[engine]) >= 2 {
		return groups[engine]
	}
	for _, a := range accounts {
		if len(groups[a.Provider]) >= 2 {
			return groups[a.Provider]
		}
	}
	return groups[engine]
}

// resetText is when the only account of a provider resets: when it is back,
// if it is limited, else its tighter window, the one the short limits
// element shows.
func resetText(a AccountRoom, tier StatusTier, now time.Time) (string, Tone) {
	at := a.nextReset()
	if !at.After(now) {
		return "", ToneNone
	}
	tone := ToneNone
	if a.State == RoomLimited {
		tone = ToneBad
	}
	return "resets " + resetTime(at, tier, now), tone
}

// nextReset is the reset time the resets element shows for a provider's only
// account; zero when there is none to show.
func (a AccountRoom) nextReset() time.Time {
	switch {
	case a.State == RoomLimited:
		return a.ReturnsAt
	case a.Stale:
		return time.Time{}
	case a.UsedWk > a.Used5h:
		return a.ResetWk
	}
	return a.Reset5h
}

// resetTime is the time left until at, and at the full tier also the clock.
func resetTime(at time.Time, tier StatusTier, now time.Time) string {
	if tier != StatusFull {
		return Left(at, now)
	}
	return Left(at, now) + " (" + limitResetClock(at, now) + ")"
}

// ResetCreditsText is the Limits page's line on limit resets the account can
// still use; "" when it has none or the provider did not say.
func ResetCreditsText(credits *int) string {
	switch {
	case credits == nil || *credits <= 0:
		return ""
	case *credits == 1:
		return "1 limit reset available. Use it in Codex with /usage."
	}
	return fmt.Sprintf("%d limit resets available. Use one in Codex with /usage.", *credits)
}

// LimitsText is the limits element at a tier: "5h 42% used (1h05m) · wk 80%
// used (2d3h)", or "5h 42% used · resets 1h05m (14:05)" when only one window
// is known. timed is whether the text has a reset time in it. rows are the
// limit rows of the account the Marshal runs on. A window whose reset has
// passed since the reading says so, never a figure.
func LimitsText(m Marshal, rows []LimitRow, tier StatusTier, now time.Time, ascii bool) (text string, timed bool) {
	type part struct {
		text string
		used int
		at   time.Time
	}
	var parts []part
	add := func(name, window string, left int, resets []LimitReset) {
		if left < 0 || left > 100 {
			return
		}
		at, passed := plannerReset(rows, window, left, resets, now)
		if passed {
			parts = append(parts, part{name + " reset" + statusGlyph(ascii, " · ", " - ") + "awaiting reading", -1, time.Time{}})
			return
		}
		parts = append(parts, part{fmt.Sprintf("%s %d%% used", name, 100-left), 100 - left, at})
	}
	add("5h", "5h", m.Limit5hPct, m.Limit5hResets)
	add("wk", "weekly", m.WeeklyPct, m.WeeklyResets)
	switch {
	case len(parts) == 0:
		return "", false
	case tier == StatusFull:
		texts := make([]string, 0, 2)
		for _, p := range parts {
			if !p.at.IsZero() {
				timed = true
				if len(parts) == 1 {
					texts = append(texts, p.text, "resets "+resetTime(p.at, tier, now))
					continue
				}
				p.text += " (" + Left(p.at, now) + ")"
			}
			texts = append(texts, p.text)
		}
		text = joinStatus(ascii, texts...)
	case len(parts) == 1:
		text = parts[0].text
	case tier == StatusMedium:
		text = joinStatus(ascii, parts[0].text, parts[1].text)
	case parts[1].used > parts[0].used:
		text = parts[1].text
	default:
		text = parts[0].text
	}
	if m.LimitsStale {
		text += " stale"
	}
	return text, timed
}

// plannerReset is when the window behind a headline percentage resets (zero
// unknown), and whether that has passed. The headline's own reset is used
// when it has one; a full window has none, so its row is looked up.
func plannerReset(rows []LimitRow, window string, left int, resets []LimitReset, now time.Time) (time.Time, bool) {
	if len(resets) > 0 {
		return datedReset(resets[0].At), !resets[0].At.After(now)
	}
	var at time.Time
	passed := false
	for _, r := range rows {
		if r.OtherModel || limitWindowName(r.Window) != window || r.PercentLeft != left {
			continue
		}
		if r.resetPassed(now) {
			passed = true
			continue
		}
		if r.NotStarted {
			return time.Time{}, false
		}
		if at.IsZero() || !r.ResetsAt.IsZero() && r.ResetsAt.Before(at) {
			at = r.ResetsAt
		}
	}
	if !at.IsZero() {
		return datedReset(at), false
	}
	return time.Time{}, passed
}

// Left is the time until at: "4d3h", "19d", "2h05m", "2h", "12m", "<1m", and
// "now" once it has come. Units are whole and rounded down, and from a day
// on the minutes are dropped.
func Left(at, now time.Time) string {
	secs := int64(at.Sub(now) / time.Second)
	if secs <= 0 {
		return "now"
	}
	days, hours, minutes := secs/86400, secs%86400/3600, secs%3600/60
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh%02dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	case minutes > 0:
		return fmt.Sprintf("%dm", minutes)
	}
	return "<1m"
}

func countResets(n int) string {
	if n == 1 {
		return "1 reset"
	}
	return strconv.Itoa(n) + " resets"
}

func joinStatus(ascii bool, parts ...string) string {
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	return strings.Join(parts, statusGlyph(ascii, " · ", " - "))
}

func statusGlyph(ascii bool, glyph, plain string) string {
	if ascii {
		return plain
	}
	return glyph
}
