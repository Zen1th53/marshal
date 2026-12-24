package settings

import "context"

// Needs is what this branch gets from outside. A missing function is no error:
// without a store the defaults count and nothing can be changed.
type Needs struct {
	User    Store // the user's own settings, the same in every project
	Project Store // this project's settings; empty when no project is open

	// Engines names the engines that can be used here. It should answer at once.
	Engines func(ctx context.Context) ([]Named, error)
	// Models names the models of one engine. It is asked only about an engine
	// that was chosen.
	Models func(ctx context.Context, engineID string) ([]Model, error)
}

// Store keeps small records under plain names. Get returns nothing, and no error,
// when there is no record. Put replaces a record; the bytes must come back as
// they were given.
type Store struct {
	Get func(name string) ([]byte, error)
	Put func(name string, data []byte) error
}

// Named is an engine or an effort: its id and its name for the user.
type Named struct{ ID, Name string }

// Model is a model with the efforts it knows; none when there is no choice.
type Model struct {
	ID, Name string
	Efforts  []Named
}

// Group is a heading of the Settings page with its settings.
type Group struct {
	Heading  string
	Settings []Setting
}

// Setting is one control as it is now.
type Setting struct {
	ID, Title  string
	Why        string // one line: why one would change it
	Kind       Kind
	Parts      []Part // for KindChoice and KindOnOff; a click on an option calls Set
	Items      []Item // for KindItems; clicks call ShowInStatusLine and MoveInStatusLine
	Words      string // the present value in words
	Default    bool   // the present value is the default: "back to default" has nothing to do
	From       From
	PerProject bool   // offer "only in this project" (OnlyHere)
	Note       string // one plain sentence when something is missing; mostly ""
}

// Kind says how a control is drawn.
type Kind string

const (
	KindChoice Kind = "choice" // one option in each part is chosen
	KindOnOff  Kind = "on-off" // one part with the options "on" and "off"
	KindItems  Kind = "items"  // each item is on or off and can be moved
)

// From says where the present value comes from.
type From string

const (
	FromDefault From = "default"
	FromUser    From = "user"
	FromProject From = "project" // this project has its own value, and it wins
)

// Part is a row of options. Only the start of a conversation has several: engine,
// model, effort. The later ones appear once there is something to choose.
type Part struct {
	Title   string // "" when the setting has one part
	Options []Option
}

// Option is one thing to click. Its ID is only for Set and is never shown.
type Option struct {
	ID, Name string
	Chosen   bool
}

// Item is one thing the status line can show, in the order of the line.
type Item struct {
	ID, Name       string
	On             bool
	Earlier, Later bool // whether it can still be moved that way
}

// Values is what counts now, as plain data.
type Values struct {
	Start        Start
	Appearance   string   // "system", "dark" or "light"
	Navigation   string   // "menu" or "icons"
	StatusLine   []string // what is on, in order: "project", "engine", "turn", "context", "limits", "clock"
	OpenWeb      bool     // open the Web window when Marshal starts
	CrashReports string   // "ask", "always" or "never"
	// FileChanges is "free", the engine writes freely inside the project folder,
	// or "ask", every change of a file is asked about before it happens.
	FileChanges string
}

// Start is what a new conversation starts with. "" leaves it to Marshal, or to
// the engine.
type Start struct{ Engine, Model, Effort string }

// Change is one changed setting. Its new value is in Now, which holds all values
// after the change.
type Change struct {
	ID string // "start", "appearance", "navigation", "status-line", "open-web", "crash-reports",
	// "file-changes"
	Now Values
}
