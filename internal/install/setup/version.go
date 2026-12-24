package setup

// These three are set when a release is built, with -ldflags "-X <path>=<value>"
// and the path github.com/Zen1th53/marshal/internal/install/setup.version (and
// .commit, .date).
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
