package install

import "context"

// Needs is what this branch gets from outside.
type Needs struct {
	// Folder is the absolute path of a folder of the user, not of a project. The
	// traces of crashes and the reports that are not sent are kept in it.
	Folder string
	// CountAddress is the build's server origin for anonymous counts. Empty disables them.
	CountAddress string
	// CountEnabled reads the Settings switch. A missing reader disables sending.
	CountEnabled func() bool
	// ReportAddress is the server for reports, without a path. Empty means that
	// nothing is sent and reports are only written to Folder.
	ReportAddress string
	// LookForUpdates says whether NewVersion may ask for a newer version.
	// LookForUpdate, which is a click of the user, does not ask it.
	LookForUpdates func() bool
	// Engines returns the engines and whether each can be used now.
	Engines func(ctx context.Context) []Engine
	// LookAtEngine looks at one engine anew, by its ID: whether it is signed in, and
	// as whom. To be signed out is an answer. The text of an error is shown, so it is
	// one plain sentence. It may take seconds.
	LookAtEngine func(ctx context.Context, id string) (Engine, error)
	// GitIdentity returns the name and the email that Git puts on the user's
	// commits in the project; what Git does not know is empty.
	GitIdentity func(ctx context.Context) (name, email string)
	// LastLines returns the last lines of the journal, the newest at the end.
	LastLines func() []string
	// CrashChoice returns what KeepCrashChoice was last given, or "".
	CrashChoice func() (string, error)
	// KeepCrashChoice keeps the user's choice about crash reports for good. It
	// belongs to the user, not to a project.
	KeepCrashChoice func(choice string) error
}

// Engine is what this branch has to know of an engine.
type Engine struct {
	Name   string // as the user knows it: "Claude Code", "Codex", "Antigravity"
	Usable bool
	// Found says that its program is on this computer. An engine that is found and
	// not usable is one the user has to sign in to; without it the user is told to
	// get the engine.
	Found bool

	// The rest is only for EngineStates and Inventory, and may be left empty.

	ID       string // for LookAtEngine; not for the screen
	SignedIn bool   // it is known to be signed in; false when that is not known
	Account  string // who is signed in, half hidden
	Plan     string // which plan the account has
	Adapter  string // the version of what connects it with Marshal, or "built-in"
}
