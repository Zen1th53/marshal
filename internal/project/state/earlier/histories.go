package earlier

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Versions 1.0 kept no conversation themselves: the text stayed in the history
// of the engine that held it, and they read it there. So does this, for the
// conversations that were held in this folder.
type engine struct {
	name  string // the first part of a conversation's ID
	label string // for a sentence
	home  string // environment variable for the engine's folder
	usual string // that folder below the user's home, without the variable
	sub   string // the histories in it

	files func(r Reader, dir string, st saved) ([]string, error)
	read  func(r Reader, file string, short bool) (history, error)
}

var engines = []engine{
	{"claude", "Claude Code", "CLAUDE_CONFIG_DIR", ".claude", "projects", claudeFiles, readLines(claudeLine)},
	{"codex", "Codex", "CODEX_HOME", ".codex", "sessions", codexFiles, readLines(codexLine)},
	{"agy", "Antigravity", "", ".gemini/antigravity-cli", "conversations", agyFiles, readAgy},
}

// history is one file of an engine.
type history struct {
	session string
	folder  string // where it was held
	turns   []Turn
	unclear bool // something was left out
}

func (e engine) dir(r Reader) (string, error) {
	if set := strings.TrimSpace(os.Getenv(e.home)); e.home != "" && set != "" {
		if !filepath.IsAbs(set) {
			set = filepath.Join(r.Folder, set)
		}
		return filepath.Join(set, e.sub), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, filepath.FromSlash(e.usual), e.sub), err
}

// histories lists an engine's conversations held in this folder.
func (r Reader) histories(e engine, st saved) ([]source, string) {
	files, refused, err := r.allowed(e, st)
	failed := err != nil
	until := r.lastUsed()
	var list []source
	for _, file := range files {
		h, err := e.read(r, file, true)
		if err != nil {
			failed = failed || !missing(err)
			continue
		}
		if !r.heldHere(h.folder) || len(h.turns) == 0 || h.turns[0].Time.After(until) {
			continue
		}
		c := source{session: h.session, began: h.turns[0].Time}
		c.ID, c.Title = e.name+"/"+nameOf(file), title(cmp.Or(firstAsked(h.turns), h.turns[0].Text))
		for _, part := range []string{file, file + "-wal"} {
			if info, err := os.Stat(part); err == nil && info.ModTime().After(c.Time) {
				c.Time = info.ModTime().UTC()
			}
		}
		list = append(list, c)
	}
	return list, noteFor(e.label, refused, failed)
}

func noteFor(engine string, refused, failed bool) string {
	switch {
	case failed:
		return "Some earlier conversations with " + engine + " could not be read and were left out."
	case refused:
		return "Earlier conversations with " + engine + " were left out, because the earlier Marshal was not allowed to read them."
	}
	return ""
}

func (r Reader) historyTurns(e engine, st saved, name string) ([]Turn, []string, error) {
	files, _, err := r.allowed(e, st)
	if err != nil {
		return nil, nil, err
	}
	for _, file := range files {
		if nameOf(file) != name {
			continue
		}
		h, err := e.read(r, file, false)
		if err != nil {
			return nil, nil, err
		}
		if !r.heldHere(h.folder) || len(h.turns) == 0 || h.turns[0].Time.After(r.lastUsed()) {
			break
		}
		if h.unclear {
			return h.turns, []string{someLeftOut}, nil
		}
		return h.turns, nil, nil
	}
	return nil, nil, ErrGone
}

var errRefused = errors.New("the user forbade to read this")

// allowed are the files of an engine without those that the user forbade.
func (r Reader) allowed(e engine, st saved) (files []string, refused bool, err error) {
	dir, err := e.dir(r)
	if err != nil {
		return nil, false, err
	}
	all, err := e.files(r, dir, st)
	if missing(err) {
		return nil, false, nil
	}
	if errors.Is(err, errRefused) {
		return nil, true, nil
	}
	for _, file := range all {
		if st.refused(file) || r.exact && !r.outside(file) {
			refused = true
			continue
		}
		files = append(files, file)
	}
	return files, refused, err
}

