//go:build governed

package chattransport

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Claude Code makes a copy of a conversation when a process starts with
// --fork-session, and saves it with the first message. Until then the copy
// exists only as a claudeCopy, whose text stands in for the ID of the session.

// claudeCopies is the first version that lets the caller name the copy.
var claudeCopies = version{2, 0, 73}

// claudeSavedWait bounds the wait for Claude to write down what it has said.
const claudeSavedWait = 2 * time.Second

const claudeCopyPrefix = "copy:"

// claudeCopy is a copy that was asked for. Its own ID is chosen here.
type claudeCopy struct {
	id     string
	source string
	// end is the last entry of the source when the copy was asked for, and last
	// the last answer up to there. Both are empty when they are not known.
	end, last string
	// cut is the answer after which the copy ends. It is empty for a whole copy.
	cut string
}

func (c claudeCopy) String() string {
	return claudeCopyPrefix + strings.Join([]string{c.id, c.source, c.end, c.last, c.cut}, ":")
}

var claudeID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func parseClaudeCopy(session string) (claudeCopy, bool) {
	rest, ok := strings.CutPrefix(session, claudeCopyPrefix)
	parts := strings.Split(rest, ":")
	if !ok || len(parts) != 5 || !claudeID.MatchString(parts[0]) || !claudeID.MatchString(parts[1]) {
		return claudeCopy{}, false
	}
	for _, id := range parts[2:] {
		if id != "" && !claudeID.MatchString(id) {
			return claudeCopy{}, false
		}
	}
	return claudeCopy{id: parts[0], source: parts[1], end: parts[2], last: parts[3], cut: parts[4]}, true
}

// claudeResumeArgs are the arguments that continue a session, or begin the copy
// that the session stands for.
func claudeResumeArgs(s Session, session string) []string {
	c, ok := parseClaudeCopy(session)
	if !ok {
		return []string{"--resume", session}
	}
	if claudeSaved(s, c.id) != "" {
		return []string{"--resume", c.id} // it was begun, but its first turn was never seen
	}
	args := []string{"--resume", c.source, "--fork-session", "--session-id", c.id}
	cut := c.cut
	if cut == "" && c.last != "" {
		// The source may have gone on since. That is not part of the copy.
		if h, err := readClaudeHistory(claudeSaved(s, c.source)); err == nil && h.end != c.end {
			cut = c.last
		}
	}
	if cut != "" {
		args = append(args, "--resume-session-at", cut)
	}
	return args
}

// Fork copies a session. Claude makes the copy when it is opened.
func (d *ClaudeSession) Fork(ctx context.Context, ref SessionRef) (SessionRef, error) {
	c, h, err := d.copyOf(ctx, ref)
	if err != nil {
		return SessionRef{}, err
	}
	if h != nil && c.end == "" {
		c.end, c.last = h.end, h.answer(h.end)
	}
	return SessionRef{ID: c.String()}, nil
}

// ForkBefore copies a session up to the last answer before a message, which it
// names by the ID the message was sent with. The session itself stays as it is,
// and so do the files. It refuses when Claude does not have the message.
func (d *ClaudeSession) ForkBefore(ctx context.Context, ref SessionRef, message string) (SessionRef, error) {
	c, h, err := d.copyOf(ctx, ref)
	if err != nil {
		return SessionRef{}, err
	}
	if h == nil {
		return SessionRef{}, Refuse(errors.New("Claude's own record of this conversation was not found, so it cannot go back"))
	}
	from := c.cut
	if from == "" {
		from = c.end
	}
	if from == "" {
		from = h.end
	}
	if c.cut, err = h.before(from, message); err != nil {
		return SessionRef{}, err
	}
	return SessionRef{ID: c.String()}, nil
}

