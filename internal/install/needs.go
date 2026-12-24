package install

import "context"

// Needs is what this branch gets from outside.
type Needs struct {
	// Folder is the absolute path of a folder of the user, not of a project. The
	// traces of crashes and the reports that are not sent are kept in it.
	Folder string
	// ReportAddress is the server for reports, without a path. Empty means that
	// nothing is sent and reports are only written to Folder.
	ReportAddress string
	// Releases says where releases are asked for. The zero value is the public
	// repository of Marshal.
	Releases Releases
	// Program returns the program file that an update replaces. Nil means the
	// running program.
	Program func() (string, error)
	// LookForUpdates says whether NewVersion may ask for a newer version. Nil means
	// yes. LookForUpdate, which is a click of the user, does not ask it.
	LookForUpdates func() bool
	// Engines returns the engines and whether each can be used now.
	Engines func(ctx context.Context) []Engine
	// LastLines returns the last lines of the journal, the newest at the end.
	LastLines func() []string
	// CrashChoice returns what KeepCrashChoice was last given, or "".
	CrashChoice func() (string, error)
	// KeepCrashChoice keeps the user's choice about crash reports for good. It
	// belongs to the user, not to a project.
	KeepCrashChoice func(choice string) error
}

// Releases holds the two addresses of a repository with releases.
type Releases struct {
	API   string // at the GitHub API
	Pages string // on the website, from where the files are downloaded
}

// Engine is what this branch has to know of an engine.
type Engine struct {
	Name   string // as the user knows it: "Claude Code", "Codex", "Antigravity"
	Usable bool
	// Found says that its program is on this computer. An engine that is found and
	// not usable is one the user has to sign in to; without it the user is told to
	// get the engine.
	Found bool
}