func nameOf(file string) string {
	return strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
}

// heldHere reports whether a conversation was held in this folder. Codex, as
// the Marshal, was started in a folder of the old state.
func (r Reader) heldHere(folder string) bool {
	if folder == "" {
		return false
	}
	if r.exact {
		return folder == r.Folder || folder == r.path("marshal")
	}
	if resolved, err := filepath.EvalSymlinks(folder); err == nil {
		folder = resolved
	}
	folder = filepath.Clean(folder)
	return folder == r.Folder || folder == r.path("marshal")
}

var notInName = regexp.MustCompile(`[^a-zA-Z0-9]`)

// claudeFiles: Claude Code has a folder for each project, named by its path.
func claudeFiles(r Reader, dir string, _ saved) ([]string, error) {
	return filesIn(filepath.Join(dir, notInName.ReplaceAllString(r.Folder, "-")), ".jsonl")
}

func filesIn(dir, end string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	var files []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), end) {
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	return files, err
}

// codexFiles: Codex has one folder for all projects, sorted by day.
func codexFiles(_ Reader, dir string, _ saved) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			if path != dir && missing(err) {
				return nil
			}
			return err
		}
		if e.Type().IsRegular() && strings.HasSuffix(path, ".jsonl") {
			files = append(files, path)
		}
		return nil
	})
	return files, err
}

// line is what one line of a history says.
type line struct {
	session, folder string
	turns           []Turn
	repeated        bool // Codex: what the model was sent, beside what the user wrote
}

const (
	longestLine = 16 << 20
	// A short reading ends with the first message, or gives up after this many
	// lines once it has something to show.
	shortLines = 200
)

func readLines(parse func([]byte) (line, error)) func(Reader, string, bool) (history, error) {
	return func(r Reader, file string, short bool) (history, error) {
		f, err := os.Open(file)
		if err != nil {
			return history{}, err
		}
		defer f.Close()
		var h history
		var sent []bool // by turn: a user's turn that is only known as sent
		own := false    // what the user wrote is there by itself
		in := bufio.NewReaderSize(f, 64<<10)
		for n := 0; ; n++ {
			raw, tooLong, err := nextLine(in)
			if err != nil && !errors.Is(err, io.EOF) {
				return history{}, err
			}
			if errors.Is(err, io.EOF) {
				break // what stands after the last line break is not whole yet
			}
			if tooLong {
				h.unclear = true
				continue
			}
			if len(bytes.TrimSpace(raw)) == 0 {
				continue
			}
			l, err := parse(raw)
			if err != nil {
				h.unclear = true
				continue
			}
			if h.session == "" {
				h.session = l.session
			}
			if h.folder == "" {
				if h.folder = l.folder; h.folder != "" && !r.heldHere(h.folder) {
					return h, nil // of another project
				}
			}
			for _, t := range l.turns {
				if t.Speaker == User {
					if ofMarshal(t.Text) {
						h.turns = nil
						return h, nil // a question of Marshal to an engine, not a conversation
					}
					if !written(t.Text) {
						continue
					}
					own = own || !l.repeated
				}
				h.turns, sent = append(h.turns, t), append(sent, l.repeated && t.Speaker == User)
			}
			if short && h.folder != "" && (own || len(h.turns) > 0 && n > shortLines) {
				break
			}
		}
		if own {
			kept := h.turns[:0]
			for i, t := range h.turns {
				if !sent[i] {
					kept = append(kept, t)
				}
			}
			h.turns = kept
		}
		return h, nil
	}
}

// nextLine reads a line up to its line break, and passes over one that is
// longer than any message.
func nextLine(in *bufio.Reader) (raw []byte, tooLong bool, err error) {
	for {
		part, err := in.ReadSlice('\n')
		if len(raw)+len(part) > longestLine {
			raw, tooLong = nil, true
		}
		if !tooLong {
			raw = append(raw, part...)
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return raw, tooLong, err
		}
	}
}

