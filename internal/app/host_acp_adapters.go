package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Zen1th53/marshal/internal/acpadapter"
	"github.com/Zen1th53/marshal/internal/buildversion"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// AdapterDesk is the host's side of the installer of the ACP adapters. It gives
// adapters to the conversations, looks for newer versions in the background,
// and keeps one card for each adapter that the owner has to know about.
//
// It never waits for the owner: while a card asks something, the conversation
// runs on Marshal's own connection.
type AdapterDesk struct {
	adapters *acpadapter.Manager
	tell     func(string) // says something in the owner's Activity

	ctx    context.Context
	cancel context.CancelFunc
	work   sync.WaitGroup

	mu       sync.Mutex
	stopped  bool
	cards    map[string]*AdapterCard // by provider
	number   uint64
	running  map[string]int    // launches under way
	fetching map[string]bool   // downloads that the owner asked for
	programs map[string]string // the provider's program that Marshal used last
	put      map[string]bool   // cards the owner has closed
	changed  func()
}

// AdapterCardKind says what an AdapterCard is about.
type AdapterCardKind string

const (
	AdapterWorking  AdapterCardKind = "working"  // being installed; nothing to answer
	AdapterDownload AdapterCardKind = "download" // may Marshal download it?
	AdapterRetry    AdapterCardKind = "retry"    // it could not be downloaded, or not started with the owner's setup
	AdapterNeedNode AdapterCardKind = "node"     // no Node.js that the adapter can use
)

// AdapterCard is one adapter that the owner has to know about.
type AdapterCard struct {
	Provider string
	Number   uint64 // another card has another number; progress keeps it
	Kind     AdapterCardKind
	Title    string
	Line     string
	Detail   string // how far the download is, or what a yes does

	why string // names the card once the owner has closed it
}

// AdapterStatus is what Settings shows about an adapter.
type AdapterStatus struct {
	Provider, Name string
	Installed      string // the version in use, or ""
	Previous       string // the version Marshal would go back to
	Next           string // the version the next conversation would use
	Runner         string // "Node.js"
}

// adapterProviders are the providers with an ACP adapter, as Settings lists them.
var adapterProviders = []string{string(acpadapter.Claude), string(acpadapter.Codex)}

var (
	errAdapterBusy = errors.New("Marshal is already installing this adapter")
	errNoAdapter   = errors.New("this provider has no ACP adapter")
	errAdapterCard = errors.New("the card about this adapter has changed")
)

var openDesk atomic.Pointer[AdapterDesk]

// Adapters is the desk of the host in this process, or nil.
func Adapters() *AdapterDesk { return openDesk.Load() }

func newAdapterDesk(ctx context.Context, m *acpadapter.Manager, tell func(string)) *AdapterDesk {
	ctx, cancel := context.WithCancel(ctx)
	return &AdapterDesk{adapters: m, tell: tell, ctx: ctx, cancel: cancel, cards: map[string]*AdapterCard{},
		running: map[string]int{}, fetching: map[string]bool{}, programs: map[string]string{}, put: map[string]bool{}}
}

// openAdapterDesk gives the conversations of this host their adapters until stop
// is called. Without it, or when there is no home folder, they use Marshal's own
// connection.
func openAdapterDesk(ctx context.Context, tell func(string)) (stop func()) {
	m, err := acpadapter.New(buildversion.Version)
	if err != nil {
		return func() {}
	}
	return newAdapterDesk(ctx, m, tell).open()
}

func (d *AdapterDesk) open() (stop func()) {
	// Settings always has a value, so what it shows is what decides.
	chosen := func(provider string) func() (on, set bool) {
		return func() (on, set bool) { return d.Wanted(provider), true }
	}
	restore := SetACPAdapters(SwitchCodexOverACP(SwitchClaudeOverACP(d, chosen("claude")), chosen("codex")))
	openDesk.Store(d)
	for _, provider := range adapterProviders {
		if _, bridged := hostBridges[provider]; bridged && d.Wanted(provider) {
			d.lookForNewer(provider)
		}
	}
	return func() {
		restore()
		openDesk.CompareAndSwap(d, nil)
		d.mu.Lock()
		d.stopped = true
		d.mu.Unlock()
		d.cancel()
		d.work.Wait()
	}
}

