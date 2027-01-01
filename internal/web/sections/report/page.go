package report

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

// Needs is what the first use, the update and the reports need from outside.
// Each may be nil: then that part is not offered.
type Needs struct {
	// Uninstall coordinates shutdown and removes Marshal and its local reports.
	Uninstall func() error

	Version func() string
	// FirstUse says what is there and what is missing on this computer.
	FirstUse func(ctx context.Context) []Check

	// Folders lists the folders that were opened before, the newest first. FoldersIn
	// lists what is in one, and "" is where the user's folders are; it gives folders
	// only, without hidden ones. OpenFolder opens another project. then is what the user has to
	// do now, "" when nothing. It is not called while a reply or a job of this window
	// runs. A folder can be chosen when OpenFolder and one of the lists are there.
	Folders    func() ([]Folder, error)
	FoldersIn  func(folder string) (Inside, error)
	OpenFolder func(ctx context.Context, folder string) (then string, err error)
	// Moved tells the folder that is gone and that this project was perhaps in before, and
	// whether the user is still to be asked about it. It is asked at the start, and every few
	// seconds while the question is open, so that one that another window has settled goes.
	// AnswerMoved passes on the click. After a yes Marshal starts anew with what the project
	// had there; it is not called while a reply or a job of this window runs. After an error
	// the question stays. Both are needed. Nil: nothing is asked.
	Moved       func() (folder string, ask bool)
	AnswerMoved func(yes bool) error
	// SaveIdentity gives Git the user's name and email for this project.
	SaveIdentity func(ctx context.Context, name, email string) error

	LookForUpdate func(ctx context.Context) Update
	// NewVersion is a quiet look for a newer version, asked every minute, so it has to keep
	// what it was told by the network. When it names none, an offer of it goes again: the
	// user has settled it in another window. Nil: only a press looks.
	NewVersion func(ctx context.Context) Update
	// InstallUpdate ends with one line that is Done or Failed.
	InstallUpdate func(ctx context.Context, version string) <-chan UpdateLine

	// Inventory lists the system and the programs that Marshal uses, with their
	// versions. It is asked for a press and may take seconds.
	Inventory func(ctx context.Context) []InventoryLine

	// PrepareReportWith shows what would be sent. Only SendReport sends it. contact is how
	// the user can be reached, and may be empty.
	PrepareReportWith func(words, contact string) (Prepared, error)
	// KeepReport writes a prepared report to a file on this computer and sends
	// nothing. ReportFile gives it as a file for a download.
	KeepReport func(id string) Outcome
	ReportFile func(id string) (name string, content []byte, err error)
	SendReport func(ctx context.Context, id string) Outcome
	// Sent are the reports that were sent or kept, the newest first, and what became of
	// them. It is asked every few seconds, so that a report of the terminal is seen, and
	// has to be quick. Nil: they are not listed.
	Sent func(ctx context.Context) ([]Sent, error)

	// Crashed asks about an earlier crash, or says what became of its report, or
	// neither. It may take seconds. It is asked again after an answer and, while a question
	// is open, every minute and with each sign of Changed: one that another window has
	// settled goes.
	Crashed     func(ctx context.Context) (*CrashQuestion, *Outcome)
	AnswerCrash func(ctx context.Context, question, choice string) Outcome
	// Changed tells when a question about a crash may have been settled, in whatever
	// window. Nil: that is seen within a minute.
	Changed func(ctx context.Context) <-chan struct{}
}

// Check is one thing Marshal needs.
type Check struct {
	Name     string `json:"name"`
	Ready    bool   `json:"ready"`
	Sentence string `json:"sentence"` // what is missing
	Button   Button `json:"button"`   // helps when it is not ready
	// CanWait: Marshal works without it, so it does not stand before the first
	// message.
	CanWait bool `json:"canWait"`
}