// ofMarshal knows a question that the old Marshal asked an engine by itself.
func ofMarshal(text string) bool {
	text = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "/plan "))
	return strings.HasPrefix(text, "[MARSHAL noninteractive role turn") ||
		strings.HasPrefix(text, "This is a noninteractive Marshal role turn.")
}

// An engine's own wrapper: <system-reminder>, <environment_context> and others.
// HTML has no such names, so a message that begins with it stays.
var wrapper = regexp.MustCompile(`^<[a-zA-Z]+[-_][a-zA-Z_-]+[ >]`)

// written reports whether the user wrote this, and not the engine or the old
// Marshal in the user's place.
func written(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || wrapper.MatchString(text) {
		return false
	}
	for _, own := range []string{"[Marshal]", "Decision request (", "Reminder: decision request ", "# AGENTS.md instructions"} {
		if strings.HasPrefix(text, own) {
			return false
		}
	}
	return true
}

type piece struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func claudeLine(raw []byte) (line, error) {
	var e struct {
		Type    string    `json:"type"`
		Session string    `json:"sessionId"`
		Folder  string    `json:"cwd"`
		Time    time.Time `json:"timestamp"`
		Meta    bool      `json:"isMeta"`
		Side    bool      `json:"isSidechain"`
		Summary bool      `json:"isCompactSummary"` // written by Claude Code when the talk grew too long
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return line{}, err
	}
	if e.Type != User && e.Type != Assistant || e.Meta || e.Side || e.Summary {
		return line{}, nil
	}
	l := line{session: e.Session, folder: e.Folder}
	var plain string
	pieces := []piece{}
	if json.Unmarshal(e.Message.Content, &plain) == nil {
		pieces = append(pieces, piece{"text", plain})
	} else if err := json.Unmarshal(e.Message.Content, &pieces); err != nil {
		return line{}, err
	}
	for _, p := range pieces {
		if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
			l.turns = append(l.turns, Turn{Speaker: e.Type, Text: p.Text, Time: e.Time})
		}
	}
	return l, nil
}

func codexLine(raw []byte) (line, error) {
	var e struct {
		Type    string          `json:"type"`
		Time    time.Time       `json:"timestamp"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &e); err != nil {
		return line{}, err
	}
	var l line
	switch e.Type {
	case "session_meta":
		var p struct {
			ID     string `json:"id"`
			Folder string `json:"cwd"`
		}
		err := json.Unmarshal(e.Payload, &p)
		l.session, l.folder = p.ID, p.Folder
		return l, err
	case "event_msg": // what the user wrote
		var p struct {
			Type    string          `json:"type"`
			Message json.RawMessage `json:"message"`
		}
		if err := json.Unmarshal(e.Payload, &p); err != nil || p.Type != "user_message" {
			return l, err
		}
		var text string
		err := json.Unmarshal(p.Message, &text)
		l.turns = []Turn{{Speaker: User, Text: text, Time: e.Time}}
		return l, err
	case "response_item":
		var p struct {
			Type    string          `json:"type"`
			Role    string          `json:"role"`
			Phase   string          `json:"phase"`
			Content json.RawMessage `json:"content"`
		}
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return l, err
		}
		// What Codex says between its steps is not its answer.
		if p.Type != "message" || p.Role != User && p.Role != Assistant || p.Role == Assistant && p.Phase != "" && p.Phase != "final_answer" {
			return l, nil
		}
		var pieces []piece
		if err := json.Unmarshal(p.Content, &pieces); err != nil {
			return l, err
		}
		l.repeated = p.Role == User
		for _, c := range pieces {
			if (c.Type == "input_text" || c.Type == "output_text") && strings.TrimSpace(c.Text) != "" {
				l.turns = append(l.turns, Turn{Speaker: p.Role, Text: c.Text, Time: e.Time})
			}
		}
	}
	return l, nil
}
