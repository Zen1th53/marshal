package setup

import "time"

// These three are set when Marshal is built, with -ldflags "-X <path>=<value>"
// and the path github.com/Zen1th53/marshal/internal/install/setup.version (and
// .commit, .date). The date is in RFC 3339. A build that is no release leaves the
// version out, since reports and updates go by "dev".
var (
	version = "dev"
	commit  string
	date    string
)

// Version returns the version, commit and date of this build. The version is
// "dev" and the others are empty when the build did not set them.
func Version() (number, commitID, builtOn string) {
	if version == "" {
		return "dev", commit, date
	}
	return version, commit, date
}

// Line puts version, commit and date into one line for the user, and leaves out
// what is not known.
func Line(number, commitID, builtOn string) string {
	line := number
	if commitID != "" {
		line += ", commit " + commitID[:min(len(commitID), 9)]
	}
	if at, err := time.Parse(time.RFC3339, builtOn); err == nil {
		builtOn = at.UTC().Format("2 January 2006, 15:04 UTC")
	}
	if builtOn != "" {
		line += ", built " + builtOn
	}
	return line
}
