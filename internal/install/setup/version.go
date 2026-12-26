package setup

import (
	"strings"
	"time"
	"unicode"
)

func single(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
}

// These three are set when Marshal is built, with -ldflags "-X <path>=<value>"
// and the path github.com/Zen1th53/marshal/internal/install/setup.version (and
// .commit, .date). The date is in RFC 3339. A build that is no release
// leaves the version out or gives it a suffix, as in v1.2.3-trial: then it does
// not update itself.
var (
	version = "dev"
	commit  string
	date    string
)

// Version returns the version, commit and date of this build. The version is
// "dev" and the others are empty when the build did not set them.
func Version() (number, commitID, builtOn string) {
	number = version
	if number == "" || single(number) != number {
		number = "dev"
	}
	return number, single(commit), single(date)
}

// Line puts version, commit and date into one line for the user, and leaves out
// what is not known.
func Line(number, commitID, builtOn string) string {
	line := single(number)
	commitID = single(commitID)
	builtOn = single(builtOn)
	if commitID != "" {
		runes := []rune(commitID)
		line += ", commit " + string(runes[:min(len(runes), 9)])
	}
	if at, err := time.Parse(time.RFC3339, builtOn); err == nil {
		builtOn = at.UTC().Format("2 January 2006, 15:04 UTC")
	}
	if builtOn != "" {
		line += ", built " + builtOn
	}
	return line
}
