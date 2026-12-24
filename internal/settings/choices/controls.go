package choices

import "encoding/json"

// The ids of the controls. They are also the names of the saved records.
const (
	Start        = "start"
	Appearance   = "appearance"
	Navigation   = "navigation"
	StatusLine   = "status-line"
	OpenWeb      = "open-web"
	CrashReports = "crash-reports"
	Permissions  = "permissions"
	// FileChanges is replaced by Permissions. It is on no page, and stays only
	// until the root has stopped reading it.
	FileChanges = "file-changes"
)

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
	hidden                  bool     // not on the page
	options                 []Option // the first is the default; none when they come from elsewhere
}

// controls are all settings, in the order of the page.
var controls = []control{
	{heading: "Conversations", id: Start, title: "A new conversation starts with", kind: Choice, perProject: true,
		why: "Change it if you keep choosing the same model by hand."},
	{heading: "Conversations", id: Permissions, title: "Permissions a new conversation starts with", kind: Choice, perProject: true,
		why: "Change it if a new conversation should ask you more, or less, than its engine does at first."},
	{heading: "Conversations", id: FileChanges, title: "File changes", kind: Choice, perProject: true, hidden: true,
		options: []Option{{ID: "free", Name: "Free"}, {ID: "ask", Name: "Ask first"}}},

	{heading: "Look", id: Appearance, title: "Appearance", kind: Choice,
		why:     "Change it if Marshal should not follow the look of your system.",
		options: []Option{{ID: "system", Name: "As the system"}, {ID: "dark", Name: "Dark"}, {ID: "light", Name: "Light"}}},
	{heading: "Look", id: Navigation, title: "Navigation in the Web window", kind: Choice,
		why:     "Take the rail if you often go from page to page; the menu leaves more room.",
		options: []Option{{ID: "menu", Name: "Menu from the M"}, {ID: "icons", Name: "Icon rail"}}},
	{heading: "Look", id: StatusLine, title: "Status line", kind: Items, perProject: true,
		why: "Turn off what you never look at, and put first what you look at most."},

	{heading: "Marshal", id: OpenWeb, title: "Open the Web window when Marshal starts", kind: OnOff,
		why:     "Turn it on if you work in the Web window rather than in the terminal.",
		options: []Option{{ID: "off", Name: "No"}, {ID: "on", Name: "Yes"}}},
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
	switch c.id {
	case Start:
		return write(Beginning{})
	case Permissions:
		return write(map[string]Allowed{})
	case StatusLine:
		return b.line.Default
	}
	return write(c.options[0].ID)
}

// fits reports whether data is a value of this control.
func (b *Box) fits(c control, data []byte) bool {
	switch c.id {
	case Start:
		var s *Beginning
		return json.Unmarshal(data, &s) == nil && s != nil
	case Permissions:
		return fitsAllowed(data)
	case StatusLine:
		return b.line.Fits(data)
	}
	return c.offers(text(data))
}

func (c control) offers(option string) bool {
	for _, o := range c.options {
		if o.ID == option {
			return true
		}
	}
	return false
}

func text(data []byte) string {
	var s string
	_ = json.Unmarshal(data, &s) // anything else is "", which no control offers
	return s
}

func write(v any) []byte {
	data, _ := json.Marshal(v) // only plain strings are written: cannot fail
	return data
}
