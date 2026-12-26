package script

import (
	"strconv"
	"strings"
	"time"
)

// Kind is what a step does. The words are those of the format.
type Kind string

const (
	Say     Kind = "say"
	Think   Kind = "think"
	Wait    Kind = "wait"
	Read    Kind = "read"
	Run     Kind = "run"
	Edit    Kind = "edit"
	Use     Kind = "use"
	Call    Kind = "call"
	Ask     Kind = "ask"
	Todo    Kind = "todo"
	Context Kind = "context"
	Usage   Kind = "usage"
	Repeat  Kind = "repeat"
	Fail    Kind = "fail"
	Limit   Kind = "limit"
)

// Step is one step of a reply. The fields that its Kind has no use for are empty.
type Step struct {
	Kind Kind
	Line int           // in the script; it tells the steps apart
	Text string        // what is said, asked, used or run, a path, or the pool of a limit
	For  time.Duration // of a wait, of what is used, or until a limit is free
	Body string        // what an edit writes

	Asks          bool // for permission
	Reason        string
	Print         []string
	Fails         bool
	Why           string
	Yes, No       []Step
	Server        string // of a call; Text is the tool
	Arguments     map[string]any
	Choices       []Choice // of a question; No is what follows without an answer
	List          []Entry
	Room          Room
	In, Out, Kept int64 // tokens; Kept came from a cache
	Times         int
	Steps         []Step // that are repeated
}

// Choice is one answer to a question.
type Choice struct {
	Name, About string
	Steps       []Step
}

// Entry is one line of what there is to do. State is in the words of the protocol.
type Entry struct{ Text, State string }

func steps(lines []*line) (all []Step, err error) {
	for _, l := range lines {
		one, err := step(l)
		if err != nil {
			return nil, err
		}
		all = append(all, one)
	}
	return all, nil
}

// reaches says which steps can have a text, and which can have lines below them.
var reaches = map[Kind]struct{ text, below bool }{
	Say: {text: true}, Think: {text: true}, Wait: {}, Read: {below: true}, Run: {below: true}, Edit: {true, true}, Use: {below: true},
	Call: {below: true}, Ask: {below: true}, Todo: {below: true}, Context: {}, Usage: {}, Repeat: {below: true}, Fail: {}, Limit: {},
}

func step(l *line) (s Step, err error) {
	s = Step{Kind: Kind(l.key), Line: l.number, Text: l.value}
	can, known := reaches[s.Kind]
	switch {
	case !known:
		return s, l.wrong("%q is not a step", l.key)
	case len(l.text) > 0 && !can.text:
		return s, l.wrong("no text stands below %q", l.key)
	case len(l.below) > 0 && !can.below:
		return s, l.wrong("nothing stands below %q", l.key)
	case l.value == "" && s.Kind != Say && s.Kind != Think && s.Kind != Todo:
		return s, l.wrong("%q says nothing", l.key)
	}
	switch s.Kind {
	case Say, Think:
		if s.Text = l.all(); s.Text == "" && s.Kind == Say {
			return s, l.wrong("%q says nothing", l.key)
		}
	case Wait:
		s.For, err = span(l, l.value)
	case Read, Run, Edit, Use:
		if s.Kind == Edit {
			if len(l.text) == 0 {
				return s, l.wrong("the new text of the file is missing")
			}
			s.Body = strings.Join(l.text, "\n") + "\n"
		}
		err = s.uses(l)
	case Call:
		server, tool, ok := strings.Cut(l.value, " ")
		if s.Server, s.Text = server, strings.TrimSpace(tool); !ok {
			return s, l.wrong("a call is \"call: SERVER TOOL\"")
		}
		s.Arguments = map[string]any{}
		for _, a := range l.below {
			if len(a.below) > 0 {
				return s, a.wrong("nothing stands below an argument")
			}
			s.Arguments[a.key] = argument(a)
		}
	case Ask:
		for _, c := range l.below {
			var next []Step
			if next, err = steps(c.below); err != nil {
				return s, err
			}
			switch p := append(parts(c.value, "|"), "", ""); {
			case c.key == "skip":
				s.No = next
			case c.key != "choice" || p[0] == "":
				return s, c.wrong("below a question stand \"choice: NAME\" and \"skip\"")
			default:
				s.Choices = append(s.Choices, Choice{Name: p[0], About: p[1], Steps: next})
			}
		}
		if len(s.Choices) == 0 {
			return s, l.wrong("the question has no choice")
		}
	case Todo:
		for _, e := range l.below {
			mark, text, _ := strings.Cut(e.key, "]")
			state := map[string]string{"[ ": "pending", "[>": "in_progress", "[x": "completed"}[mark]
			if state == "" || len(e.below) > 0 {
				return s, e.wrong("below \"todo\" stands \"[ ]\", \"[>]\" or \"[x]\" with a text")
			}
			s.List = append(s.List, Entry{strings.TrimSpace(text), state})
		}
	case Context:
		s.Room, err = room(l)
	case Usage:
		for _, part := range parts(l.value, ",") {
			number, unit, _ := strings.Cut(part, " ")
			to := map[string]*int64{"in": &s.In, "out": &s.Out, "cached": &s.Kept}[strings.TrimSpace(unit)]
			n, bad := strconv.ParseInt(number, 10, 64)
			if to == nil || bad != nil || n < 0 {
				return s, l.wrong("the usage is such as \"5200 in, 840 out, 3000 cached\"")
			}
			*to = n
		}
	case Repeat:
		if s.Times, err = strconv.Atoi(l.value); err != nil || s.Times < 1 {
			return s, l.wrong("%q is not a number of times", l.value)
		}
		if len(l.below) == 0 {
			return s, l.wrong("there is nothing to repeat")
		}
		s.Steps, err = steps(l.below)
	case Limit:
		p := append(parts(l.value, "|"), "")
		s.Text = p[1]
		s.For, err = span(l, p[0])
	}
	return s, err
}

// uses reads what stands below the use of a tool.
func (s *Step) uses(l *line) (err error) {
	for _, b := range l.below {
		if len(b.text) > 0 && b.key != "print" || len(b.below) > 0 && b.key != "yes" && b.key != "no" {
			return b.wrong("nothing stands below %q", b.key)
		}
		switch b.key {
		case "asks":
			s.Asks, s.Reason = true, b.value
		case "took":
			s.For, err = span(b, b.value)
		case "print":
			if s.Kind != Run {
				return b.wrong("only a command prints")
			}
			s.Print = append(s.Print, strings.Split(b.all(), "\n")...)
		case "fails":
			s.Fails, s.Why = true, b.value
		case "yes":
			s.Yes, err = steps(b.below)
		case "no":
			s.No, err = steps(b.below)
		default:
			return b.wrong("%q does not stand below %q", b.key, l.key)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// argument is a whole number, or a text, which can stand in quotes.
func argument(l *line) any {
	text := l.all()
	if n, err := strconv.Atoi(text); err == nil {
		return n
	}
	if len(text) > 1 && text[0] == '"' && text[len(text)-1] == '"' {
		return text[1 : len(text)-1]
	}
	return text
}