// The steps that this page knows. A Button with one of them opens a list of folders,
// or two fields for the user's name and email.
const (
	StepFolder   = "choose-folder"
	StepIdentity = "git-identity"
)

// Folder is a folder of this computer.
type Folder struct {
	Path   string    `json:"path"`
	Name   string    `json:"name"`
	Opened time.Time `json:"opened"` // the last time; zero is not known
}

// Inside is what a folder has in it.
type Inside struct {
	Folder  Folder   `json:"folder"`
	Up      string   `json:"up"` // the path of the folder around it, or ""
	Folders []Folder `json:"folders"`
}

// InventoryLine is one program, or the system, as it was found.
type InventoryLine struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	From    string `json:"from"`    // where the value was read; may be empty
	Problem string `json:"problem"` // one sentence when Marshal needs it otherwise
	Button  Button `json:"button"`  // helps against the problem
}

// Button is the one press that helps. Web opens an address, Step is something
// that Marshal does itself; one of them is set. Without a Label there is none.
type Button struct {
	Label string `json:"label"`
	Web   string `json:"web"`
	Step  string `json:"step"`
}

// Update says whether there is a newer Marshal.
type Update struct {
	Newer    bool   `json:"newer"`
	Version  string `json:"version"`
	Page     string `json:"page"` // the page of the release
	Sentence string `json:"sentence"`
	Failed   bool   `json:"failed"` // it could not be found out
}

// UpdateLine is one line of an update that is being put in place.
type UpdateLine struct {
	Line   string `json:"line"`
	Done   bool   `json:"done"`
	Failed bool   `json:"failed"`
}

// Prepared is a report as it would be sent.
type Prepared struct {
	ID     string  `json:"id"`
	Fields []Field `json:"fields"`
	Button string  `json:"button"` // the words on the button that sends it
	// Issue is a page on which the problem can be told in public. It has none of
	// the user's words in it. "" when there is none.
	Issue string `json:"issue"`
}

// Field is one line of a report.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Sent is a report that was sent, or that is only kept on this computer.
type Sent struct {
	At    time.Time `json:"at"`
	Sent  bool      `json:"sent"`  // it arrived; false says that it was only kept
	About string    `json:"about"` // its first words
	State string    `json:"state"` // a plain sentence, such as "Fixed in 1.2"
	Page  string    `json:"page"`  // where it can be followed, or ""
	File  string    `json:"-"`     // where it was written on this computer, or ""
}

// CrashQuestion asks whether the report of a crash may be sent.
type CrashQuestion struct {
	ID       string   `json:"id"`
	Sentence string   `json:"sentence"`
	Fields   []Field  `json:"fields"`
	Choices  []Choice `json:"choices"`
}

// Choice is one answer.
type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Outcome is what became of a report.
type Outcome struct {
	Sentence string `json:"sentence"`
	Sent     bool   `json:"sent"`
	File     string `json:"file"` // where it was written, or ""
}

// Page keeps what is known of all this.
type Page struct {
	needs   Needs
	ctx     context.Context
	changed func()
	running sync.WaitGroup

	asking                sync.Mutex // one question about crashes at a time, and none beside an answer
	asksMoved             sync.Mutex // one question about the moved folder at a time, and none beside an answer
	reading               sync.Mutex // one reading of the reports at a time, so that the last one counts
	mu                    sync.Mutex
	version               string
	checks                []Check
	checked, checking     bool
	update                *Update
	quiet                 bool // update is an offer that nobody asked for here
	looking               bool
	checkAgain, lookAgain bool
	installing            bool
	removing, removed     bool
	line                  *UpdateLine
	question              *CrashQuestion
	outcome               *Outcome // of a crash report
	sent                  []Sent
	sentTrouble           string
	offered               map[string]bool // the folders that the page has listed
	busy                  func() bool     // a reply or a job runs in this window
	moving                bool
	moved                 *movedFrom
	then                  string // what the user has to do after another folder was chosen
}