// OnChange names what is called when a card changed. It must return at once.
func (d *AdapterDesk) OnChange(changed func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.changed = changed
}

// goOn runs do until the host ends. It reports false when the host is ending.
func (d *AdapterDesk) goOn(do func(context.Context)) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopped {
		return false
	}
	d.work.Go(func() { do(d.ctx) })
	return true
}

// lookForNewer reads the ACP registry in the background when the saved copy is
// old. The owner stops it with the adapter's update setting, or for everything
// that looks for new versions with MARSHAL_NO_UPDATE_CHECK.
func (d *AdapterDesk) lookForNewer(provider string) {
	if !settingscatalog.AdapterFollowsRegistry(provider) || settingscatalog.UpdateChecksOff(os.Getenv) {
		return
	}
	// A failure is said when an adapter is started, see acpadapter.NoticeOffline.
	d.goOn(func(ctx context.Context) { _ = d.adapters.Refresh(ctx, false) })
}

func adapterPolicy(provider string) acpadapter.Policy {
	if settingscatalog.AdapterFollowsRegistry(provider) {
		return acpadapter.FollowRegistry
	}
	return acpadapter.StayOnTested
}

// Wanted implements ACPAdapters.
func (d *AdapterDesk) Wanted(provider string) bool { return settingscatalog.AdapterWanted(provider) }

// Adapter implements ACPAdapters.
func (d *AdapterDesk) Adapter(ctx context.Context, provider string, wish ACPAdapterWish) (*ACPAdapter, error) {
	d.lookForNewer(provider)
	d.mu.Lock()
	d.programs[provider] = wish.CLI
	d.mu.Unlock()
	o := acpadapter.Options{CLI: wish.CLI, NoDownload: wish.NoDownload}
	if wish.After != nil {
		o.After, _ = wish.After.Launch.(*acpadapter.Launch)
	}
	l, err := d.launch(ctx, provider, o, wish.Progress)
	if err != nil {
		var problem *acpadapter.Problem
		if errors.As(err, &problem) {
			return nil, &ACPAdapterProblem{Line: problem.Line()}
		}
		return nil, err
	}
	a := &ACPAdapter{Version: l.Version, Binary: l.Binary, Command: l.Command, Env: l.Env, Close: l.Close, Launch: l, Explain: l.Explain,
		TurnDone: func() { _ = l.TurnDone() }, // the version was already taken into use
	}
	for _, notice := range l.Notices {
		a.Notices = append(a.Notices, notice.Text)
	}
	a.Opened = func() {
		if err := l.Confirm(); err != nil {
			d.say(fmt.Sprintf("Marshal could not note that the %s adapter %s works, so it will be tried again: %s", l.Adapter.Name, l.Version, boundedRedacted(err.Error(), 200)))
		}
	}
	// Without a line the conversation goes to Marshal's own connection.
	a.Failed = func(cause error) string { line, _ := l.Reject(cause); return line }
	a.TurnCrashed = func() string { line, _ := l.TurnCrashed(); return line }
	return a, nil
}

// launch asks the installer and keeps the card of the adapter up to date.
func (d *AdapterDesk) launch(ctx context.Context, provider string, o acpadapter.Options, progress func(string)) (*acpadapter.Launch, error) {
	o.Policy = adapterPolicy(provider)
	o.Progress = func(p acpadapter.Progress) {
		d.working(provider, p)
		if progress != nil {
			progress(p.Title)
		}
	}
	d.mu.Lock()
	d.running[provider]++
	d.mu.Unlock()
	l, err := d.adapters.Launch(ctx, acpadapter.ID(provider), o)
	d.settle(provider, err)
	return l, err
}

func (d *AdapterDesk) working(provider string, p acpadapter.Progress) {
	line := boundedRedacted(p.Line, 200)
	d.change(func() bool {
		c := d.cards[provider]
		switch {
		case c == nil || c.Kind != AdapterWorking || c.Title != p.Title:
			d.show(&AdapterCard{Provider: provider, Kind: AdapterWorking, Title: p.Title, Line: line})
		case line == "" || line == c.Line || line == c.Detail:
			return false
		default:
			next := *c
			next.Detail = line
			d.cards[provider] = &next
		}
		return true
	})
}

