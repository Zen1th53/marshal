package terminal

import (
	"regexp"
	"strings"
	"unicode"
)

// named gives an engine and a model the names they have in the list, however the
// reply calls them, so that each has one name everywhere. What the list does not
// have stays as it is.
func (w *window) named(engine, model string) (string, string) {
	raw := model
	model = titled(model)
	for _, e := range w.engines {
		if !strings.EqualFold(e.ID, engine) && !strings.EqualFold(e.Name, engine) {
			continue
		}
		best, words := "", 0
		for _, m := range e.Models {
			if m.ID == raw || m.Name == raw {
				return e.Name, m.Name
			}
			// "GPT 6 Luna" and "gpt-6-luna" are what the list calls "6 Luna".
			if n := endsWith(wordsOf(model), wordsOf(m.Name)); n > words {
				best, words = m.Name, n
			}
		}
		if best != "" {
			model = best
		}
		return e.Name, model
	}
	if name := w.engineTitle(engine); name != "" {
		return name, model
	}
	if name := engineNames[engine]; name != "" {
		return name, model
	}
	return engine, model
}

// engineNames are for the moment before the list of the engines is there, and for an
// engine that is not in it any more.
var engineNames = map[string]string{"claude": "Claude Code", "codex": "Codex", "antigravity": "Antigravity"}

var dated = regexp.MustCompile(`-(?:\d{8}|latest)$`)

// titled writes the ID of a model like a name: "claude-opus-5-6" is "Claude Opus 5.6".
// What has a space or a capital is a name already.
func titled(id string) string {
	if id == "" || strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsUpper(r) }) {
		return id
	}
	number := func(s string) bool { return s != "" && strings.Trim(s, "0123456789.") == "" }
	var parts []string
	for _, p := range strings.FieldsFunc(dated.ReplaceAllString(id, ""), func(r rune) bool { return r == '-' || r == '_' }) {
		last := len(parts) - 1
		switch {
		case number(p) && last >= 0 && number(parts[last]):
			parts[last] += "." + p
		case p == "gpt":
			parts = append(parts, "GPT")
		default:
			first := []rune(p)
			first[0] = unicode.ToUpper(first[0])
			parts = append(parts, string(first))
		}
	}
	return strings.Join(parts, " ")
}

// stoodFor is the model that has answered, also when the list calls it by an entry that
// stands for another one now.
func (w *window) stoodFor(f Facts) string {
	for _, e := range w.engines {
		if !strings.EqualFold(e.ID, f.Engine) && !strings.EqualFold(e.Name, f.Engine) {
			continue
		}
		for _, m := range e.Models {
			if (m.ID == f.Model || m.Name == f.Model) && m.Stands != "" {
				return m.Stands
			}
		}
	}
	return f.Model
}

var turnStarted = regexp.MustCompile(`^(A turn with )([a-z]+)( started\.)$`)

// journalWords is a line of the journal with the name of an engine in the place of its ID.
func (w *window) journalWords(line string) string {
	line = oneLine(line)
	if m := turnStarted.FindStringSubmatch(line); m != nil {
		engine, _ := w.named(m[2], "")
		return m[1] + engine + m[3]
	}
	return line
}