// New makes the page.
func New(needs Needs) *Page {
	return &Page{needs: needs, changed: func() {}, offered: map[string]bool{}, busy: func() bool { return false }}
}

// Busy names who knows whether a reply or a job runs. Call it before Begin.
func (p *Page) Busy(runs func() bool) { p.busy = runs }

// Begin looks at the computer and for earlier crashes, beside the page.
func (p *Page) Begin(ctx context.Context, changed func()) {
	p.ctx, p.changed = ctx, changed
	if p.needs.Version != nil {
		p.version = p.needs.Version()
	}
	p.Check()
	p.crashed()
	p.askSent()
	if p.needs.NewVersion != nil || p.needs.Crashed != nil {
		p.running.Add(1)
		go p.watch(time.Minute)
	}
	if p.needs.Moved != nil && p.needs.AnswerMoved != nil {
		p.running.Add(1)
		go p.watchMoved()
	}
	if p.needs.Sent != nil {
		p.running.Add(1)
		go p.watchSent()
	}
}

// watch looks for a newer version without a press, and for what another window has settled.
func (p *Page) watch(every time.Duration) {
	defer p.running.Done()
	tick := time.NewTicker(every)
	defer tick.Stop()
	var told <-chan struct{}
	if p.needs.Changed != nil {
		told = p.needs.Changed(p.ctx)
	}
	for look := true; ; {
		if look && p.needs.NewVersion != nil && p.newer(p.needs.NewVersion(p.ctx)) {
			p.changed()
		}
		select {
		case <-p.ctx.Done():
			return
		case <-tick.C:
			look = true
		case _, more := <-told:
			look = false
			if !more {
				told = nil
			}
		}
		p.mu.Lock()
		open := p.question != nil
		p.mu.Unlock()
		if open && p.askCrashed() {
			p.changed()
		}
	}
}

// newer keeps what NewVersion says, and reports whether that is new. What a press has
// found, or what is being installed, stays.
func (p *Page) newer(update Update) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch there := update.Newer && !update.Failed; {
	case p.ctx.Err() != nil || p.looking || p.installing || p.line != nil || p.update != nil && !p.quiet:
		return false
	case !there && p.update == nil || there && p.update != nil && *p.update == update:
		return false
	case !there:
		p.update, p.quiet = nil, false
	default:
		p.update, p.quiet = &update, true
	}
	return true
}

// every is how often the page looks for a report that another window has sent or kept.
const every = 3 * time.Second

func (p *Page) watchSent() {
	defer p.running.Done()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-tick.C:
		}
		if p.readSent() {
			p.changed()
		}
	}
}

func (p *Page) askSent() {
	if p.needs.Sent != nil {
		p.beside(nil, nil, func() { p.readSent() })
	}
}

