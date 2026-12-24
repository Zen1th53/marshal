package acp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/chattransport"
)

const (
	// diffContext is how many equal lines stand around a change.
	diffContext = 3
	// maxDiffCells bounds the comparison of two texts, lines times lines. Past
	// it the whole differing part counts as replaced.
	maxDiffCells = 4 << 20
	// maxPrinted is how much of a running command's output is held. What a record
	// keeps of it is less.
	maxPrinted = 256 << 10
)

// edit is one change of a file that the agent named in a tool call.
type edit struct {
	path, kind string
	diff       string // "@@" hunks, or "" when the agent showed none
}

// toolContent is one part of what a tool call shows.
type toolContent struct {
	Type    string `json:"type"`
	Content struct {
		Text string `json:"text"`
	} `json:"content"`
	Path string  `json:"path"`
	Old  *string `json:"oldText"`
	New  string  `json:"newText"`
	Meta struct {
		Kind string `json:"kind"`
	} `json:"_meta"`
}

func (c toolContent) diffBytes() int {
	n := len(c.New)
	if c.Old != nil {
		n += len(*c.Old)
	}
	return n
}

// readEdits are the changes that a call shows. An agent can send one part for
// each hunk, so parts of one file belong together.
func readEdits(content []toolContent) []edit {
	var out []edit
	for _, c := range content {
		if c.Type != "diff" || c.Path == "" {
			continue
		}
		kind, old := c.Meta.Kind, ""
		if c.Old != nil {
			old = *c.Old
		} else if kind == "" {
			kind = "add"
		}
		if kind == "" {
			kind = "update"
		}
		diff := diffText(old, c.New)
		if i := slices.IndexFunc(out, func(e edit) bool { return e.path == c.Path && e.kind == kind }); i >= 0 {
			out[i].diff += diff
			continue
		}
		out = append(out, edit{path: c.Path, kind: kind, diff: diff})
	}
	for i := range out {
		if len(out[i].diff) > chattransport.DiffBytes {
			out[i].diff = chattransport.DiffRecord(out[i].diff).Output
		}
	}
	return out
}

// changes are the edits of a call and the files it only names, such as the old
// place of a moved one.
func (t *toolCall) changes() []edit {
	out := slices.Clone(t.edits)
	if len(out) == 0 && t.kind != "edit" && t.kind != "delete" && t.kind != "move" {
		return nil
	}
	for _, path := range t.places {
		if !slices.ContainsFunc(out, func(e edit) bool { return e.path == path }) {
			out = append(out, edit{path: path, kind: "change"})
		}
	}
	return out
}

// describeEdits names every file. The count comes first, because the end can be
// cut off where it is shown.
func describeEdits(edits []edit) string {
	files := make([]string, len(edits))
	for i, e := range edits {
		files[i] = e.kind + " " + e.path
	}
	if len(files) < 2 {
		return strings.Join(files, "")
	}
	return fmt.Sprintf("%d files: %s", len(files), strings.Join(files, ", "))
}

// inputChange is one change in the input of a request.
type inputChange struct {
	Path string `json:"path"`
	Kind struct {
		Type string `json:"type"`
	} `json:"kind"`
	Diff string `json:"diff"`
}

func changesOf(edits []edit) []inputChange {
	changes := make([]inputChange, len(edits))
	for i, e := range edits {
		changes[i].Path, changes[i].Kind.Type, changes[i].Diff = e.path, e.kind, e.diff
	}
	return changes
}

// withChanges adds what a request would change to the agent's own input, in the
// field that editInput uses too, so that the owner sees it before the answer.
func withChanges(input json.RawMessage, edits []edit) json.RawMessage {
	var fields map[string]json.RawMessage
	if len(edits) == 0 || json.Unmarshal(input, &fields) != nil || fields == nil || fields["changes"] != nil {
		return input
	}
	changes, err := json.Marshal(changesOf(edits))
	if err != nil {
		return input
	}
	fields["changes"] = changes
	whole, err := json.Marshal(fields)
	if err != nil {
		return input
	}
	return whole
}

// editInput is the input of a request to change files whose agent gave none. It
// has the fields that the direct connection to Codex gives such a request.
func editInput(request json.RawMessage, edits []edit) json.RawMessage {
	fields := map[string]any{"request": request, "changes": changesOf(edits), "description": describeEdits(edits)}
	if len(edits) == 1 {
		fields["file_path"] = edits[0].path
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return slices.Clone(request)
	}
	return raw
}

// patch writes edits as one text that every reader of a diff knows.
func patch(edits []edit, dir string) string {
	var b strings.Builder
	for _, e := range edits {
		if e.diff == "" {
			continue
		}
		name := filepath.ToSlash(e.path)
		if rel, err := filepath.Rel(dir, e.path); err == nil && filepath.IsLocal(rel) {
			name = filepath.ToSlash(rel)
		}
		name = strings.TrimPrefix(name, "/")
		from, to := "a/"+name, "b/"+name
		fmt.Fprintf(&b, "diff --git %s %s\n", from, to)
		switch e.kind {
		case "add":
			from = "/dev/null"
		case "delete":
			to = "/dev/null"
		}
		fmt.Fprintf(&b, "--- %s\n+++ %s\n%s", from, to, e.diff)
	}
	return b.String()
}

// edited adds what a finished call changed to the diff of the running turn. A
// change that waits for the owner is only in its request.
func (g *generation) edited(edits []edit) {
	g.edits = append(g.edits, edits...)
	g.tellDiff()
}

