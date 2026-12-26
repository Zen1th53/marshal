package settings

import (
	"context"
	"time"
)

// Needs is what this branch gets from outside. A missing function is no error:
// without a store the defaults count and nothing can be changed.
type Needs struct {
	User    Store // the user's own settings, the same in every project
	Project Store // this project's settings; empty when no project is open

	// Engines names the engines that can be used here. It should answer at once.
	Engines func(ctx context.Context) ([]Named, error)
	// Known names every engine that this Marshal can work with, also those that are
	// not installed. What was chosen for them in an earlier Marshal is then taken over
	// too. Without it only Engines are known.
	Known func() []Named
	// Models names the models of one engine. It is asked only about an engine
	// that was chosen.
	Models func(ctx context.Context, engineID string) ([]Model, error)
	// Modes names the permission modes of one engine, in the engine's order and in
	// its own words. It is asked about every engine each time the list is made, so
	// it should answer at once, with an error when it does not know yet.
	Modes func(ctx context.Context, engineID string) ([]Mode, error)

	// Obeyed names the optional settings whose values somebody obeys: "memory",
	// "claude-services", "workers", "workers-at-once", "workers-of-engine",
	// "worker-minutes", "worker-silence", "test-command", "movement", "notices",
	// "engines", "accounts" and "updates". Those that are not here are not on the
	// page, so that no click is without effect.
	Obeyed []string
	// LineItems names the optional items of the status line that a window can fill:
	// "branch", "workers", "resets", "tokens" and "speed". The others are not
	// offered.
	LineItems []string
	// Accounts names the accounts of all engines, for "accounts".
	Accounts func(ctx context.Context) ([]Account, error)
	// TestCommands names the test commands found in the project, the likeliest
	// first, for "test-command".
	TestCommands func(ctx context.Context) ([]string, error)
	// Remembered names, by their titles, the things that a new conversation is told
	// from the memory. It is shown beside "memory".
	Remembered func(ctx context.Context) ([]string, error)
	// Degrees says whether this computer tells its temperature in degrees, as far as
	// that is known now; it must answer at once. Only then the temperature and the time
	// of "heat" can be chosen. Without it "heat" is not on the page.
	Degrees func() bool
}

// Account is one account of an engine.
type Account struct {
	Engine, ID, Name string
	About            string // one line, for example the plan; may be empty
	Usual            bool   // it counts when nobody chooses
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
	OwnText    bool   // the user may also give a text of their own, with SetTestCommand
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
	StatusLine   []string // what is on, in order: "project", "engine", "turn", "context", "limits", "clock" and Needs.LineItems
	OpenWeb      bool     // open the Web window when Marshal starts
	CrashReports string   // "ask", "always" or "never"
	// Permissions is the mode that new conversations, workers, plans, reviews and
	// the drawing of the map start with, by the id of the engine. An engine that is not
	// here starts in its own start mode. Work that is ordered in a conversation with the
	// same engine starts in the mode of that conversation instead.
	Permissions map[string]string
	// PermissionsUnknown says that a mode may have been chosen, but the choice could
	// not be read; Permissions is then empty. Do not start a conversation without
	// asking for its mode. It stays false when only other settings are unreadable.
	PermissionsUnknown bool
	// Unread names each setting whose choice could not be read; nil when there is
	// none. What counts in its place is in the other fields.
	Unread []Unread

	// The rest are the optional settings. They have their values also when they are
	// not in Needs.Obeyed.

	Memory         bool // tell a new conversation what the project remembers
	ClaudeServices bool // open a conversation with the services of the Claude account
	Movement       bool // signs may move in the terminal window
	Notices        bool // call the user who looks elsewhere
	Updates        bool // look for a newer Marshal without a click
	// EnginesOff are the engines that may be neither offered nor used. Start and
	// Workers never name one of them.
	EnginesOff []string
	// Accounts is the chosen account, by the id of the engine. An engine that is
	// not here uses its usual one.
	Accounts map[string]string
	Workers  Workers
	Heat     Heat
}

