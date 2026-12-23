package vm

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/redaction"
)

const (
	threadKnownValues  = 256
	threadKnownBytes   = 32 << 10 // of all values together
	threadKnownRecords = 8193     // two recorder windows and the gap sentinel
	threadKnownInput   = 16 << 20
	threadKnownWork    = 128 << 20 // bytes visited across patterns and passes
)

type threadPattern struct {
	value    string
	fallback []int
}

type threadKnown struct {
	patterns []threadPattern
	left     int
}

// ProjectThreadWithSecrets adds exact workspace-value masking to ProjectThread.
// Supply the original replay on every call, including while a reply streams.
// Nil and empty lists retain ProjectThread semantics. An unusable policy or
// excessive replay returns no prose and reports truncation.
func ProjectThreadWithSecrets(records []ThreadRecord, known []string) Thread {
	if len(known) == 0 {
		return ProjectThread(records)
	}
	closed := Thread{Truncated: true}
	if len(known) > threadKnownValues || len(records) > threadKnownRecords {
		return closed
	}
	k := &threadKnown{left: threadKnownWork}
	// Withholding a whole turn must also be safe across block boundaries.
	fallback := strings.Repeat(redaction.Marker, threadBlocks)
	remaining := threadKnownBytes
	for _, value := range known {
		if value == "" {
			continue
		}
		if len(value) > remaining || !utf8.ValidString(value) || threadCSI.MatchString(value) ||
			redaction.StripDiagnosticControls(value) != value || strings.Contains(fallback, value) {
			return closed
		}
		remaining -= len(value)
		// KMP keeps repeated, overlapping matches and unfinished prefixes
		// linear even for a long value consisting of a single repeated byte.
		p := threadPattern{value, make([]int, len(value))}
		for i := 1; i < len(value); i++ {
			p.fallback[i] = p.advance(p.fallback[i-1], value[i])
		}
		k.patterns = append(k.patterns, p)
	}
	if len(k.patterns) == 0 {
		return ProjectThread(records)
	}
	// Bound work outside the display window too (prompt validation and
	// comparison, correlation lookups and discarded streaming deltas).
	remaining = threadKnownInput
	for i := range records {
		r := &records[i]
		for _, s := range [...]string{r.Turn.Text, r.Event.Text, r.Event.MessageID, r.Event.ToolID, r.Detail} {
			if len(s) > remaining {
				return closed
			}
			remaining -= len(s)
		}
	}
	return projectThread(records, k)
}

func (p threadPattern) advance(n int, b byte) int {
	for n > 0 && p.value[n] != b {
		n = p.fallback[n-1]
	}
	if p.value[n] == b {
		n++
	}
	return n
}

type threadFieldMask struct {
	folded  bool
	dst     *string
	source  string
	marks   threadMarks
	partial bool
	limit   int // bytes that are shown
}

type threadTurnMask struct {
	*threadKnown
	fields []threadFieldMask
	groups [][]*threadFieldMask
	failed bool
}

// Keep the accepted, authoritative source until all shared detectors have
// seen it intact. Text may continue across tools or message IDs, or resume
// the same message after another one. Check both orders before any edits.
func (k *threadKnown) prepare(t *turnReplay, blocks []ThreadBlock, messages map[string][]int, overflow, uncertain bool) *threadTurnMask {
	m := &threadTurnMask{threadKnown: k, failed: overflow}
	// Grown in place below: the groups point into it.
	m.fields = make([]threadFieldMask, len(blocks)+1, 2*len(blocks)+2)
	fields := m.fields[:len(blocks)]
	prompt := &m.fields[len(blocks)]
	prompt.dst = &t.Prompt
	m.groups = append(m.groups, []*threadFieldMask{prompt})
	var reply []*threadFieldMask
	for i := range blocks {
		f := &fields[i]
		f.dst = &blocks[i].Text
		if blocks[i].Kind == chattransport.EventText {
			f.limit = threadTextBytes
			f.folded = blocks[i].ID == 0
			f.partial = uncertain || t.State != ThreadComplete || blocks[i].State != ThreadComplete
			reply = append(reply, f)
		} else {
			m.groups = append(m.groups, []*threadFieldMask{f})
		}
		if blocks[i].Detail != "" {
			m.fields = append(m.fields, threadFieldMask{dst: &blocks[i].Detail})
			m.groups = append(m.groups, []*threadFieldMask{&m.fields[len(m.fields)-1]})
		}
	}
	if t.Failure != "" {
		m.fields = append(m.fields, threadFieldMask{dst: &t.Failure})
		m.groups = append(m.groups, []*threadFieldMask{&m.fields[len(m.fields)-1]})
	}
	if len(reply) > 0 {
		m.addReply(reply)
	}
	for _, indices := range messages {
		if len(indices) < 2 || len(indices) == len(reply) {
			continue
		}
		var group []*threadFieldMask
		for _, i := range indices {
			group = append(group, &fields[i])
		}
		m.addReply(group)
	}
	for i := range m.fields {
		f := &m.fields[i]
		f.source, f.limit = *f.dst, max(f.limit, threadBytes)
		if len(f.source) > threadScanBytes || !utf8.ValidString(f.source) {
			m.failed = true
			return m
		}
	}
	for _, group := range m.groups {
		m.scan(group, knownOriginal)
	}
	return m
}

