package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/model"
)

const (
	// briefingProjectMemoryBytes bounds the owner-confirmed project memory
	// section that opens every briefing. It is separate from the session
	// budget (briefingMaxBytes), so recent sessions never crowd it out.
	briefingProjectMemoryBytes = 3 << 10
	// briefingProjectMemorySnippet bounds the body excerpt of one entry.
	briefingProjectMemorySnippet = 200

	// episodeHeadBytes and episodeTailBytes bound the start and the end of a
	// session episode shown in the briefing. Together with the separator they
	// stay within episodeMaxBytes per session.
	episodeHeadBytes = 600
	episodeTailBytes = 900
	episodeMaxBytes  = 1536
	episodeSeparator = "  …\n"
	// episodeFenceMax bounds the code fence around an excerpt.
	episodeFenceMax = 16
)

// projectMemoryHeader introduces the owner-confirmed project memory. Unlike
// the cross-agent part it is owner authority, but the Marshal's contract and
// the current code still take precedence.
const projectMemoryHeader = "## Project memory (confirmed by the owner)\n" +
	"Decisions, requirements and preferences the owner confirmed. The Marshal's\n" +
	"contract and current code still win; read a full entry with memory_recall <ID>.\n"

// briefingProjectMemoryCategories are the categories that open a briefing:
// what the owner decided, requires and prefers.
func briefingProjectMemoryCategory(c model.MemoryCategory) bool {
	switch c {
	case model.MemoryCategoryDecision, model.MemoryCategoryRequirement, model.MemoryCategoryPreference:
		return true
	}
	return false
}

// briefingProjectMemoryEligible reports whether a project record belongs in the
// "Project memory" section: owner-confirmed, a decision, requirement or
// preference, current (not superseded, conflicted or expired) and not
// imported session history.
func briefingProjectMemoryEligible(rec model.MemoryRecordV2, now time.Time) bool {
	if !model.MemoryOwnerConfirmed(rec) || !briefingProjectMemoryCategory(model.MemoryCategoryOf(rec)) {
		return false
	}
	if len(rec.SupersededBy) > 0 || len(rec.ConflictIDs) > 0 || rec.IsSessionHistory() {
		return false
	}
	// An ACL-restricted record is for its named reader only, never for every
	// provider's briefing.
	if rec.ACLScope != "" {
		return false
	}
	if rec.Scope == string(model.ScopeSession) {
		return false
	}
	if rec.ValidTo != nil && !rec.ValidTo.IsZero() && !rec.ValidTo.After(now) {
		return false
	}
	return true
}

// projectMemorySection renders the owner-confirmed decisions, requirements and
// preferences among records, newest first, within maxBytes. It returns "" when
// none qualify. Entries that do not fit are counted, not cut mid-line.
func projectMemorySection(records []model.MemoryRecordV2, maxBytes int) string {
	now := time.Now().UTC()
	eligible := make([]model.MemoryRecordV2, 0, len(records))
	seen := map[string]bool{}
	for _, rec := range records {
		if seen[rec.ID] || !briefingProjectMemoryEligible(rec, now) {
			continue
		}
		seen[rec.ID] = true
		eligible = append(eligible, rec)
	}
	if len(eligible) == 0 {
		return ""
	}
	sort.SliceStable(eligible, func(i, j int) bool {
		if eligible[i].UpdatedAt.Equal(eligible[j].UpdatedAt) {
			return eligible[i].ID < eligible[j].ID
		}
		return eligible[i].UpdatedAt.After(eligible[j].UpdatedAt)
	})

	var b strings.Builder
	b.WriteString(projectMemoryHeader)
	written := 0
	for i, rec := range eligible {
		line := projectMemoryLine(rec)
		remaining := len(eligible) - i - 1
		// Keep room for the "N more" notice whenever entries may follow.
		reserve := 0
		if remaining > 0 {
			reserve = len(projectMemoryMoreNotice(remaining + 1))
		}
		if b.Len()+len(line)+reserve > maxBytes {
			fmt.Fprint(&b, projectMemoryMoreNotice(len(eligible)-i))
			break
		}
		b.WriteString(line)
		written++
	}
	if written == 0 {
		// Not even one entry fits: the header alone would only cost bytes.
		return ""
	}
	return b.String()
}

func projectMemoryMoreNotice(n int) string {
	return fmt.Sprintf("(%d more: memory_recall)\n", n)
}

// projectMemoryLine renders one entry as
// "- [category] title — first bytes of body (MEM-…)".
func projectMemoryLine(rec model.MemoryRecordV2) string {
	title := briefingOneLine(hideMarshalProtocol(rec.DisplayTitle()), 160)
	body := briefingOneLine(hideMarshalProtocol(rec.Body), briefingProjectMemorySnippet)
	text := title
	if body != "" && body != title {
		if text != "" {
			text += " — "
		}
		text += body
	}
	return fmt.Sprintf("- [%s] %s (%s)\n", model.MemoryCategoryOf(rec), text, rec.ID)
}

// briefingOneLine flattens text to one line without control characters and
// cuts it to maxBytes on a rune boundary, marking the cut with "…".
func briefingOneLine(text string, maxBytes int) string {
	text = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
	text = strings.Join(strings.Fields(text), " ")
	if maxBytes > 0 && len(text) > maxBytes {
		return briefingUTF8Prefix(text, maxBytes-len("…")) + "…"
	}
	return text
}

