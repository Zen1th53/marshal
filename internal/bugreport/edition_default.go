//go:build governed

package bugreport

// editionName is the payload's edition for the governed build.
const editionName = "governed"

// issueRepository is empty: the governed build compiles in no public issue
// link and only writes the report file for an administrator.
const issueRepository = ""

// PublicSharing reports whether this build may offer a public GitHub issue,
// a copy or a private security advisory link. The governed build only
// writes the file for an administrator.
const PublicSharing = false