// A value can span the omitted source or be formed by removing it.
// Check both readings before clipping and again after substitutions.
func (m *threadTurnMask) addReply(group []*threadFieldMask) {
	m.groups = append(m.groups, group)
	var visible []*threadFieldMask
	for _, f := range group {
		if !f.folded {
			visible = append(visible, f)
		}
	}
	if len(visible) > 1 && len(visible) < len(group) {
		m.groups = append(m.groups, visible)
	}
}

type threadMaskPass int

const (
	knownOriginal threadMaskPass = iota
	knownDisplay
	knownVerify
)

// Scan joined bytes, marking the union of matches back in field coordinates.
// At a replay edge even a proper prefix can be all that has arrived so far.
func (m *threadTurnMask) scan(group []*threadFieldMask, pass threadMaskPass) {
	if m.failed {
		return
	}
	parts := make([]string, len(group))
	for i, f := range group {
		parts[i] = *f.dst
	}
	m.match(group, parts, pass)
	if pass != knownOriginal || m.failed {
		return
	}
	// A control sequence may straddle a block. Preserve the cuts until
	// controls are removed. Check both readings because a CSI final byte
	// can also be the first byte of a known value.
	raw := threadCSI.ReplaceAllStringFunc(strings.Join(parts, ""), func(s string) string {
		return strings.Repeat("\x00", len(s))
	})
	changed := false
	for i, s := range parts {
		parts[i] = redaction.StripDiagnosticControls(raw[:len(s)])
		raw = raw[len(s):]
		changed = changed || parts[i] != s
	}
	if changed {
		m.match(group, parts, pass)
	}
}

func (m *threadTurnMask) match(group []*threadFieldMask, parts []string, pass threadMaskPass) {
	size := 0
	for _, s := range parts {
		size += len(s)
	}
	m.left -= size * len(m.patterns)
	if m.left < 0 {
		m.failed = true
		return
	}
	marks := make(threadMarks, size)
	for _, p := range m.patterns {
		n, pos, last := 0, 0, 0
		hide := func() {
			marks.hide(max(last, pos-n), pos, threadSecretMark)
			last = pos
		}
		for i, s := range parts {
			for j := 0; j < len(s); j++ {
				n = p.advance(n, s[j])
				pos++
				if n == len(p.value) {
					hide()
					n = p.fallback[n-1]
				}
			}
			clipped := pass == knownDisplay && len(s) > group[i].limit-utf8.UTFMax
			if pass != knownVerify && n > 0 && (group[i].partial || clipped) {
				hide()
			}
		}
	}
	for i, f := range group {
		part := marks[:len(parts[i])]
		marks = marks[len(part):]
		if bytes.IndexByte(part, threadSecretMark) < 0 {
			continue
		}
		// Changed source offsets are ambiguous. A match after rendering
		// can also arise from a marker completing another literal.
		if pass == knownVerify || pass == knownOriginal && parts[i] != f.source {
			m.failed = true
			return
		}
		if f.marks == nil {
			f.marks = make(threadMarks, len(part))
		}
		for j, kind := range part {
			if kind != 0 {
				f.marks[j] = kind
			}
		}
	}
}

func (m *threadTurnMask) apply(out *Thread) {
	// Only transfer offsets to a confirmed prefix. Shared substitutions
	// can move bytes between blocks, so never guess the new positions.
	for i := range m.fields {
		f := &m.fields[i]
		if f.marks == nil {
			continue
		}
		if !strings.HasPrefix(f.source, *f.dst) {
			m.failed = true
			break
		}
		f.marks = f.marks[:len(*f.dst)]
	}
	for _, group := range m.groups {
		m.scan(group, knownDisplay)
	}
	if !m.failed {
		for _, f := range m.fields {
			if f.marks != nil {
				*f.dst = out.prefix(f.marks.render(*f.dst), f.limit)
			}
		}
		for _, group := range m.groups {
			m.scan(group, knownVerify)
		}
	}
	if m.failed {
		out.Truncated = true
		for _, f := range m.fields {
			*f.dst = redaction.Marker
		}
	}
}