// briefingUTF8Prefix is the longest prefix of s within maxBytes that does not
// split a rune.
func briefingUTF8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// briefingUTF8Suffix is the longest suffix of s within maxBytes that starts on
// a rune boundary.
func briefingUTF8Suffix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// episodeLines returns the non-empty lines of an episode body with control
// characters removed (tabs become spaces) and the Marshal protocol hidden.
func episodeLines(body string) []string {
	body = hideMarshalProtocol(body)
	var lines []string
	for _, raw := range strings.Split(body, "\n") {
		line := strings.Map(func(r rune) rune {
			if r == '\t' {
				return ' '
			}
			if unicode.IsControl(r) {
				return -1
			}
			return r
		}, raw)
		line = strings.TrimRight(line, " ")
		if strings.TrimSpace(line) == "" {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

// episodeExcerpt is episodeText inside a fenced code block, so the transcript
// body can never form a Markdown heading, list or quote of the briefing itself
// (a forged "## Project memory" section, say). Header fields taken from the
// transcript (provider, session ID, branch) are flattened where the session
// heading is built. The fence is longer than any run
// of backticks in the text, so the text cannot close it, and the fence lines
// count toward episodeMaxBytes.
func episodeExcerpt(body string) string {
	text := episodeText(body)
	if text == "" {
		return ""
	}
	run := longestBacktickRun(text)
	if run >= episodeFenceMax {
		// A fence that long would eat the excerpt's budget: show the
		// backticks as quotes instead.
		text, run = strings.ReplaceAll(text, "`", "'"), 0
	}
	fence := "  " + strings.Repeat("`", max(3, run+1)) + "\n"
	if limit := episodeMaxBytes - 2*len(fence); len(text) > limit {
		text = briefingUTF8Prefix(text, limit-1)
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return fence + text + fence
}

// longestBacktickRun is the length of the longest run of '`' in s.
func longestBacktickRun(s string) int {
	longest, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return longest
}

// episodeText shows the start and the end of a session episode: the first
// episodeHeadBytes and the last episodeTailBytes, cut on line boundaries and
// UTF-8 safe, joined by "  …". Every line is indented by two spaces and the
// whole excerpt stays within episodeMaxBytes. The middle is in the database
// for /memory search.
func episodeText(body string) string {
	lines := episodeLines(body)
	if len(lines) == 0 {
		return ""
	}
	render := func(line string) string { return "  " + line + "\n" }
	total := 0
	for _, line := range lines {
		total += len(render(line))
	}
	if total <= episodeHeadBytes+episodeTailBytes {
		var b strings.Builder
		for _, line := range lines {
			b.WriteString(render(line))
		}
		return b.String()
	}

	var head strings.Builder
	headEnd := 0
	for headEnd < len(lines) {
		r := render(lines[headEnd])
		if head.Len()+len(r) > episodeHeadBytes {
			break
		}
		head.WriteString(r)
		headEnd++
	}
	if headEnd == 0 {
		// The first line alone is longer than the head budget.
		head.WriteString(render(briefingUTF8Prefix(lines[0], episodeHeadBytes-len("  \n"))))
		headEnd = 1
	}

	tailParts := []string{}
	tailBytes := 0
	tailStart := len(lines)
	for tailStart > headEnd {
		r := render(lines[tailStart-1])
		if tailBytes+len(r) > episodeTailBytes {
			break
		}
		tailParts = append(tailParts, r)
		tailBytes += len(r)
		tailStart--
	}
	if len(tailParts) == 0 && tailStart > headEnd {
		// The last line alone is longer than the tail budget: keep its end.
		tailParts = append(tailParts, render(briefingUTF8Suffix(lines[len(lines)-1], episodeTailBytes-len("  \n"))))
		tailStart--
	}

	var b strings.Builder
	b.WriteString(head.String())
	// The episode is longer than head plus tail, so something in between was
	// always left out.
	b.WriteString(episodeSeparator)
	for i := len(tailParts) - 1; i >= 0; i-- {
		b.WriteString(tailParts[i])
	}
	out := b.String()
	if len(out) > episodeMaxBytes {
		out = briefingUTF8Prefix(out, episodeMaxBytes)
	}
	return out
}

// briefingSessionRecord reports whether a stored session record may appear in
// the cross-agent part: only live lifecycles, never runtime role-turn stubs,
// rejected, tombstoned or superseded records.
func briefingSessionRecord(rec model.MemoryRecordV2) bool {
	switch rec.Lifecycle {
	case model.MemoryCandidate, model.MemoryDurable, model.MemoryVerified:
	default:
		return false
	}
	if len(rec.SupersededBy) > 0 {
		return false
	}
	if stub, _ := rec.ExtMeta["marshal_role_turn"].(bool); stub {
		return false
	}
	return true
}

// briefingEpisode reports whether a record is a whole-session episode rather
// than one legacy per-message record.
func briefingEpisode(rec model.MemoryRecordV2) bool {
	episode, _ := rec.ExtMeta["session_episode"].(bool)
	return episode
}

// episodePart orders episode parts of one session.
func episodePart(rec model.MemoryRecordV2) int {
	switch v := rec.ExtMeta["episode_part"].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}
