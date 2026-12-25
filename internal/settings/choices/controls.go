package choices

import (
	"context"
	"encoding/json"
)

// The ids of the controls. They are also the names of the saved records.
const (
	Start        = "start"
	Appearance   = "appearance"
	Navigation   = "navigation"
	StatusLine   = "status-line"
	OpenWeb      = "open-web"
	CrashReports = "crash-reports"
	Permissions  = "permissions"

	// The later ones are on the page only when somebody obeys them.
	Memory          = "memory"
	ClaudeServices  = "claude-services"
	Workers         = "workers"
	WorkersAtOnce   = "workers-at-once"
	WorkersOfEngine = "workers-of-engine"
	WorkerMinutes   = "worker-minutes"
	WorkerSilence   = "worker-silence"
	TestCommand     = "test-command"
	Movement        = "movement"
	Notices         = "notices"
	Engines         = "engines"
	Accounts        = "accounts"
	Updates         = "updates"
	Heat            = "heat"
)

// Usual is the option that leaves a number to whoever obeys it.
const Usual = "usual"

// Kind says how a control is drawn.
type Kind string

const (
	Choice Kind = "choice" // one of the options in each part
	OnOff  Kind = "on-off" // the two options "on" and "off"
	Items  Kind = "items"  // things that are turned on or off and moved
)

// Option is one thing to click.
type Option struct {
	ID, Name string
	Chosen   bool
}

// control is what is fixed about a setting.
type control struct {
	heading, id, title, why string
	kind                    Kind
	perProject              bool     // a project may have its own value
	projectOnly             bool     // only a project has a value
	later                   bool     // on the page only when it is obeyed
	options                 []Option // the first is the default; none when own is set
	// unread is the option that counts when a value could not be read. "" lets the
	// user's own count, or the default.
	unread string
	// lost and instead make the sentence of Look, where the title and the words of
	// the value would not do.
	lost, instead string
	own           *own // a value that is more than one of fixed options
}

// own is a value of its own shape.
type own struct {
	first []byte // the default
	fits  func(data []byte) bool
	draw  func(data []byte, o Offered) (parts []Part, words, note string)
	// words says a value without asking anybody.
	words func(data []byte) string
	// pick turns the id of a clicked option into what merge puts into the saved
	// value. Without merge it is the whole value.
	pick   func(ctx context.Context, a Asked, option string) ([]byte, error)
	merge  func(saved, picked []byte) []byte
	strict bool // when a value could not be read the default counts, never the user's
}

var yesNo = []Option{{ID: "on", Name: "Yes"}, {ID: "off", Name: "No"}}