func wordsOf(name string) []string {
	return strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// endsWith returns how many words end has when all ends with them, else 0.
func endsWith(all, end []string) int {
	if len(end) > len(all) {
		return 0
	}
	for i, word := range end {
		if all[len(all)-len(end)+i] != word {
			return 0
		}
	}
	return len(end)
}

var shell = regexp.MustCompile(`(?s)^((?:\S+ )?)(?:/\S*/)?(?:ba|z|da)?sh -l?c (?:"((?:[^"\\]|\\.)*)"|'((?:[^']|'\\'')*)')$`)

// toolWords say what the engines' own tools do. Their names mean nothing to a user.
var toolWords = map[string]string{
	"tree_find": "Find the place in the tree", "tree_card": "Read the node card",
	"tree_branch": "Look through the branch", "tree_grow": "Find where to grow a branch",
	"Terminal": "Run a command", "Bash": "Run a command", "BashOutput": "Look at what a command printed",
	"KillShell": "Stop a command", "KillBash": "Stop a command", "TaskOutput": "Look at the work of a helper", "TaskStop": "Stop a helper",
	"Task": "Give a helper work", "Agent": "Give a helper work",
	"Read": "Read a file", "Write": "Write a file", "Edit": "Change a file", "MultiEdit": "Change a file", "NotebookEdit": "Change a notebook",
	"Glob": "Look for files", "Grep": "Search in the files", "LS": "Look at a folder",
	"WebFetch": "Look at a page in the Web", "WebSearch": "Search the Web",
	"TodoWrite": "Bring its list up to date", "Skill": "Use a skill", "SlashCommand": "Use a function of its own", "ToolSearch": "Look for the right tool",
	"EnterPlanMode": "Make a plan first", "ExitPlanMode": "Ask you about its plan", "Approve Plan": "Ask you about its plan",
	"AskUserQuestion": "Ask you a question",
}

var (
	changing = regexp.MustCompile(`^(?:Change|Write|Edit|Create|Delete|Move) `)
	humps    = regexp.MustCompile(`^[A-Z][a-z]+(?:[A-Z][a-z]+)+$`)
	hump     = regexp.MustCompile(`([a-z])([A-Z])`)
	ownFile  = regexp.MustCompile(`^(Change|Write|Edit|Read) [^,]*/(?:\.claude/plans|` + brain + `)/([^/,]+)$`)
	wantsOwn = regexp.MustCompile(`^(.+? wants to (?:change|write|edit|read)) [^,]*/(?:\.claude/plans|` + brain + `)/([^/,]+?)([.:]?)$`)
	changes  = regexp.MustCompile(`^.+? wants to change .+:$`)
	wantsUse = regexp.MustCompile(`^(.+? wants to )use "?([A-Za-z]+)"?([.:]?)$`)
	planPart = regexp.MustCompile(`(?m)^plan: (.*)$`)
	marks    = regexp.MustCompile(`(?:^| )#{1,6} `)
)

// brain is where Antigravity keeps the files of a conversation: its plan and its notes.
const brain = `\.gemini/antigravity-cli/brain/[^/,]+`

// ownWords says which of its own files an engine means. Where they lie is nothing to a user.
func ownWords(path, name string) string {
	if strings.Contains(path, "/.claude/plans/") || strings.HasSuffix(name, "plan.md") {
		return "plan"
	}
	return "notes"
}

// toolName is a tool in words, "" when the name is not one that an engine made up.
func toolName(name string) string {
	if words := toolWords[name]; words != "" {
		return words
	}
	if humps.MatchString(name) {
		words := strings.ToLower(hump.ReplaceAllString(name, "$1 $2"))
		return strings.ToUpper(words[:1]) + words[1:]
	}
	return ""
}

// showsChange reports whether a card shows changed lines under its first one. Other cards,
// such as that of a command, can have lines that only look like it.
func showsChange(text string) bool {
	first, _, more := strings.Cut(strings.TrimSpace(text), "\n")
	return more && changes.MatchString(strings.TrimSpace(first))
}

// askWords is what a card asks, and the plan it is about, without the names of the
// engines' own tools. Without a plan of its own, what the text has of it is taken. That
// has lost its lines and can be cut off, so it is read as words only.
func askWords(text, plan string) (string, string) {
	first, rest, _ := strings.Cut(text, "\n")
	if strings.TrimSpace(plan) != "" { // under its first line the text can have the plan again
		text, rest = first, ""
	}
	if m := wantsOwn.FindStringSubmatch(strings.TrimSpace(first)); m != nil {
		text = m[1] + " its own " + ownWords(first, m[2]) + m[3]
		if rest != "" {
			text += "\n" + rest
		}
		return text, plan
	}
	m := wantsUse.FindStringSubmatch(strings.TrimSpace(first))
	if m == nil || toolName(m[2]) == "" {
		return text, plan
	}
	if m[2] != "ExitPlanMode" {
		words := toolName(m[2])
		if text = m[1] + strings.ToLower(words[:1]) + words[1:] + m[3]; rest != "" {
			text += "\n" + rest
		}
		return text, plan
	}
	text = strings.TrimSuffix(m[1], " wants to ") + " has made a plan. Is it to go ahead?"
	if part := planPart.FindStringSubmatch(rest); part != nil && strings.TrimSpace(plan) == "" {
		text += "\n" + strings.TrimSpace(marks.ReplaceAllString(part[1], "\n"))
	}
	return text, plan
}

// stepWords is the title of a step without the shell that an engine wraps around
// its commands: the command itself is what a user looks for. The names of the engines'
// own tools and folders are not shown either.
func stepWords(title string) string {
	if words := toolName(title); words != "" {
		return words
	}
	if m := ownFile.FindStringSubmatch(title); m != nil {
		if m[1] == "Read" {
			return "Read its " + ownWords(title, m[2])
		}
		return "Write down its " + ownWords(title, m[2])
	}
	m := shell.FindStringSubmatch(title)
	if m == nil {
		return title
	}
	if m[3] != "" {
		return m[1] + strings.ReplaceAll(m[3], `'\''`, "'")
	}
	return m[1] + strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\$`, "$", "\\`", "`").Replace(m[2])
}

// changesFiles reports whether a step was to change files, by its title in plain words or
// by the lines that it tells.
func changesFiles(title, change string) bool {
	return change != "" || changing.MatchString(title) && title != "Write to a helper"
}

// rename writes the lines of facts again, after the list of engines has come.
func (w *window) rename() {
	all := append([]*talk{w.main}, w.jobs...)
	if w.main.beside != nil {
		all = append(all, w.main.beside)
	}
	for _, k := range all {
		for i := range k.entries {
			e := &k.entries[i]
			w.renameHead(k, e)
			if f, ok := k.facts[e.Key]; ok {
				text := w.factsLine(f)
				if stoppedFacts(*e) {
					text = stoppedWord + between + text
				}
				if text != e.Text {
					e.Text = text
					e.Rev++
				}
			}
		}
	}
}
