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
	// Modes names the permission modes of one engine, in the engine's order and in
	// its own words. It is asked about every engine each time the list is made, so
	// it should answer at once, with an error when it does not know yet.
	Modes func(ctx context.Context, engineID string) ([]Mode, error)
}

// Mode is one of an engine's own permission modes.
type Mode struct {
	ID, Name, About string // About is the engine's one-line description
	Start           bool   // the engine starts in this mode when nobody chooses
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

// Part is a row of options. The start of a conversation has a row for engine,
// model and effort; the later ones appear once there is something to choose. The
// permissions have a row for each engine.
type Part struct {
	Title   string // "" when the setting has one part
	Options []Option
	About   map[string]string // what an option does, by its id, to show under its name; may be nil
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
	// Permissions is the mode a new conversation starts with, by the id of the
	// engine. An engine that is not here starts in its own start mode.
	Permissions map[string]string
	// FileChanges is replaced by Permissions and is no longer on the page. It stays
	// until the root has stopped reading it.
	FileChanges string
}

// Start is what a new conversation starts with. "" leaves it to Marshal, or to
// the engine.
type Start struct{ Engine, Model, Effort string }

// Change is one changed setting. Its new value is in Now, which holds all values
// after the change.
type Change struct {
	// ID is "start", "permissions", "appearance", "navigation", "status-line",
	// "open-web" or "crash-reports"; also "file-changes" until the root has stopped
	// reading FileChanges.
	ID  string
	Now Values
}
