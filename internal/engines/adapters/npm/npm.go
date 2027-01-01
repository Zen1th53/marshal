package npm

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
)

const installLimit = 10 * time.Minute

// Run starts a program without input in a folder and hands on what it prints,
// errors too, line by line until it has ended.
type Run func(ctx context.Context, program string, args []string, folder string, env []string, line func(string)) error

// Order says what to download.
type Order struct {
	NPM     string // the program
	Package string
	Version string
	Folder  string // where it goes; npm is started there, never in a project
	Env     []string
	Program bool // install the vendor program including its native dependency
}

// Failure says why a download failed, as the end of a sentence.
type Failure struct{ Why string }

func (f *Failure) Error() string { return f.Why }

// Install downloads one version. The error is a *Failure or the end of ctx.
func Install(ctx context.Context, run Run, o Order) error {
	// Only the explicit engine install should bring in native programs.
	// They can be hundreds of megabytes on a slow connection.
	limit, optional := installLimit, "--omit=optional"
	if o.Program {
		limit, optional = time.Hour, "--include=optional"
	}
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	args := []string{"install", "--prefix", o.Folder,
		"--save-exact", optional, "--ignore-scripts", "--no-audit", "--no-fund", "--no-update-notifier", "--loglevel=error",
		// Left alone, npm waits 70 seconds between its tries.
		"--fetch-retries=2", "--fetch-retry-mintimeout=1000", "--fetch-retry-maxtimeout=2000",
		o.Package + "@" + o.Version}
	if o.Program {
		// Ignore personal and global scope overrides. npm checks registry
		// integrity for the package and its native dependency.
		args = append(args, "--registry=https://registry.npmjs.org/",
			"--userconfig="+o.Folder+"/user.npmrc", "--globalconfig="+o.Folder+"/global.npmrc",
			"--prefer-offline", "--maxsockets=4")
	}
	var said output
	err := run(limited, o.NPM, args, o.Folder, o.Env, said.add)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case limited.Err() != nil:
		return &Failure{"npm did not finish in time"}
	case err != nil:
		return &Failure{said.why()}
	}
	return nil
}

// failures are the failures of npm in plain words. The first one whose code is
// in the output counts.
var failures = []struct {
	why   string
	codes []string
}{
	{"the download was damaged", []string{"EINTEGRITY", "Z_DATA_ERROR", "Z_BUF_ERROR", "TAR_BAD_ARCHIVE", "incorrect data check"}},
	{"the disk is full", []string{"ENOSPC"}},
	{"npm does not have this version", []string{"ETARGET", "E404"}},
	{"npm may not write to its folders", []string{"EACCES", "EPERM", "EROFS"}},
	{"the npm registry refused the download", []string{"E401", "E403", "ENEEDAUTH"}},
	{"the npm registry's certificate was not accepted", []string{"SELF_SIGNED_CERT", "UNABLE_TO_VERIFY", "UNABLE_TO_GET_ISSUER", "CERT_HAS_EXPIRED"}},
	{"there is no network", []string{"ENOTFOUND", "EAI_AGAIN", "ECONNREFUSED", "ECONNRESET", "ENETUNREACH", "EHOSTUNREACH", "ENETDOWN", "ETIMEDOUT", "ERR_SOCKET_TIMEOUT"}},
}

// output finds out why npm failed.
type output struct {
	known string
	code  string // npm's own name for a failure that is not in the list
}

var npmCode = regexp.MustCompile(`^npm (?:error|ERR!) code ([A-Z][A-Z0-9_]{1,30})$`)

func (o *output) add(line string) {
	if !strings.HasPrefix(line, "npm error") && !strings.HasPrefix(line, "npm ERR!") {
		return
	}
	for _, failure := range failures {
		if o.known == "" && slices.ContainsFunc(failure.codes, func(code string) bool { return strings.Contains(line, code) }) {
			o.known = failure.why
		}
	}
	if code := npmCode.FindStringSubmatch(strings.TrimSpace(line)); code != nil && o.code == "" {
		o.code = code[1]
	}
}

func (o *output) why() string {
	switch {
	case o.known != "":
		return o.known
	case o.code != "":
		return "npm failed with " + o.code
	}
	return "npm failed"
}