// Heat is what was chosen about the warnings of a hot computer. Every zero is the usual
// value.
type Heat struct {
	Off   bool          // no warnings of heat
	From  float64       // °C at which the warning comes
	Until float64       // °C below which it goes
	Over  time.Duration // the time over which the temperature is averaged
}

// Unread is a setting whose choice could not be read.
type Unread struct {
	ID       string // as in Change; not for the screen
	Sentence string // for the user: what could not be read, and what counts instead
}

// Workers is what counts for workers.
type Workers struct {
	// Engine is the engine for workers when an order names none; "" is the
	// conversation's.
	Engine string
	// Of is the model and effort chosen for an engine, by its id.
	Of map[string]Start
	// AtOnce is how many run at the same time, OfEngine the same for one engine by
	// its id. An engine that is not there has no limit of its own.
	AtOnce   Limit
	OfEngine map[string]int
	// Minutes is how long one may work, Silent after how many silent minutes the
	// user is told.
	Minutes, Silent Limit
	TestCommand     string // "" when nobody chose one
}

// For is what a worker uses when the order names this engine, or none with "".
// What stays empty is left to the conversation, or to the engine.
func (w Workers) For(engineID string) Start {
	if engineID == "" {
		engineID = w.Engine
	}
	s := w.Of[engineID]
	s.Engine = engineID
	return s
}

// Limit is a number the user chose. When Chosen is false the usual one counts;
// when it is true, a Most of 0 means no limit.
type Limit struct {
	Chosen bool
	Most   int
}

// Past is one change of a setting.
type Past struct {
	At       time.Time
	Title    string
	Was, Is  string // in words
	By       string // where it was changed, in the words given to As; may be empty
	OnlyHere bool   // the value of this project, not the user's for all
}

// Earlier is what the user had chosen in an earlier Marshal; "" is nothing. The
// words are those of Values, for OpenWeb "on" and "off".
type Earlier struct {
	CrashReports, OpenWeb, Appearance string // for all projects
	Start                             Start  // for this project
	// More is nil when it was not read; it is then looked at the next time it is given.
	More *EarlierMore
	// Heat is for all projects; a usual value is as none. Give it once it is known what
	// Needs.Degrees says, and nil until then: it is then looked at the next time.
	Heat *Heat
}

// EarlierMore is the rest of what an earlier Marshal kept. Give only what the user
// chose there, never a default of then. Engines have the ids of Needs.Engines.
type EarlierMore struct {
	// For all projects.

	Updates, Movement string            // "on" or "off"
	Accounts          map[string]string // the id of the account, by engine
	// GoneOfUser names choices that have no counterpart here, in plain words for the
	// middle of a sentence, such as "the look for high contrast".
	GoneOfUser []string

	// For this project.

	Memory, Notices string // "on" or "off"
	// WorkersAtOnce, WorkersOfEngine and WorkerMinutes are 0 when nothing was chosen.
	// What is not among the options here becomes the nearest one, with never more
	// workers and never less time.
	WorkersAtOnce   int
	WorkersOfEngine map[string]int
	WorkerMinutes   int
	// WorkerSilence is after how many silent minutes the user is told; a chosen 0 is
	// never. It becomes the nearest option, never a later one.
	WorkerSilence Limit
	Workers       map[string]Start // the model and effort for workers, by engine
	// WorkersOff are the engines that were off for workers. Here an engine is off for
	// conversations too, so the one in Leads or Start stays on.
	WorkersOff  []string
	Leads       string   // the engine that the Marshal itself ran on
	TestCommand bool     // the beginning of a test command was kept; it is not taken over
	Gone        []string // as GoneOfUser, of the choices of this project
	// Unread says that some choices of this project could not be read. What is here is
	// taken, and the project is looked at again the next time.
	Unread bool
}

// Start is what a new conversation starts with. "" leaves it to Marshal, or to
// the engine.
type Start struct{ Engine, Model, Effort string }

// Change is one changed setting. Its new value is in Now, which holds all values
// after the change.
type Change struct {
	// ID is "start", "permissions", "appearance", "navigation", "status-line",
	// "open-web", "crash-reports", "heat" or one of Needs.Obeyed.
	ID  string
	Now Values
}
