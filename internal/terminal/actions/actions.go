package actions

import (
	"github.com/Zen1th53/marshal/internal/terminal/actions/auto"
	"github.com/Zen1th53/marshal/internal/terminal/actions/security"
)

// What an entry does.
const (
	New           = "new"
	Conversations = "conversations"
	Engines       = "engines"
	Functions     = "functions"
	Settings      = "settings"
	Help          = "help"
	Stop          = "stop"
	Web           = "web"
	Quit          = "quit"
	Security      = security.ID
	Auto          = auto.ID
)

// SecurityLine is what a click on the locked Security entry says.
const SecurityLine = security.Line

// AutoLine is what a click on the locked entry of Marshal's own Auto says.
const AutoLine = auto.Line

// Entry is one thing to do, done by one click.
type Entry struct {
	ID, Label string
	Note      string // why it is not possible now
	Off       bool
	Locked    bool // not part of Marshal yet: shown dimmed, a click only says so
}

// Now is what decides which entries there are.
type Now struct {
	Running   bool // a reply is coming, and Stop can end it
	Bound     bool // a reply is coming that this window has to read to its end
	Web       bool // there is a Web window
	Functions bool // there are functions to use
	Empty     bool // nothing was said yet
	Trouble   bool // the last reply failed
}

var labels = map[string]string{
	New: "New conversation", Conversations: "Conversations", Engines: "Model and effort",
	Functions: "Functions", Settings: "Settings", Help: "Help and updates",
	Stop: "Stop", Web: "Open in browser", Quit: "Quit",
}

// Get returns the entry with its label.
func Get(id string) Entry { return Entry{ID: id, Label: labels[id]} }

// Menu returns the entries of the Actions menu.
func Menu(now Now) []Entry {
	var entries []Entry
	if now.Running {
		entries = append(entries, Get(Stop))
	}
	for _, id := range []string{New, Conversations, Engines} {
		e := Get(id)
		if now.Bound {
			e.Off, e.Note = true, "after this reply"
		}
		entries = append(entries, e)
	}
	entries = append(entries, Get(Functions),
		Entry{ID: Auto, Label: auto.Label, Note: auto.Note, Locked: true}, Get(Settings),
		Entry{ID: Security, Label: security.Label, Note: security.Note, Locked: true}, Get(Help))
	if now.Web {
		entries = append(entries, Get(Web))
	}
	return append(entries, Get(Quit))
}

// Chips returns the likeliest next steps, for under a reply.
func Chips(now Now) []Entry {
	switch {
	case now.Running || now.Bound:
		return nil
	case now.Empty && now.Functions:
		return []Entry{Get(Conversations), Get(Engines), Get(Functions)}
	case now.Empty:
		return []Entry{Get(Conversations), Get(Engines)}
	case now.Trouble:
		return []Entry{Get(Engines), Get(New)}
	}
	return []Entry{Get(New), Get(Conversations), Get(Engines)}
}