// controls are all settings, in the order of the page.
var controls = []control{
	{heading: "Conversations", id: Start, title: "A new conversation starts with", kind: Choice, perProject: true, own: &start,
		why: "Change it if you keep choosing the same model by hand."},
	{heading: "Conversations", id: Permissions, title: "Permissions for new conversations and workers", kind: Choice, perProject: true, own: &permissions,
		lost: "which permissions a conversation starts with",
		why:  "Change it if an engine should ask you more, or less, than it does at first. Workers, plans, reviews and the drawing of the map begin with it too, but work that you order in a conversation keeps the permissions of that conversation when it uses the same engine. If they only let it read, a worker stops and asks you before its first change."},
	{heading: "Conversations", id: Memory, title: "Tell a new conversation what the project remembers", kind: Choice, perProject: true, later: true, unread: "off",
		why:     "Take No if a new conversation should begin without what was kept in the memory; new workers then begin without it too.",
		options: yesNo},
	{heading: "Conversations", id: ClaudeServices, title: "Services of your Claude account", kind: OnOff, perProject: true, later: true, unread: "off",
		why:     "Turn it on if a conversation with Claude needs the mail, drive and other services of your account; they can use many tokens. It counts from the next conversation on.",
		options: []Option{{ID: "off", Name: "No"}, {ID: "on", Name: "Yes"}}},

	{heading: "Workers", id: Workers, title: "Workers use", kind: Choice, perProject: true, later: true, own: &workers,
		why: "Change it if workers should use another engine or model than the conversation. Each engine keeps its own model. What the order itself names counts first. What workers may do without asking comes from the conversation that orders them, or from Permissions above."},
	{heading: "Workers", id: WorkersAtOnce, title: "Workers at the same time", kind: Choice, perProject: true, later: true, unread: Usual,
		why: "Take fewer if the computer becomes slow; the others wait for a place.",
		options: []Option{{ID: Usual, Name: "What this computer carries"}, {ID: "1", Name: "1"}, {ID: "2", Name: "2"}, {ID: "3", Name: "3"}, {ID: "4", Name: "4"},
			{ID: "6", Name: "6"}, {ID: "8", Name: "8"}, {ID: "12", Name: "12"}, {ID: "16", Name: "16"}, {ID: "0", Name: "No limit"}}},
	{heading: "Workers", id: WorkersOfEngine, title: "Workers of one engine at the same time", kind: Choice, perProject: true, later: true, own: &workersOfEngine,
		why: "Take fewer if the limit of one engine is used up too fast."},
	{heading: "Workers", id: WorkerMinutes, title: "Longest time for a worker", kind: Choice, perProject: true, later: true, unread: Usual,
		why: "A worker is stopped after this time, and its work is kept; take more for long tasks.",
		options: []Option{{ID: Usual, Name: "The usual time"}, {ID: "15", Name: "15 minutes"}, {ID: "30", Name: "30 minutes"}, {ID: "60", Name: "1 hour"},
			{ID: "120", Name: "2 hours"}, {ID: "240", Name: "4 hours"}, {ID: "480", Name: "8 hours"}, {ID: "1440", Name: "24 hours"}, {ID: "0", Name: "No limit"}}},
	{heading: "Workers", id: WorkerSilence, title: "Tell me when a worker is silent for", kind: Choice, perProject: true, later: true, unread: Usual,
		why: "Take less if you want to hear sooner that a worker may hang.",
		options: []Option{{ID: Usual, Name: "The usual time"}, {ID: "5", Name: "5 minutes"}, {ID: "15", Name: "15 minutes"}, {ID: "30", Name: "30 minutes"},
			{ID: "60", Name: "1 hour"}, {ID: "0", Name: "Never tell me"}}},
	{heading: "Workers", id: TestCommand, title: "Test command of this project", kind: Choice, projectOnly: true, later: true, own: &testCommand,
		why: "Change it if workers should test this project in another way than Marshal finds."},

	{heading: "Look", id: Appearance, title: "Appearance", kind: Choice,
		why:     "Change it if Marshal should not follow the look of your system.",
		options: []Option{{ID: "system", Name: "As the system"}, {ID: "dark", Name: "Dark"}, {ID: "light", Name: "Light"}}},
	{heading: "Look", id: Navigation, title: "Navigation in the Web window", kind: Choice,
		why:     "Take the rail if you often go from page to page; the menu leaves more room.",
		options: []Option{{ID: "menu", Name: "Menu from the M"}, {ID: "icons", Name: "Icon rail"}}},
	{heading: "Look", id: StatusLine, title: "Status line", kind: Items, perProject: true,
		why: "Turn off what you never look at, and put first what you look at most."},
	{heading: "Look", id: Movement, title: "Movement in the terminal window", kind: OnOff, later: true,
		why:     "Turn it off if moving signs disturb you.",
		options: yesNo},

	{heading: "Marshal", id: Engines, title: "Engines Marshal may use", kind: Choice, perProject: true, later: true, own: &enginesUsed,
		lost: "which engines are switched off", instead: "every engine can be used",
		why: "Switch an engine off if it should be neither offered nor used."},
	{heading: "Marshal", id: Accounts, title: "Account of an engine", kind: Choice, perProject: true, later: true, own: &accounts,
		lost: "which account you chose", instead: "it uses the usual one",
		why: "Change it if you have several accounts; it counts from the next conversation or worker on."},
	{heading: "Marshal", id: OpenWeb, title: "Open the Web window when Marshal starts", kind: OnOff,
		why:     "Turn it on if you work in the Web window rather than in the terminal.",
		options: []Option{{ID: "off", Name: "No"}, {ID: "on", Name: "Yes"}}},
	{heading: "Marshal", id: Notices, title: "Call me when I look elsewhere", kind: OnOff, perProject: true, later: true,
		why:     "Turn it off if the terminal should not call you when a reply is done or a question waits.",
		options: yesNo},
	{heading: "Marshal", id: Heat, title: "Warn me when the computer is hot", kind: Choice, later: true, own: &hot,
		why: "Take No if these warnings disturb you. Marshal only warns; it holds no work back because of heat."},
	{heading: "Marshal", id: Updates, title: "Look for a newer Marshal", kind: OnOff, later: true, unread: "off",
		why:     "Turn it off if Marshal should ask for a newer version only when you click.",
		options: yesNo},
	{heading: "Marshal", id: CrashReports, title: "Send crash reports", kind: Choice,
		why:     "Reports help to repair Marshal; change it if you do not want to be asked.",
		options: []Option{{ID: "ask", Name: "Ask each time"}, {ID: "always", Name: "Always"}, {ID: "never", Name: "Never"}}},
}

// IDs returns the ids of all settings, in the order of the page.
func IDs() []string {
	ids := make([]string, len(controls))
	for i, c := range controls {
		ids[i] = c.id
	}
	return ids
}

// Title returns the name of a setting for the user.
func Title(id string) string {
	c, _ := find(id)
	return c.title
}

func find(id string) (control, bool) {
	for _, c := range controls {
		if c.id == id {
			return c, true
		}
	}
	return control{}, false
}

// first returns the default value as it is saved.
func (b *Box) first(c control) []byte {
	switch {
	case c.id == StatusLine:
		return b.line.Default
	case c.own != nil:
		return c.own.first
	}
	return write(c.options[0].ID)
}

// fits reports whether data is a value of this control.
func (b *Box) fits(c control, data []byte) bool {
	switch {
	case c.id == StatusLine:
		return b.line.Fits(data)
	case c.own != nil:
		return c.own.fits(data)
	}
	return c.offers(Text(data))
}

// Say puts a saved value into words, without asking anybody. A value that is not
// one of this setting is "".
func (b *Box) Say(id string, data []byte) string {
	c, ok := find(id)
	switch {
	case !ok || !b.fits(c, data):
		return ""
	case c.id == StatusLine:
		return b.line.Words(data)
	case c.own != nil:
		return c.own.words(data)
	}
	for _, o := range c.options {
		if o.ID == Text(data) {
			return o.Name
		}
	}
	return ""
}

func (c control) offers(option string) bool {
	for _, o := range c.options {
		if o.ID == option {
			return true
		}
	}
	return false
}

// Text returns a saved value that is one of the fixed options, or a command.
func Text(data []byte) string {
	var s string
	_ = json.Unmarshal(data, &s) // anything else is "", which no control offers
	return s
}

func write(v any) []byte {
	data, _ := json.Marshal(v) // only plain strings are written: cannot fail
	return data
}