func (g *generation) dir() string {
	g.s.mu.Lock()
	defer g.s.mu.Unlock()
	return g.s.session.Dir
}

func (g *generation) tellDiff() {
	turn := g.turn()
	if turn == "" {
		return
	}
	dir := g.dir()
	var all strings.Builder
	for _, e := range g.edits {
		if all.Len() > chattransport.DiffBytes {
			break
		}
		all.WriteString(patch([]edit{e}, dir))
	}
	g.event(turn, chattransport.Event{Kind: chattransport.EventDiff, EventRecord: chattransport.DiffRecord(all.String())})
}

// terminalMeta is what a command printed, for a client that shows no terminal of
// its own. Each piece is added to those before it.
type terminalMeta struct {
	Output *struct {
		Data string `json:"data"`
	} `json:"terminal_output"`
	Delta *struct {
		Data string `json:"data"`
	} `json:"terminal_output_delta"`
	Exit *struct {
		Signal string `json:"signal"`
		Code   *int   `json:"exit_code"`
	} `json:"terminal_exit"`
}

// terminal reads the output and the end of a command from the _meta of an update.
func (t *toolCall) terminal(u toolUpdate) {
	var in terminalMeta
	if !absent(u.Meta) && json.Unmarshal(u.Meta, &in) == nil {
		if in.Output != nil {
			t.printed += in.Output.Data
		}
		if in.Delta != nil {
			t.printed += in.Delta.Data
		}
		if in.Exit != nil {
			t.exit = in.Exit.Code
			switch {
			case in.Exit.Signal != "":
				t.ending = "\n(ended by " + in.Exit.Signal + ")"
			case t.exit != nil && *t.exit != 0:
				t.ending = fmt.Sprintf("\n(exit code %d)", *t.exit)
			}
		}
	}
	if len(t.printed) > maxPrinted {
		// The rest is still longer than a record, which says that it was cut.
		t.printed = strings.Clone(t.printed[len(t.printed)-maxPrinted/2:])
	}
	var raw struct {
		Code *int `json:"exit_code"`
	}
	if !absent(u.Output) && json.Unmarshal(u.Output, &raw) == nil && raw.Code != nil {
		if t.exit = raw.Code; *t.exit != 0 && t.ending == "" {
			t.ending = fmt.Sprintf("\n(exit code %d)", *t.exit)
		}
	}
}

// diffText is a unified diff from its first hunk on, each line with its end. The
// numbers count from the beginning of the two texts, which can be parts of files.
func diffText(old, now string) string {
	a, b := splitLines(old), splitLines(now)
	ops := compareLines(a, b)
	var out strings.Builder
	for i := 0; i < len(ops); {
		if ops[i].sign == ' ' {
			i++
			continue
		}
		start, end, equal := max(0, i-diffContext), i, 0
		for j := i; j < len(ops) && equal <= 2*diffContext; j++ {
			if equal++; ops[j].sign != ' ' {
				equal, end = 0, j+1
			}
		}
		stop := min(len(ops), end+diffContext)
		var minus, plus int
		for _, op := range ops[start:stop] {
			if op.sign != '+' {
				minus++
			}
			if op.sign != '-' {
				plus++
			}
		}
		from, to := ops[start].old, ops[start].now
		if minus > 0 {
			from++
		}
		if plus > 0 {
			to++
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", from, minus, to, plus)
		for _, op := range ops[start:stop] {
			out.WriteByte(op.sign)
			out.WriteString(op.text)
			out.WriteByte('\n')
		}
		i = stop
	}
	return out.String()
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// diffLine is one line of a comparison, with the lines of each text before it.
type diffLine struct {
	sign     byte
	text     string
	old, now int
}

func compareLines(a, b []string) []diffLine {
	head := 0
	for head < len(a) && head < len(b) && a[head] == b[head] {
		head++
	}
	tail := 0
	for tail < len(a)-head && tail < len(b)-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	var out []diffLine
	i, j := 0, 0
	add := func(sign byte) {
		line := diffLine{sign: sign, old: i, now: j}
		if sign == '+' {
			line.text = b[j]
		} else {
			line.text = a[i]
		}
		if sign != '+' {
			i++
		}
		if sign != '-' {
			j++
		}
		out = append(out, line)
	}
	for i < head {
		add(' ')
	}
	endA, endB := len(a)-tail, len(b)-tail
	n, m := endA-head, endB-head
	if n > 0 && m > 0 && n <= maxDiffCells/m {
		// common[x][y] is the length of the longest common part of the rest.
		common := make([][]int32, n+1)
		for x := range common {
			common[x] = make([]int32, m+1)
		}
		for x := n - 1; x >= 0; x-- {
			for y := m - 1; y >= 0; y-- {
				if a[head+x] == b[head+y] {
					common[x][y] = common[x+1][y+1] + 1
				} else {
					common[x][y] = max(common[x+1][y], common[x][y+1])
				}
			}
		}
		for i < endA && j < endB {
			switch x, y := i-head, j-head; {
			case a[i] == b[j]:
				add(' ')
			case common[x+1][y] >= common[x][y+1]:
				add('-')
			default:
				add('+')
			}
		}
	}
	for i < endA {
		add('-')
	}
	for j < endB {
		add('+')
	}
	for i < len(a) {
		add(' ')
	}
	return out
}