// readSent reads the reports of this computer, and reports whether something is new.
func (p *Page) readSent() bool {
	p.reading.Lock()
	defer p.reading.Unlock()
	sent, err := p.needs.Sent(p.ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	was := p.sentTrouble
	p.sentTrouble = ""
	if err != nil {
		p.sentTrouble = err.Error()
		return p.sentTrouble != was
	}
	same := was == "" && slices.EqualFunc(p.sent, sent, func(a, b Sent) bool {
		when := a.At.Equal(b.At)
		a.At = b.At
		return when && a == b
	})
	p.sent = sent
	return !same
}

// Wait returns when nothing of the page runs any more.
func (p *Page) Wait() { p.running.Wait() }

// beside runs f beside the page and draws again when it has ended. on says
// whether it runs already; two of a kind never do.
func (p *Page) beside(on, repeat *bool, f func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ctx.Err() != nil || on == &p.installing && (p.removing || p.removed) {
		return
	}
	if on != nil && *on {
		if repeat != nil {
			*repeat = true
		}
		return
	}
	if on != nil {
		*on = true
	}
	p.running.Add(1)
	go func() {
		defer p.running.Done()
		for {
			f()
			if on == nil {
				break
			}
			p.mu.Lock()
			more := repeat != nil && *repeat && p.ctx.Err() == nil
			if repeat != nil {
				*repeat = false
			}
			*on = more
			p.mu.Unlock()
			if !more {
				break
			}
		}
		p.changed()
	}()
}

// Check refreshes the first-use checks after a change on this computer.
func (p *Page) Check() {
	if p.needs.FirstUse == nil {
		return
	}
	p.beside(&p.checking, &p.checkAgain, func() {
		checks := p.needs.FirstUse(p.ctx)
		p.mu.Lock()
		p.checks, p.checked = checks, true
		p.mu.Unlock()
	})
}

func (p *Page) crashed() {
	if p.needs.Crashed == nil {
		return
	}
	p.beside(nil, nil, func() { p.askCrashed() })
}

// askCrashed reports whether there is another answer than before.
func (p *Page) askCrashed() bool {
	p.asking.Lock()
	defer p.asking.Unlock()
	question, outcome := p.needs.Crashed(p.ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	fresh := outcome != nil || !reflect.DeepEqual(question, p.question)
	p.question = question
	if outcome != nil {
		p.outcome = outcome
	}
	return fresh
}

func (p *Page) lookForUpdate() {
	p.beside(&p.looking, &p.lookAgain, func() {
		update := p.needs.LookForUpdate(p.ctx)
		p.mu.Lock()
		p.update, p.quiet = &update, false
		p.mu.Unlock()
	})
}

func (p *Page) install(version string) {
	p.beside(&p.installing, nil, func() {
		for line := range p.needs.InstallUpdate(p.ctx, version) {
			p.mu.Lock()
			p.line = &line
			p.mu.Unlock()
			p.changed()
		}
	})
}

// Frame is what the page draws.
func (p *Page) Frame() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := p.needs
	sent := []any{}
	for _, one := range p.sent {
		sent = append(sent, map[string]any{"at": one.At, "about": one.About, "state": one.State, "page": one.Page, "sent": one.Sent, "file": one.File != ""})
	}
	return map[string]any{
		"removed": p.removed, "version": p.version, "checks": append([]Check{}, p.checks...), "checked": p.checked, "checking": p.checking,
		"update": p.update, "looking": p.looking, "installing": p.installing, "line": p.line,
		"question": p.question, "outcome": p.outcome, "sent": sent, "sentTrouble": p.sentTrouble, "then": p.then, "moved": p.moved,
		"can": map[string]bool{"look": n.LookForUpdate != nil, "install": n.InstallUpdate != nil && !p.removed && !p.removing,
			"uninstall": n.Uninstall != nil && !p.removed && !p.removing && !p.installing,
			"contact":   n.PrepareReportWith != nil, "report": n.PrepareReportWith != nil && n.SendReport != nil,
			"keep": n.KeepReport != nil, "file": n.ReportFile != nil, "inventory": n.Inventory != nil, "answer": n.AnswerCrash != nil,
			"folder": n.OpenFolder != nil && (n.Folders != nil || n.FoldersIn != nil), "browse": n.FoldersIn != nil, "identity": n.SaveIdentity != nil},
	}
}

// Read lists what is installed, or shows a report that was written on this computer.
func (p *Page) Read(ask func(string) string) any {
	switch {
	case ask("what") == "inventory" && p.needs.Inventory != nil:
		return map[string]any{"status": "done", "lines": append([]InventoryLine{}, p.needs.Inventory(p.ctx)...)}
	case ask("what") == "folders" && p.needs.OpenFolder != nil:
		return p.folders()
	case ask("what") == "inside" && p.needs.OpenFolder != nil && p.needs.FoldersIn != nil:
		return p.inside(ask("folder"))
	case ask("what") == "kept":
		return p.kept(ask("at"))
	}
	return refused(errors.New("This is not offered here."))
}

// Do carries out one press.
func (p *Page) Do(action string, body json.RawMessage) any {
	var q struct {
		Confirmed bool   `json:"confirmed"`
		ID        string `json:"id"`
		Choice    string `json:"choice"`
		Words     string `json:"words"`

		Contact string `json:"contact"`
		Name    string `json:"name"`
		Email   string `json:"email"`
	}
	if json.Unmarshal(body, &q) != nil {
		return refused(errors.New("The request could not be read."))
	}
	n := p.needs
	switch {
	case action == "uninstall" && n.Uninstall != nil && q.Confirmed:
		if p.busy() {
			return refused(errors.New("Wait for the work to finish before removing Marshal."))
		}
		p.mu.Lock()
		if p.installing || p.removing || p.removed || p.ctx.Err() != nil {
			p.mu.Unlock()
			return refused(errors.New("Marshal cannot be removed right now."))
		}
		p.removing = true
		p.mu.Unlock()
		err := n.Uninstall()
		p.mu.Lock()
		p.removing, p.removed = false, err == nil
		p.mu.Unlock()
		p.changed()
		if err != nil {
			return refused(err)
		}
	case action == "check" && n.FirstUse != nil:
		p.Check()
	case action == "folder" && n.OpenFolder != nil:
		return p.openFolder(q.ID)
	case action == "moved" && n.Moved != nil && n.AnswerMoved != nil:
		return p.answerMoved(q.ID, q.Choice)
	case action == "identity" && n.SaveIdentity != nil:
		name, email := strings.TrimSpace(q.Name), strings.TrimSpace(q.Email)
		if name == "" || email == "" {
			return refused(errors.New("Git needs both, your name and your email."))
		}
		if err := n.SaveIdentity(p.ctx, name, email); err != nil {
			return refused(err)
		}
		p.Check()
	case action == "look" && n.LookForUpdate != nil:
		p.lookForUpdate()
	case action == "install" && n.InstallUpdate != nil:
		p.mu.Lock()
		offered := p.update != nil && p.update.Newer
		version := ""
		if offered {
			version = p.update.Version
		}
		p.mu.Unlock()
		if !offered {
			return refused(errors.New("Look for a newer version first."))
		}
		p.install(version)
	case action == "prepare" && n.PrepareReportWith != nil:
		report, err := n.PrepareReportWith(q.Words, strings.TrimSpace(q.Contact))
		if err != nil {
			return refused(err)
		}
		return map[string]any{"status": "done", "report": report}
	case action == "send" && n.SendReport != nil:
		outcome := n.SendReport(p.ctx, q.ID)
		p.askSent()
		return map[string]any{"status": "done", "outcome": outcome}
	case action == "keep" && n.KeepReport != nil:
		outcome := n.KeepReport(q.ID)
		p.askSent()
		return map[string]any{"status": "done", "outcome": outcome}
	case action == "file" && n.ReportFile != nil:
		name, content, err := n.ReportFile(q.ID)
		if err != nil {
			return refused(err)
		}
		return map[string]any{"status": "done", "name": name, "content": string(content)}
	case action == "crash" && n.AnswerCrash != nil:
		p.mu.Lock()
		open := p.question != nil && p.question.ID == q.ID
		if open {
			p.question = nil
		}
		p.mu.Unlock()
		if !open {
			return refused(errors.New("This question is already settled."))
		}
		p.asking.Lock()
		outcome := n.AnswerCrash(p.ctx, q.ID, q.Choice)
		p.asking.Unlock()
		p.mu.Lock()
		p.outcome = &outcome
		p.mu.Unlock()
		p.crashed()
		p.askSent()
	default:
		return refused(errors.New("This is not offered here."))
	}
	p.changed()
	return map[string]any{"status": "done"}
}

func refused(err error) any { return map[string]any{"status": "refused", "text": err.Error()} }
