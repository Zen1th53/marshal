package npm

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	installLimit = 10 * time.Minute
	sayEvery     = 5 * time.Second
)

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
	Say     func(line string) // told that the download goes on; can be nil
}

// Failure says why a download failed, as the end of a sentence.
type Failure struct{ Why string }

func (f *Failure) Error() string { return f.Why }

// Install downloads one version. The error is a *Failure or the end of ctx.
func Install(ctx context.Context, run Run, o Order) error {
	limited, cancel := context.WithTimeout(ctx, installLimit)
	defer cancel()
	// The user's own program does the work of the engine, so the second copy that
	// the package offers as an option is left out.
	args := []string{"install", "--prefix", o.Folder,
		"--save-exact", "--omit=optional", "--ignore-scripts", "--no-audit", "--no-fund", "--no-update-notifier", "--loglevel=error",
		// Left alone, npm waits 70 seconds between its tries.
		"--fetch-retries=2", "--fetch-retry-mintimeout=1000", "--fetch-retry-maxtimeout=2000",
		o.Package + "@" + o.Version}
	var said output
	quiet := sayOn(o.Say)
	err := run(limited, o.NPM, args, o.Folder, o.Env, said.add)
	quiet()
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

// sayOn shows, while npm works, that something still happens. What npm prints is
// not for a screen: adverts, checksums, places of log files.
func sayOn(say func(string)) (stop func()) {
	if say == nil {
		return func() {}
	}
	started, done := time.Now(), make(chan struct{})
	var ticking sync.WaitGroup
	ticking.Go(func() {
		ticker := time.NewTicker(sayEvery)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				say(fmt.Sprintf("Downloading, %d seconds so far", int(time.Since(started).Seconds())))
			}
		}
	})
	return func() { close(done); ticking.Wait() }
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