// copyOf begins a copy of a session and reads what Claude saved of the source.
// The history is nil when Claude's file is not found.
func (d *ClaudeSession) copyOf(ctx context.Context, ref SessionRef) (claudeCopy, *claudeHistory, error) {
	fail := func(err error) (claudeCopy, *claudeHistory, error) { return claudeCopy{}, nil, Refuse(err) }
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	c, pending := parseClaudeCopy(ref.ID)
	if !pending && !claudeID.MatchString(ref.ID) {
		return fail(errors.New("no session to copy"))
	}
	d.mu.Lock()
	g, err := d.usable()
	if err != nil {
		d.mu.Unlock()
		return claudeCopy{}, nil, err
	}
	s, said := d.session, ""
	if own := g.claude.SessionID(); own == ref.ID {
		if g.running != "" {
			d.mu.Unlock()
			return fail(fmt.Errorf("%w: message %s", ErrTurnBusy, g.running))
		}
		said = g.said
	}
	able := !g.claude.version.before(claudeCopies)
	d.mu.Unlock()
	if !able {
		return claudeCopy{}, nil, Unsupported("claude", "copying a session")
	}
	if pending && claudeSaved(s, c.id) != "" {
		ref.ID, pending = c.id, false
	}
	if !pending {
		c = claudeCopy{source: ref.ID}
	}
	c.id = NewTurn("").ID
	path := claudeSaved(s, c.source)
	if path == "" {
		return c, nil, nil
	}
	// Claude writes its file a moment after it has spoken.
	for until := time.Now().Add(claudeSavedWait); ; {
		h, err := readClaudeHistory(path)
		if err != nil {
			return fail(errors.New("Claude's own record of this conversation cannot be read"))
		}
		if said == "" || h.has(said) || time.Now().After(until) {
			return c, h, nil
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// claudeSaved is the file in which Claude keeps a session, or empty when there
// is none. The name of a session is unique among all projects.
func claudeSaved(s Session, session string) string {
	home := claudeHome(s)
	if home == "" || !claudeID.MatchString(session) {
		return ""
	}
	if !filepath.IsAbs(home) {
		home = filepath.Join(s.Dir, home)
	}
	projects := filepath.Join(home, "projects")
	folders, err := os.ReadDir(projects)
	if err != nil {
		return ""
	}
	for _, folder := range folders {
		path := filepath.Join(projects, folder.Name(), session+".jsonl")
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

// claudeEntry is one line of a saved session that is part of the conversation.
type claudeEntry struct {
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	UUID    string `json:"uuid"`
	Parent  string `json:"parentUuid"`
	Side    bool   `json:"isSidechain"`
	Failed  bool   `json:"isApiErrorMessage"`
	// From is set in a copy whose entries got new IDs.
	From struct {
		Message string `json:"messageUuid"`
	} `json:"forkedFrom"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`

	whole bool // an answer after which a conversation can end
}

type claudeHistory struct {
	entries map[string]claudeEntry
	end     string // the last entry
}

func (h *claudeHistory) has(id string) bool { _, ok := h.entries[id]; return ok }

func readClaudeHistory(path string) (*claudeHistory, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := &claudeHistory{entries: map[string]claudeEntry{}}
	for r := bufio.NewReaderSize(f, 64<<10); ; {
		line, err := r.ReadBytes('\n')
		var e claudeEntry
		// The last line can be half written.
		if json.Unmarshal(line, &e) == nil && e.UUID != "" && !e.Side {
			e.whole = e.Type == "assistant" && !e.Failed && claudeWhole(e.Message.Content)
			e.Message.Content = nil
			h.entries[e.UUID], h.end = e, e.UUID
		}
		if errors.Is(err, io.EOF) {
			return h, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// claudeWhole reports whether an answer has text and waits for no tool.
func claudeWhole(content json.RawMessage) bool {
	var blocks []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return false
	}
	text := false
	for _, b := range blocks {
		if b.Type == "tool_use" {
			return false
		}
		text = text || b.Type == "text"
	}
	return text
}

// back walks from an entry to the beginning, as Claude does when it continues.
func (h *claudeHistory) back(from string) func(yield func(claudeEntry) bool) {
	return func(yield func(claudeEntry) bool) {
		seen := map[string]bool{}
		for e, ok := h.entries[from]; ok && !seen[e.UUID]; e, ok = h.entries[e.Parent] {
			seen[e.UUID] = true
			if !yield(e) {
				return
			}
		}
	}
}

// answer is the last whole answer up to an entry, or empty.
func (h *claudeHistory) answer(from string) string {
	for e := range h.back(from) {
		if e.whole {
			return e.UUID
		}
	}
	return ""
}

// before is the last whole answer before a message of the owner.
func (h *claudeHistory) before(from, message string) (string, error) {
	if message == "" {
		return "", Refuse(errors.New("no message to go back to"))
	}
	named := func(e claudeEntry) bool {
		return e.Type == "user" && (e.UUID == message || e.From.Message == message)
	}
	shortened := false
	for e := range h.back(from) {
		if named(e) {
			if answer := h.answer(e.Parent); answer != "" {
				return answer, nil
			}
			for before := range h.back(e.Parent) {
				shortened = shortened || before.Subtype == "compact_boundary"
			}
			if !shortened {
				return "", Refuse(errors.New("Claude has no answer before this message; start a new conversation instead"))
			}
			break
		}
		shortened = shortened || e.Subtype == "compact_boundary"
	}
	if shortened {
		return "", Refuse(errors.New("Claude has shortened the conversation since then, so it cannot go back that far"))
	}
	return "", Refuse(errors.New("Claude does not have this message in the conversation it goes on with, so it cannot go back to it"))
}

func (v version) before(w version) bool { return slices.Compare(v[:], w[:]) < 0 }
