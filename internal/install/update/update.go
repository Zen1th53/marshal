package update

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Zen1th53/marshal/internal/install/update/fetch"
	"github.com/Zen1th53/marshal/internal/install/update/find"
	"github.com/Zen1th53/marshal/internal/install/update/quiet"
	"github.com/Zen1th53/marshal/internal/install/update/replace"
)

// Updater looks for a newer release and puts it in place.
type Updater struct {
	Current string // the version that is running
	API     string // the repository at the GitHub API
	Pages   string // the repository on the website
	program replace.Target
	Wanted  func() bool // whether Quiet may ask

	quiet  quiet.Looker
	busy   sync.Mutex // held while an update is put in place
	mu     sync.Mutex
	placed string // the version already put in place, which runs after a restart
}

// Capture the program once, even if another project opens after an update.
var launched = replace.Capture(os.Executable())

// isMarshal says whether a file is a program built from this repository.
var isMarshal = func(path string) bool {
	info, err := buildinfo.ReadFile(path)
	return err == nil && info.Path == "github.com/Zen1th53/marshal/cmd/marshal"
}

func New(current, api, pages string, wanted func() bool) *Updater {
	return &Updater{Current: current, API: api, Pages: pages, Wanted: wanted, program: launched}
}

// Found is the answer to "is there something newer".
type Found struct {
	Newer    bool
	Version  string
	Page     string
	Sentence string
	Failed   bool
}

// Event is one line of an update. The last one has Done or Failed.
type Event struct {
	Line   string
	Done   bool
	Failed bool
}

func offline() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("MARSHAL_CLOUD_ENDPOINT"))) {
	case "off", "none", "disabled", "0", "false":
		return true
	}
	return false
}

const disabled = "Marshal cannot check for or download updates while network access is switched off."

// Look asks for the newest release. It changes nothing.
func (u *Updater) Look(ctx context.Context) Found {
	if !find.IsRelease(u.Current) {
		return Found{Sentence: "This Marshal was not built as a release, so it does not update itself."}
	}
	if offline() {
		return Found{Failed: true, Sentence: disabled}
	}
	version, page, err := find.Newest(ctx, u.API, u.Pages)
	if err != nil {
		return Found{Failed: true, Sentence: "Marshal could not find out whether there is a newer version."}
	}
	return u.compare(version, page)
}

// compare says what the newest release means for this program.
func (u *Updater) compare(version, page string) Found {
	u.mu.Lock()
	placed := u.placed
	u.mu.Unlock()
	have := u.Current
	if placed != "" {
		have = placed
	}
	found := Found{Version: version, Page: page}
	switch {
	case find.Newer(have, version):
		found.Newer = true
		found.Sentence = fmt.Sprintf("Marshal %s is there; you have %s.", version, have)
	case placed != "":
		found.Sentence = restart(placed)
	default:
		found.Sentence = "You have the newest Marshal."
	}
	return found
}

// Install puts a version found by Look in place. The channel is closed after
// exactly one event with Done or Failed. Cancelling ctx stops the update for as
// long as the program has not been replaced.
func (u *Updater) Install(ctx context.Context, version string) <-chan Event {
	// There are fewer lines than places, so sending never waits for a reader.
	events := make(chan Event, 16)
	go func() {
		defer close(events)
		if err := u.install(ctx, version, func(line string) { events <- Event{Line: line} }); err != nil {
			line := err.Error()
			if ctx.Err() != nil {
				line = "The update was stopped, and nothing was changed."
			}
			events <- Event{Line: line, Failed: true}
			return
		}
		events <- Event{Line: restart(version), Done: true}
	}()
	return events
}

func (u *Updater) install(ctx context.Context, version string, line func(string)) error {
	if !u.busy.TryLock() {
		return errors.New("An update is already running.")
	}
	defer u.busy.Unlock()
	u.mu.Lock()
	placed := u.placed
	u.mu.Unlock()
	if placed != "" && placed == version {
		if !u.program.Unchanged() {
			return replace.Changed
		}
		return nil
	}
	if !find.Newer(u.Current, version) || placed != "" && !find.Newer(placed, version) {
		return errors.New("This version is not newer than the one you have, so nothing was changed.")
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		return errors.New("There is no Marshal release for this computer.")
	}
	if offline() {
		return errors.New(disabled)
	}
	place, err := u.program.Prepare()
	if err != nil {
		return err
	}
	defer place.Discard()
	content, err := fetch.Program(ctx, u.Pages, version, runtime.GOOS, runtime.GOARCH, line)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	kept, err := place.Put(ctx, content, time.Now())
	if err != nil {
		return err
	}
	u.mu.Lock()
	u.placed = version
	u.mu.Unlock()
	told := "The version you had is kept as " + kept + "."
	// After an earlier update without a restart, the version that still runs is
	// one of the older ones, so they stay until an update after the next start.
	if placed == "" && place.DropOlder(kept, isMarshal) {
		told += " Versions kept by earlier updates were removed."
	}
	line(told)
	return nil
}

func restart(version string) string {
	return "Marshal " + version + " is in place and runs after a restart."
}
