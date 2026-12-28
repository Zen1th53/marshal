package actions

import (
	"slices"
	"strings"

	"github.com/Zen1th53/marshal/internal/terminal/actions/auto"
	"github.com/Zen1th53/marshal/internal/terminal/actions/security"
)

// What an entry does.
const (
	New           = "new"
	Conversations = "conversations"
	Engines       = "engines"
	Permissions   = "permissions"
	Functions     = "functions"
	Settings      = "settings"
	Help          = "help"
	Stop          = "stop"
	Web           = "web"
	Quit          = "quit"
	Memory        = "memory"
	States        = "states"
	Activity      = "activity"
	Find          = "find"
	Folder        = "folder"
	Back          = "back"
	Report        = "report"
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
	Limited   bool // with Trouble: only because a limit is used up, so nothing is to be reported
	Said      bool // something stands on the screen to find words in
	Memory    bool // the memories can be shown
	States    bool // it can be told how the engines and the computer stand
	Activity  bool // it can be told what was done
	Folder    bool // another project can be opened
	Report    bool // a problem can be reported
	Permitted bool // the engine has permission modes to choose from
	Back      bool // the conversation has a message to go back to
}

var labels = map[string]string{
	New: "New conversation", Conversations: "Conversations", Engines: "Model and effort",
	Functions: "Functions", Settings: "Settings", Help: "Help and updates",
	Stop: "Stop", Web: "Open in browser", Quit: "Quit",
	Memory: "Memory", States: "Engines and limits", Activity: "Activity", Find: "Find in this conversation",
	Folder: "Another project", Report: "Report this", Permissions: "Permissions",
	Back: "Go back to an earlier message",
}

// others are other plain words for the entries, for whoever looks for one.
var others = map[string]string{
	New: "start begin fresh empty chat", Conversations: "history sessions earlier chats resume continue rename delete",
	Engines:     "engine claude codex antigravity change switch thinking level second two both models lead advise adviser swap",
	Permissions: "permission mode ask allow access approve approval read-only full rights",
	Functions:   "work workers tasks plan build review deliver merge changes diff result tests goal design requirements branch branches leftovers tidy clean",
	Settings:    "options preferences colours theme dark light status line notifications configure",
	Help:        "version check doctor ready report problem bug upgrade newer backup copy copies save",
	Stop:        "cancel interrupt end halt", Web: "web window page link", Quit: "exit leave close end",
	Memory:   "memories remember remembered forget notes knowledge",
	States:   "sign in login signed out account quota usage left reset health status computer temperature disk memory",
	Activity: "logs journal history events running now", Find: "search look for text word",
	Back:   "rewind undo fork branch copy again before",
	Folder: "open change directory switch", Security: "safety", Auto: "automatic by itself",
}

// Search returns the entries in which every word of the text stands, by their
// label or by another word for them. All of them fit an empty text.
func Search(entries []Entry, text string) []Entry {
	var fit []Entry
	for _, e := range entries {
		in := strings.ToLower(e.Label + " " + others[e.ID])
		if !slices.ContainsFunc(strings.Fields(strings.ToLower(text)), func(word string) bool { return !strings.Contains(in, word) }) {
			fit = append(fit, e)
		}
	}
	return fit
}

// Get returns the entry with its label.
func Get(id string) Entry { return Entry{ID: id, Label: labels[id]} }

// Menu returns the entries of the Actions menu.
func Menu(now Now) []Entry {
	var entries []Entry
	if now.Running {
		entries = append(entries, Get(Stop))
	}
	for _, id := range []string{New, Conversations, Back, Engines, Permissions} {
		if id == Permissions && !now.Permitted || id == Back && !now.Back {
			continue
		}
		e := Get(id)
		if now.Bound {
			e.Off, e.Note = true, "after this reply"
		}
		entries = append(entries, e)
	}
	some := func(there bool, id string) {
		if there {
			entries = append(entries, Get(id))
		}
	}
	some(now.Said, Find)
	entries = append(entries, Get(Functions), Entry{ID: Auto, Label: auto.Label, Note: auto.Note, Locked: true})
	some(now.Memory, Memory)
	some(now.States, States)
	some(now.Activity, Activity)
	entries = append(entries, Get(Settings), Entry{ID: Security, Label: security.Label, Note: security.Note, Locked: true})
	some(now.Folder, Folder)
	entries = append(entries, Get(Help))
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
	case now.Trouble && now.Report && !now.Limited:
		return []Entry{Get(Engines), Get(New), Get(Report)}
	case now.Trouble:
		return []Entry{Get(Engines), Get(New)}
	}
	return []Entry{Get(New), Get(Conversations), Get(Engines)}
}