// settle ends the card of a launch, or replaces it with one the owner can act on.
func (d *AdapterDesk) settle(provider string, err error) {
	var problem *acpadapter.Problem
	errors.As(err, &problem)
	d.change(func() bool {
		d.running[provider]--
		before := d.cards[provider]
		if problem != nil {
			if next := adapterProblemCard(provider, problem); next != nil && !d.put[next.why] {
				if before != nil && before.why == next.why {
					return false
				}
				d.show(next)
				return true
			}
		}
		if before == nil || before.Kind == AdapterWorking && d.running[provider] > 0 || err != nil && problem == nil && before.Kind != AdapterWorking {
			return false // another launch goes on, or this one was only ended
		}
		delete(d.cards, provider)
		return true
	})
}

// adapterProblemCard is nil when the owner can do nothing with a click. The line
// in the conversation says it then.
func adapterProblemCard(provider string, p *acpadapter.Problem) *AdapterCard {
	c := &AdapterCard{Provider: provider, Line: boundedRedacted(p.Line(), 400)}
	name := p.Adapter.Name
	switch p.Reason {
	case acpadapter.NeedsDownload:
		c.Kind, c.Title = AdapterDownload, "Download the "+name+" adapter?"
		c.Detail = fmt.Sprintf("Marshal installs %s %s into its own folder with your npm, without sudo. New %s conversations then use it.", p.Adapter.Package, p.Version, name)
	case acpadapter.UserSetup:
		c.Kind, c.Title = AdapterRetry, "The "+name+" adapter could not start"
	case acpadapter.Offline, acpadapter.InstallFailed:
		c.Kind, c.Title = AdapterRetry, "The "+name+" adapter was not downloaded"
	case acpadapter.NoNode, acpadapter.NodeTooOld, acpadapter.NodeUnreadable, acpadapter.NoNPM:
		c.Kind, c.Title = AdapterNeedNode, "The "+name+" adapter needs Node.js"
	default:
		return nil
	}
	c.why = provider + ":" + string(p.Reason) + ":" + p.Found + ":" + p.Version + ":" + p.Detail
	return c
}

func (d *AdapterDesk) show(c *AdapterCard) { // with d.mu
	d.number++
	c.Number = d.number
	d.cards[c.Provider] = c
}

func (d *AdapterDesk) change(do func() bool) {
	d.mu.Lock()
	var tell func()
	if do() {
		tell = d.changed
	}
	d.mu.Unlock()
	if tell != nil {
		tell()
	}
}

func (d *AdapterDesk) say(text string) {
	if d.tell != nil && text != "" {
		d.tell(text)
	}
}

// Cards are the open cards. An adapter that the owner turned off has none.
func (d *AdapterDesk) Cards() []AdapterCard {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	var out []AdapterCard
	for _, provider := range adapterProviders {
		if c := d.cards[provider]; c != nil {
			out = append(out, *c)
		}
	}
	d.mu.Unlock()
	return slices.DeleteFunc(out, func(c AdapterCard) bool { return c.Kind != AdapterWorking && !d.Wanted(c.Provider) })
}

// CloseCard puts a card away. The same reason does not bring it back while this
// host runs.
func (d *AdapterDesk) CloseCard(provider string, number uint64) error {
	err := errAdapterCard
	d.change(func() bool {
		c := d.cards[provider]
		if c == nil || c.Number != number || c.Kind == AdapterWorking {
			return false
		}
		err = nil
		d.put[c.why] = true
		delete(d.cards, provider)
		return true
	})
	return err
}

