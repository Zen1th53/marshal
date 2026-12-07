//go:build !governed

package bugreport

// editionName is the payload's edition for the default (public) build.
const editionName = "default"

// IssueRepository is where the public build opens prefilled issues.
const issueRepository = "https://github.com/Zen1th53/marshal"

// PublicSharing reports whether this build may offer a public GitHub issue,
// a copy or a private security advisory link. The governed build only
// writes the file for an administrator.
const PublicSharing = true