// Fetch downloads the adapter, or a newer version of it, in the background: the
// owner's click on "Download the adapter", "Try again" or "Update now". Only that
// click may lead here. The card shows the progress, and the Activity how it ended.
func (d *AdapterDesk) Fetch(provider string) error {
	a, ok := acpadapter.Lookup(acpadapter.ID(provider))
	if !ok {
		return errNoAdapter
	}
	d.mu.Lock()
	if d.fetching[provider] {
		d.mu.Unlock()
		return errAdapterBusy
	}
	d.fetching[provider] = true
	program := d.programs[provider]
	d.mu.Unlock()
	d.change(func() bool {
		d.show(&AdapterCard{Provider: provider, Kind: AdapterWorking, Title: "Setting up " + a.Name + "…", Line: "Looking for the newest version."})
		return true
	})
	if !d.goOn(func(ctx context.Context) {
		text := d.fetch(ctx, a, program)
		d.mu.Lock()
		delete(d.fetching, provider)
		d.mu.Unlock()
		d.say(text)
	}) {
		return errors.New("this Marshal is ending")
	}
	return nil
}

// CanFetch is what this machine lacks for the adapter, or nil. The card says it
// too, with the way to get it.
func (d *AdapterDesk) CanFetch(ctx context.Context, provider string) error {
	err := d.adapters.Runner(ctx, acpadapter.ID(provider))
	var problem *acpadapter.Problem
	if !errors.As(err, &problem) {
		return nil // Fetch says what else is wrong
	}
	if card := adapterProblemCard(provider, problem); card != nil {
		d.change(func() bool {
			if before := d.cards[provider]; before != nil && (before.why == card.why || before.Kind == AdapterWorking) {
				return false
			}
			d.show(card)
			return true
		})
	}
	return problem
}

func (d *AdapterDesk) fetch(ctx context.Context, a acpadapter.Adapter, program string) string {
	provider := string(a.ID)
	if adapterPolicy(provider) == acpadapter.FollowRegistry {
		_ = d.adapters.Refresh(ctx, true) // a failure comes back as a notice
	}
	before, _ := d.adapters.Status(a.ID, adapterPolicy(provider))
	l, err := d.launch(ctx, provider, acpadapter.Options{CLI: program, Retry: true}, nil)
	var problem *acpadapter.Problem
	switch {
	case errors.As(err, &problem):
		return problem.Line()
	case err != nil:
		return "" // the host is ending
	}
	defer l.Close()
	if len(l.Notices) > 0 {
		var lines []string
		for _, notice := range l.Notices {
			lines = append(lines, notice.Text)
		}
		return strings.Join(lines, " ")
	}
	if l.Version == before.Installed {
		return fmt.Sprintf("The %s adapter %s is up to date.", a.Name, l.Version)
	}
	text := fmt.Sprintf("The %s adapter %s is installed.", a.Name, l.Version)
	if !d.Wanted(provider) {
		return text + " It is turned off in Settings."
	}
	return text + " Your next " + a.Name + " conversation uses it."
}

// Remove deletes the installed versions of an adapter.
func (d *AdapterDesk) Remove(ctx context.Context, provider string) (string, error) {
	a, ok := acpadapter.Lookup(acpadapter.ID(provider))
	if !ok {
		return "", errNoAdapter
	}
	d.mu.Lock()
	busy := d.fetching[provider] || d.running[provider] > 0
	d.mu.Unlock()
	if busy {
		return "", errAdapterBusy
	}
	if err := d.adapters.Remove(ctx, a.ID); err != nil {
		return "", err
	}
	text := "The " + a.Name + " adapter is removed; a version that an open conversation uses is deleted later."
	if d.Wanted(provider) {
		text += " The next " + a.Name + " conversation sets it up again, unless you turn the adapter off."
	}
	return text, nil
}

// AdapterStatuses reads the installed adapters from the disk. It needs no host.
func AdapterStatuses() []AdapterStatus {
	d := Adapters()
	var m *acpadapter.Manager
	if d != nil {
		m = d.adapters
	} else {
		var err error
		if m, err = acpadapter.New(buildversion.Version); err != nil {
			return nil
		}
	}
	var out []AdapterStatus
	for _, provider := range adapterProviders {
		s, err := m.Status(acpadapter.ID(provider), adapterPolicy(provider))
		if err != nil {
			continue
		}
		status := AdapterStatus{Provider: provider, Name: s.Adapter.Name, Installed: s.Installed, Previous: s.Previous, Next: s.Available}
		if s.Installed != "" && s.Runner == "node" {
			status.Runner = "Node.js"
		}
		out = append(out, status)
	}
	return out
}
