package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/app/control"
	"github.com/Zen1th53/marshal/internal/chattransport"
	"github.com/Zen1th53/marshal/internal/hostlog"
	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/memory/importer"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/google/uuid"
)

const (
	// hostSessionIndex is the journal session that lists the conversations. It
	// is not a conversation itself.
	hostSessionIndex = "marshal.conversations"
	// hostSessionKind records what is known about a conversation. The newest
	// record of a conversation replaces the ones before it.
	hostSessionKind = "conversation"
	// hostPicturesKind names the pictures of a message, in Entry.Turn.
	hostPicturesKind = "message.pictures"

	// hostFollowEvents is what a slow follower can lag behind.
	hostFollowEvents = 512
	hostSaveTries    = 3
)

// HostSessions owns the conversations of a host: their provider processes, the
// messages that wait, the receipts, the displayed transcript and the open
// questions. No client owns any of it, so a conversation goes on when every
// terminal is closed.
//
// The journal is created with the first conversation. A project without one
// keeps its files as they are.
type HostSessions struct {
	host     *ExecutionHost
	runtime  *Runtime
	path     string
	pictures *PictureStore
	draining func() bool
	// now and limitWait are the clock of a wait for a limit.
	now       func() time.Time
	limitWait QuotaResumeWait

	// ctx ends with the host. Provider processes and sends live in it.
	ctx    context.Context
	cancel context.CancelFunc

	launch sync.Mutex // one conversation is opened at a time

	mu        sync.Mutex
	closed    bool
	journal   *hostlog.Store
	decisions *HostSessionDecisions
	known     map[string]HostConversation
	open      map[string]*HostSession
	opening   *HostSessionStart // the one that launch opens on the work of a task
	starting  []*taskFolder     // workers that are being started
	leftover  error             // what a dead host left and could not be settled
}

// HostConversation is what the journal knows about a conversation, also of an
// earlier host.
type HostConversation struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	// ProviderSession is the provider's own ID, with which it is continued. It
	// is empty until the provider has said it.
	ProviderSession string `json:"provider_session,omitempty"`
	// Generation is the number of its last provider process. It is recorded
	// before that process starts, so a number is never used twice.
	Generation uint64 `json:"generation"`
	// Title is the provider's own title of the conversation, masked, or empty.
	Title string `json:"title,omitempty"`
	// Role is what it was opened for. It is empty for one of an earlier version,
	// which was the Marshal's.
	Role HostRole `json:"role,omitempty"`
	// Connection is how its last provider process was reached: "direct", or "ACP"
	// and the version of the adapter. It is empty for one of an earlier version,
	// which was direct.
	Connection string `json:"connection,omitempty"`
	// Afresh: the provider's session began anew, and the transcript does not say
	// so yet; see goOnFrom.
	Afresh bool      `json:"afresh,omitempty"`
	At     time.Time `json:"-"` // of the newest record
	// Limit is the provider's limit that its messages wait for, if there is one.
	Limit *HostLimit `json:"limit,omitempty"`
	// Recovery says what a crash or a refused start left to decide.
	Recovery HostRecovery `json:"-"`
}

// HostSessionStart says which conversation to open and how its provider is
// started.
type HostSessionStart struct {
	// ID of the conversation; empty means a new one.
	ID       string
	Provider string
	// Driver builds the driver. Whatever has to be repeated for each new process,
	// such as the owner's choice of a model, belongs in its Start and Resume.
	Driver chattransport.DriverFactory
	// Session is how the provider is launched. SessionID continues a
	// conversation of the provider. For a known conversation it can be empty:
	// then the recorded one is continued.
	Session chattransport.Session
	// Work is what a conversation of the owner's own was opened on, if that is the
	// work of a task: no worker starts there while it is open.
	Work taskFolder
	// Secrets returns values to mask in what is kept; it can be nil.
	Secrets func() []string
	// Follows is the conversation that this one goes on with, or empty.
	Follows string
	// Again is the owner's word to try once more what was refused or cut off
	// by a crash; see ErrNotContinued. Marshal never sets it by itself.
	Again bool
}

// newHostSessions opens the journal if the project has one. After an error the
// host can work without conversations, and Journal tells why there are none.
func newHostSessions(ctx context.Context, h *ExecutionHost) (*HostSessions, error) {
	root := h.runtime.ProjectRoot()
	s := &HostSessions{host: h, runtime: h.runtime, path: statepath.Path(root, hostlog.FileName), pictures: NewPictureStore(root),
		draining: func() bool { return h.Phase() != HostServing }, now: time.Now, limitWait: DefaultQuotaResumeWait,
		known: map[string]HostConversation{}, open: map[string]*HostSession{}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	h.runtime.hostSessions.Store(s)
	_, err := s.Journal(ctx)
	if errors.Is(err, model.ErrNotFound) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, errors.Join(s.leftover, s.sweepPictures(ctx))
}

// Sessions returns the conversations of this host, or nil when it has none: a
// host that ends with its terminal has them once its chat is open.
func (h *ExecutionHost) Sessions() *HostSessions {
	if l := hostLifetimeOf(h); l != nil {
		return l.sessions
	}
	n := h.nativeTransport
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.sessions
}

// Journal returns the open journal. The error is model.ErrNotFound while the
// project has no conversation yet. The host closes it.
func (s *HostSessions) Journal(ctx context.Context) (*hostlog.Store, error) {
	return s.openJournal(ctx, false)
}

// Pictures is the project's only picture store.
func (s *HostSessions) Pictures() *PictureStore { return s.pictures }

func (s *HostSessions) openJournal(ctx context.Context, create bool) (*hostlog.Store, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, os.ErrClosed
	}
	if s.journal != nil {
		return s.journal, nil
	}
	if err := statepath.CheckPath(s.runtime.ProjectRoot(), s.path); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(s.path); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if !create {
			return nil, fmt.Errorf("%w: this project has no conversation yet", model.ErrNotFound)
		}
	}
	// The epoch is the one of the live events, so a client compares one value.
	journal, err := hostlog.Open(ctx, s.path, hostlog.Options{Project: s.runtime.ProjectIdentity(), HostEpoch: s.host.hub.Cursor().HostEpoch, MaxBytes: hostJournalBytes})
	if err != nil {
		return nil, err
	}
	known, err := readHostConversations(ctx, journal)
	if err == nil {
		var local *LocalControl
		if local, err = s.runtime.OpenLocalControl(ctx); err == nil {
			s.decisions, err = s.runtime.NewHostSessionDecisions(local.Context(ctx), journal, s.facts)
		}
	}
	if err != nil {
		_ = journal.Close()
		return nil, err
	}
	// Nobody has the journal yet, so no client sees what is not settled.
	s.leftover = settleCrashed(ctx, journal, s.decisions, known)
	s.journal, s.known = journal, known
	return journal, nil
}

func readHostConversations(ctx context.Context, journal *hostlog.Store) (map[string]HostConversation, error) {
	known := map[string]HostConversation{}
	err := eachHostRecord(ctx, journal, hostSessionIndex, func(r hostlog.Record) error {
		if r.Kind != hostSessionKind {
			return nil
		}
		var c HostConversation
		if err := json.Unmarshal(r.Payload, &c); err != nil || c.ID == "" {
			return fmt.Errorf("%w: a conversation in the list cannot be read", hostlog.ErrDamaged)
		}
		c.At = r.At
		known[c.ID] = c
		return nil
	})
	return known, err
}

func eachHostRecord(ctx context.Context, journal *hostlog.Store, session string, do func(hostlog.Record) error) error {
	cursor := hostlog.Cursor{Session: session}
	for {
		page, err := journal.Read(ctx, cursor, 1000)
		if errors.Is(err, hostlog.ErrNoSession) {
			return nil
		}
		if err != nil {
			return err
		}
		// What the host needs of a removed history comes first.
		left, err := readCutSnapshot(page.Snapshot)
		if err != nil {
			return err
		}
		for _, n := range left.Notes {
			if err := do(hostlog.Record{Session: session, Generation: n.Generation, Kind: n.Kind, Payload: hostlog.Payload(n.Payload)}); err != nil {
				return err
			}
		}
		for _, r := range page.Records {
			if err := do(r); err != nil {
				return err
			}
		}
		if cursor = page.Next; cursor.Seq >= page.Head || len(page.Records) == 0 {
			return nil
		}
	}
}

// note records what is known about a conversation. The caller does not hold mu.
func (s *HostSessions) note(ctx context.Context, c HostConversation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noteLocked(ctx, c)
}

func (s *HostSessions) noteLocked(ctx context.Context, c HostConversation) error {
	if s.journal == nil {
		return os.ErrClosed
	}
	if c.Title == "" {
		c.Title = s.known[c.ID].Title
	}
	if c.Role == "" {
		c.Role = s.known[c.ID].Role
	}
	c.Limit = s.known[c.ID].Limit // only setLimit changes it
	payload, err := json.Marshal(c)
	if err != nil {
		return err
	}
	records, err := s.journal.Append(ctx, hostSessionIndex, hostlog.Entry{Generation: c.Generation, Kind: hostSessionKind, Payload: payload})
	if err != nil {
		return err
	}
	c.At, c.Recovery = records[0].At, s.known[c.ID].Recovery
	s.known[c.ID] = c
	return nil
}

// Conversations lists every conversation in the journal, newest first.
func (s *HostSessions) Conversations() []HostConversation {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]HostConversation, 0, len(s.known))
	for _, c := range s.known {
		list = append(list, c)
	}
	slices.SortFunc(list, func(a, b HostConversation) int {
		if order := b.At.Compare(a.At); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return list
}

// Session returns a conversation whose provider this host runs.
func (s *HostSessions) Session(id string) (*HostSession, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: this host has no conversations", model.ErrUnavailable)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.open[id]; c != nil {
		return c, nil
	}
	if known, ok := s.known[id]; ok {
		if known.Recovery.Stopped() {
			return nil, known.Recovery.err()
		}
		return nil, fmt.Errorf("%w: this conversation is not running", model.ErrUnavailable)
	}
	return nil, fmt.Errorf("%w: there is no such conversation", model.ErrNotFound)
}

// Open starts a conversation, or returns the one that already runs under this ID:
// a second terminal never starts a second provider. The provider belongs to the
// host, so it goes on when the caller's context ends.
//
// A conversation that the provider refused to continue, or whose last start was cut
// off by a crash, is only tried again with HostSessionStart.Again. The error is
// ErrNotContinued.
func (s *HostSessions) Open(ctx context.Context, start HostSessionStart) (*HostSession, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: this host has no conversations", model.ErrUnavailable)
	}
	if start.ID == "" {
		start.ID = "chat-" + uuid.NewString()
	}
	if !control.Ref(start.ID).Valid() || !transcriptLink(start.ID) || start.ID == hostSessionIndex || start.Provider == "" || start.Driver == nil {
		return nil, fmt.Errorf("%w: a conversation needs an ID, a provider and its driver", model.ErrInvalid)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.launch.Lock()
	defer s.launch.Unlock()

	s.mu.Lock()
	running, stopped := s.open[start.ID], s.closed
	s.mu.Unlock()
	switch {
	case stopped:
		return nil, os.ErrClosed
	case running != nil && running.provider != start.Provider:
		return nil, fmt.Errorf("%w: this conversation belongs to another provider", model.ErrConflict)
	case running != nil:
		return running, nil
	case s.draining():
		return nil, fmt.Errorf("%w: this Marshal host is ending and starts no conversation", model.ErrUnavailable)
	}
	opened, err := s.beginOpening(start)
	if err != nil {
		return nil, err
	}
	defer opened()
	journal, err := s.openJournal(ctx, true)
	if err != nil {
		return nil, err
	}
	s.makeRoom(ctx, start.ID, start.Follows)

	s.mu.Lock()
	conversation, old := s.known[start.ID]
	var taken bool
	if start.Session.SessionID == "" {
		start.Session.SessionID = conversation.ProviderSession
	}
	for id, other := range s.known {
		taken = taken || s.open[id] != nil && other.Provider == start.Provider &&
			start.Session.SessionID != "" && other.ProviderSession == start.Session.SessionID
	}
	s.mu.Unlock()
	if old && conversation.Provider != start.Provider {
		return nil, fmt.Errorf("%w: this conversation belongs to another provider", model.ErrConflict)
	}
	if taken {
		return nil, fmt.Errorf("%w: this conversation is already open", model.ErrConflict)
	}
	if old {
		if err := s.mayContinue(ctx, journal, &conversation, start.Again); err != nil {
			return nil, err
		}
	}
	conversation.ID, conversation.Provider = start.ID, start.Provider
	conversation.ProviderSession = start.Session.SessionID
	conversation.Generation++
	c, err := newHostSession(ctx, s, journal, conversation, start)
	if err != nil {
		return nil, err
	}
	continued := start.Session.SessionID != ""
	err = s.note(ctx, conversation)
	switch {
	case err != nil:
	case !continued && !conversation.Afresh && !c.transcript.startsAfresh() && c.transcript.said():
		// A fresh session would know nothing of what the owner can read here.
		err = c.notStarted(conversation.Generation, true, errors.New("the provider never named its own session, so there is nothing to continue"))
	default:
		// Saved before the start: if this host dies now, the next one knows that
		// the attempt was made.
		err = s.mark(ctx, c.id, conversation.Generation, hostlog.CheckpointStarting, "")
	}
	if err != nil {
		c.cancel()
		_ = c.driver.Close()
		return nil, fullHelp(err)
	}
	if continued {
		c.continuing(conversation.Generation)
	}
	// Some providers fill the stream while they start.
	go c.observe()
	if err := c.driver.Start(c.ctx, start.Session); err != nil {
		c.closing.Store(true)
		_ = c.driver.Close()
		<-c.observed
		err = c.notStarted(conversation.Generation, continued, err)
		c.cancel()
		return nil, err
	}
	c.save(func(ctx context.Context) error {
		return s.mark(ctx, c.id, conversation.Generation, hostlog.CheckpointRunning, "")
	})
	c.goOnFrom(ctx, start.Follows) // before anybody can send a message
	s.mu.Lock()
	stopped = s.closed
	if !stopped {
		s.open[start.ID] = c
		c.armLimit(s.known[start.ID].Limit)
		go c.pump()
	}
	s.mu.Unlock()
	if stopped {
		c.closing.Store(true)
		c.cancel()
		_ = c.driver.Close()
		<-c.observed
		return nil, os.ErrClosed
	}
	c.Wake()
	s.host.hub.Publish(start.ID, 0)
	return c, nil
}

// CloseSession ends the provider of a conversation. Its history and the messages
// that wait stay; a turn that still ran has no known outcome.
func (s *HostSessions) CloseSession(id string) error {
	c, err := s.Session(id)
	if err != nil {
		return err
	}
	err = c.stop()
	s.mu.Lock()
	if s.open[id] == c {
		delete(s.open, id)
	}
	s.mu.Unlock()
	s.host.hub.Publish(id, 0)
	return err
}

// stop ends every provider. The journal stays readable until close.
func (s *HostSessions) stop() error {
	s.mu.Lock()
	s.closed = true
	open := s.open
	s.open = map[string]*HostSession{}
	s.mu.Unlock()
	errs := make([]error, len(open))
	var wg sync.WaitGroup
	i := 0
	for _, c := range open {
		wg.Add(1)
		go func(at int) { defer wg.Done(); errs[at] = c.stop() }(i)
		i++
	}
	wg.Wait()
	s.cancel()
	s.launch.Lock() // a launch that was under way has ended or seen closed
	defer s.launch.Unlock()
	return errors.Join(errs...)
}

// close closes the journal, after everybody who reads it has ended.
func (s *HostSessions) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.journal == nil {
		return nil
	}
	return s.journal.Close()
}

// ids lists the known conversations, and the journal if there is one.
func (s *HostSessions) ids(ctx context.Context) (*hostlog.Store, []string, error) {
	journal, err := s.Journal(ctx)
	if errors.Is(err, model.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := make([]string, 0, len(s.known))
	for id := range s.known {
		ids = append(ids, id)
	}
	return journal, ids, nil
}

// unsettled reports a message that waits, is under way, was refused or may not
// have arrived, in any conversation of the project.
func (s *HostSessions) unsettled(ctx context.Context) (bool, error) {
	journal, ids, err := s.ids(ctx)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if queued, err := journal.OpenQueued(ctx, id); err != nil || len(queued) > 0 {
			return len(queued) > 0, err
		}
		if receipts, err := journal.OpenReceipts(ctx, id); err != nil || len(receipts) > 0 {
			return len(receipts) > 0, err
		}
	}
	return s.turnRunning(), nil
}

// turnRunning reports that an agent works on a message.
func (s *HostSessions) turnRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.open {
		if c.busy() {
			return true
		}
	}
	return false
}

func (s *HostSessions) decisionWaits(ctx context.Context) (bool, error) {
	_, err := s.Journal(ctx)
	if errors.Is(err, model.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	pending, err := s.Decisions().Pending(ctx, "")
	return len(pending) > 0, err
}

// Decisions are the questions to the owner. It is nil while there is no journal.
func (s *HostSessions) Decisions() *HostSessionDecisions {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.decisions
}

// facts is the present state that an answer has to fit.
func (s *HostSessions) facts(ctx context.Context, d hostlog.Decision) (hostlog.DecisionFacts, error) {
	var now hostlog.DecisionFacts
	if d.Kind == hostlog.DecisionProvider {
		// Not running: no generation fits, so the question counts as ended.
		if c, err := s.Session(d.Session); err == nil {
			now.Generation = c.running()
		}
		return now, nil
	}
	var err error
	now.Revision, now.Tree, err = s.PresentWork(ctx)
	return now, err
}

// PresentWork names the present revision of the project's work and the exact
// content of its files. One of Marshal's own questions to the owner is asked with
// these two, and its answer counts only while both are unchanged.
func (s *HostSessions) PresentWork(ctx context.Context) (revision, tree string, err error) {
	revision = "none"
	if service := s.runtime.Marshal(); service != nil {
		id, run, err := service.Store.LatestMarshalRun(ctx, service.ProjectID)
		switch {
		case err == nil:
			revision = id + "@" + strconv.FormatInt(run.Revision, 10)
		case !errors.Is(err, model.ErrNotFound):
			return "", "", err
		}
	}
	tree, err = projectTreeDigest(ctx, s.runtime.ProjectRoot())
	return revision, tree, err
}

func (s *HostSessions) sweepPictures(ctx context.Context) error {
	journal, ids, err := s.ids(ctx)
	if err != nil {
		return err
	}
	used := map[string][]string{}
	for _, id := range ids {
		pictures, err := openPictures(ctx, journal, id)
		if err != nil {
			return err
		}
		for _, names := range pictures {
			used[id] = append(used[id], names...)
		}
	}
	return s.pictures.RemoveUnused(used)
}

// openPictures reads which pictures belong to the messages of a conversation
// that are not closed, by the ID of the message in the queue.
func openPictures(ctx context.Context, journal *hostlog.Store, session string) (map[string][]string, error) {
	pictures := map[string][]string{}
	queued, err := journal.OpenQueued(ctx, session)
	if err != nil || len(queued) == 0 {
		return pictures, err
	}
	all, err := allPictures(ctx, journal, session)
	if err != nil {
		return nil, err
	}
	for _, m := range queued {
		if names := all[m.ID]; len(names) > 0 {
			pictures[m.ID] = names
		}
	}
	return pictures, nil
}

// allPictures is openPictures for every message there was.
func allPictures(ctx context.Context, journal *hostlog.Store, session string) (map[string][]string, error) {
	all := map[string][]string{}
	return all, eachHostRecord(ctx, journal, session, func(r hostlog.Record) error {
		if r.Kind != hostPicturesKind {
			return nil
		}
		var names []string
		if err := json.Unmarshal(r.Payload, &names); err != nil {
			return fmt.Errorf("%w: the pictures of a message cannot be read", hostlog.ErrDamaged)
		}
		all[r.Turn] = names
		return nil
	})
}

// projectTreeDigest covers the commit, the changes against it and the files Git
// does not know yet, without the ignored ones.
func projectTreeDigest(ctx context.Context, root string) (string, error) {
	var parts [][]byte
	for _, args := range [][]string{
		{"rev-parse", "HEAD"},
		{"diff", "--binary", "--no-ext-diff", "--no-textconv", "HEAD"},
		{"ls-files", "--others", "--exclude-standard", "-z"},
	} {
		out, err := gitMarshalStdout(ctx, root, args...)
		if err != nil {
			return "", err
		}
		parts = append(parts, []byte(out))
	}
	folder, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer folder.Close()
	names := string(parts[2])
	parts = parts[:2] // the list has Marshal's own files too
	for _, name := range strings.Split(names, "\x00") {
		if name == "" || strings.HasPrefix(name, statepath.DirName+"/") {
			continue
		}
		info, err := folder.Lstat(name)
		if err != nil {
			return "", err
		}
		sum := sha256.New()
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := folder.Readlink(name)
			if err != nil {
				return "", err
			}
			_, _ = io.WriteString(sum, target)
		case info.Mode().IsRegular():
			f, err := folder.Open(name)
			if err != nil {
				return "", err
			}
			_, err = io.Copy(sum, f)
			_ = f.Close()
			if err != nil {
				return "", err
			}
		}
		parts = append(parts, []byte(name+" "+info.Mode().String()), sum.Sum(nil))
	}
	return decisionInputDigest(parts...), nil
}

// HostMessage is a message to the agent of a conversation. The same ID never
// sends twice, also after a restart of the host.
type HostMessage struct {
	ID     string
	Text   string
	Notice bool // written by Marshal, not by the owner
	// Pictures are IDs of the picture store. They were put there for this
	// conversation.
	Pictures []string
}

// HostAsk is a request of the provider that waits for the owner. Seen has the
// exact request, unmasked, and the questions if it wants answers.
type HostAsk struct {
	Decision hostlog.Decision
	Seen     chattransport.Observation
	onCard   bool // the owner answers it on a question card
}

// HostAnswer is the owner's answer to a HostAsk. ID is Decision.ID, which stands
// for exactly this request of this provider process.
type HostAnswer struct {
	ID      string
	Allow   bool
	Message string
	Answers []chattransport.Answer // when the request has questions
	Surface string                 // "terminal" or "web"
}

// HostSessionState is a conversation as it is now.
type HostSessionState struct {
	Conversation HostConversation
	// Running is false when the provider process has ended. The next message of
	// the owner starts it again.
	Running bool
	Turn    chattransport.TurnID // the message the agent works on, or empty
	Facts   chattransport.Facts
	// Trouble is the last thing that went wrong, masked, or empty.
	Trouble string
}

// HostLive is one step of the live output. It is not masked and stays inside the
// host's process. Skipped counts the steps before it that a slow follower lost;
// the transcript has everything that counts. SkippedSteps are those of them that a
// view shows for themselves, not as a part of a text that comes again whole.
type HostLive struct {
	chattransport.Observation
	Skipped, SkippedSteps int
}

type hostFollower struct {
	out            chan HostLive
	skipped, steps int
}

// HostSession is one conversation with its provider process.
//
// Edit, remove and list the messages that wait with Queue. Everything that can
// start a turn has a method here, because the turn has to be recorded.
type HostSession struct {
	sessions *HostSessions
	id       string
	provider string
	driver   chattransport.SessionDriver
	journal  *hostlog.Store
	work     taskFolder

	outbox     *SessionOutbox
	queue      *SessionQueue
	transcript *SessionTranscript
	turns      *hostChatTurns // tells the views whose message starts a turn

	ctx      context.Context
	cancel   context.CancelFunc
	wake     chan struct{}
	observed chan struct{} // closed when the driver's stream has ended
	pumped   chan struct{} // closed when nothing is sent any more

	adding   sync.Mutex // one message is accepted at a time
	resuming sync.Mutex
	closing  atomic.Bool // the host ends the provider itself

	mu           sync.Mutex
	conversation HostConversation
	exited       uint64 // the newest process known to have ended
	mayResume    bool   // the owner wants something since the last attempt
	unproven     uint64 // the process that has not shown yet that it continued
	sending      int    // attempts to send under way
	turn         chattransport.Turn
	shownAs      string // the ID of the turn in the transcript
	stopped      string // the turn that the owner has asked to stop
	diff         *sessionDiff
	facts        chattransport.FactsView
	asks         map[string]HostAsk
	question     *providerQuestion
	pictures     map[string][]string // by the ID of the message in the queue
	followers    map[*hostFollower]struct{}
	ended        bool
	trouble      string
	limitWait    context.CancelFunc
}

func newHostSession(ctx context.Context, s *HostSessions, journal *hostlog.Store, conversation HostConversation, start HostSessionStart) (*HostSession, error) {
	var secrets []string
	if start.Secrets != nil {
		secrets = start.Secrets()
	}
	c := &HostSession{sessions: s, id: conversation.ID, provider: conversation.Provider, journal: journal, work: start.Work, conversation: conversation,
		wake: make(chan struct{}, 1), observed: make(chan struct{}), pumped: make(chan struct{}),
		turns: newHostChatTurns(), asks: map[string]HostAsk{}, followers: map[*hostFollower]struct{}{}}
	var err error
	// The outbox comes first: it settles what the host before left under way.
	if c.outbox, err = OpenSessionOutbox(ctx, journal, c.id, secrets); err != nil {
		return nil, err
	}
	if c.queue, err = OpenSessionQueue(ctx, c.outbox); err != nil {
		return nil, err
	}
	if c.transcript, err = OpenSessionTranscript(ctx, journal, c.id, start.Secrets); err != nil {
		return nil, err
	}
	c.transcript.engine = conversation.Provider
	if c.pictures, err = openPictures(ctx, journal, c.id); err != nil {
		return nil, err
	}
	if c.driver, err = start.Driver(chattransport.DriverOptions{Generation: conversation.Generation}); err != nil {
		return nil, err
	}
	if d, ok := c.driver.(*hostedDriver); ok && d.bridged() != nil {
		d.bridged().host = c
	}
	if d, ok := c.driver.(*hostedDriver); ok && conversation.Generation > 1 && (d.Capabilities().NoWithoutWords || overACP(conversation.Connection)) {
		decisions := s.Decisions()
		pending, err := decisions.log.ProviderMessages(ctx, c.id, decisions.owner, SessionDecisionDeny, c.transcript.answeredStart, saidMost)
		if err != nil {
			_ = c.driver.Close()
			return nil, err
		}
		for _, answer := range pending {
			if message := string(answer.Message); message != marshal.RootCommandRefusal {
				d.keepSaid(chattransport.PermissionAsk{Summary: string(answer.Question)}, chattransport.OwnerWords(message))
			}
		}
	}
	c.ctx, c.cancel = context.WithCancel(s.ctx)
	return c, nil
}

func (c *HostSession) ID() string           { return c.id }
func (c *HostSession) Queue() *SessionQueue { return c.queue }

// Driver is for facts, choices and limits. Messages and answers never go to it
// directly.
func (c *HostSession) Driver() chattransport.SessionDriver { return c.driver }

// State returns the conversation as it is now.
func (c *HostSession) State() HostSessionState {
	recovery := c.sessions.recovery(c.id)
	c.mu.Lock()
	defer c.mu.Unlock()
	facts, _ := c.facts.Facts()
	conversation := c.conversation
	conversation.Recovery = recovery
	return HostSessionState{Conversation: conversation, Running: c.runningLocked() != 0, Turn: chattransport.TurnID(c.turn.ID), Facts: facts, Trouble: c.trouble}
}

// Asks lists the requests that wait for the owner, oldest first.
func (c *HostSession) Asks() []HostAsk {
	c.mu.Lock()
	defer c.mu.Unlock()
	asks := make([]HostAsk, 0, len(c.asks))
	for _, ask := range c.asks {
		asks = append(asks, ask)
	}
	slices.SortFunc(asks, func(a, b HostAsk) int {
		if order := a.Decision.OpenedAt.Compare(b.Decision.OpenedAt); order != 0 {
			return order
		}
		return strings.Compare(a.Decision.ID, b.Decision.ID)
	})
	return asks
}

// running is the generation of the process that runs, or zero.
func (c *HostSession) running() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.runningLocked()
}

func (c *HostSession) runningLocked() uint64 {
	if c.ended || c.conversation.Generation <= c.exited {
		return 0
	}
	return c.conversation.Generation
}

func (c *HostSession) busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turn.ID != "" || c.sending > 0
}

// beginSending makes the conversation count as busy before it looks whether the
// host is draining. So a host never ends between that look and the message.
func (c *HostSession) beginSending() (done func()) {
	c.mu.Lock()
	c.sending++
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		c.sending--
		c.mu.Unlock()
	}
}

// Follow returns the live output from now on. It ends with ctx or with the
// conversation. The provider never waits for a follower.
func (c *HostSession) Follow(ctx context.Context) <-chan HostLive {
	f := &hostFollower{out: make(chan HostLive, hostFollowEvents)}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		close(f.out)
		return f.out
	}
	c.followers[f] = struct{}{}
	context.AfterFunc(ctx, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.unfollowLocked(f)
	})
	return f.out
}

func (c *HostSession) unfollowLocked(f *hostFollower) {
	if _, ok := c.followers[f]; ok {
		delete(c.followers, f)
		close(f.out)
	}
}

func (c *HostSession) tellLocked(seen chattransport.Observation) {
	for f := range c.followers {
		for {
			select {
			case f.out <- HostLive{Observation: seen, Skipped: f.skipped, SkippedSteps: f.steps}:
				f.skipped, f.steps = 0, 0
			default:
				select {
				case lost := <-f.out:
					f.skipped += lost.Skipped + 1
					f.steps += lost.SkippedSteps
					if e, ok := chatEvent(lost.Observation); ok && e.Kind != chattransport.EventTextDelta {
						f.steps++
					}
				default:
				}
				continue
			}
			break
		}
	}
}

func (c *HostSession) publish() { c.sessions.host.hub.Publish(c.id, 0) }

func (c *HostSession) fail(err error) {
	if err == nil {
		return
	}
	c.mu.Lock()
	c.trouble = c.reason(err.Error())
	c.mu.Unlock()
}

// Send saves a message and returns it as it is then. It goes out when the ones
// before it are done; in a draining host it waits for the next one. The same
// message again returns its present state.
func (c *HostSession) Send(ctx context.Context, m HostMessage) (hostlog.QueuedMessage, error) {
	// A client that leaves now must not leave half of a message behind.
	if err := ctx.Err(); err != nil {
		return hostlog.QueuedMessage{}, err
	}
	c.sessions.tryMakeRoom(ctx)
	ctx, cancel := saveContext(ctx)
	defer cancel()
	c.adding.Lock()
	defer c.adding.Unlock()
	old, err := c.journal.Queued(ctx, c.id, m.ID)
	switch {
	case errors.Is(err, hostlog.ErrNoMessage):
		if err := c.addPictures(ctx, m.ID, m.Pictures); err != nil {
			return hostlog.QueuedMessage{}, fullHelp(err)
		}
	case err != nil:
		return hostlog.QueuedMessage{}, err
	case old.State.Open():
		if !slices.Equal(c.picturesOf(m.ID), m.Pictures) {
			return hostlog.QueuedMessage{}, hostlog.ErrMessageConflict
		}
	}
	saved, err := c.queue.Add(ctx, OutboxMessage{ID: m.ID, Text: m.Text, Notice: m.Notice})
	if err != nil {
		return saved, fullHelp(err)
	}
	if !m.Notice && c.dropQuestion(func(q *providerQuestion) bool { return q.decision == "" }) != nil && c.State().Turn != "" {
		// The turn waits for this answer. One that it does not take waits its
		// turn like any other message.
		if now, err := c.SendNow(ctx, saved.ID, saved.Revision); err == nil {
			saved = now
		}
	}
	c.want(!m.Notice)
	c.publish()
	return saved, nil
}

func (c *HostSession) picturesOf(message string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.pictures[message])
}

// addPictures binds pictures to a message before the message is saved.
func (c *HostSession) addPictures(ctx context.Context, message string, pictures []string) error {
	if len(pictures) == 0 {
		c.mu.Lock()
		delete(c.pictures, message)
		c.mu.Unlock()
		return nil
	}
	if !c.driver.Capabilities().Pictures {
		return fmt.Errorf("%w: this provider takes no pictures here", model.ErrInvalid)
	}
	if err := c.sessions.pictures.Check(c.id, pictures); err != nil {
		return fmt.Errorf("%w: %w", model.ErrInvalid, err)
	}
	return c.bindPictures(ctx, message, pictures)
}

func (c *HostSession) bindPictures(ctx context.Context, message string, pictures []string) error {
	payload, err := json.Marshal(pictures)
	if err != nil {
		return err
	}
	if _, err := c.journal.Append(ctx, c.id, hostlog.Entry{Kind: hostPicturesKind, Turn: message, Payload: payload}); err != nil {
		return err
	}
	c.mu.Lock()
	c.pictures[message] = slices.Clone(pictures)
	c.mu.Unlock()
	return nil
}

// SendNow sends one waiting message before the others; see SessionQueue.SendNow.
func (c *HostSession) SendNow(ctx context.Context, id string, revision uint64) (hostlog.QueuedMessage, error) {
	if err := ctx.Err(); err != nil {
		return hostlog.QueuedMessage{}, err
	}
	defer c.beginSending()()
	if c.sessions.draining() {
		return hostlog.QueuedMessage{}, fmt.Errorf("%w: this Marshal host is ending; the message waits for the next one", model.ErrUnavailable)
	}
	c.allowResume()
	generation, err := c.ensureRunning()
	if err != nil {
		return hostlog.QueuedMessage{}, err
	}
	defer c.publish()
	return c.queue.SendNow(c.ctx, hostSender{c.driver, c, generation}, generation, id, revision)
}

// SendAgain is the owner's answer that an uncertain message has to be sent again,
// as the new message newID with the same pictures.
func (c *HostSession) SendAgain(ctx context.Context, message, newID string) (hostlog.QueuedMessage, error) {
	c.adding.Lock()
	defer c.adding.Unlock()
	open, err := c.queue.Open(ctx)
	if err != nil {
		return hostlog.QueuedMessage{}, err
	}
	for _, m := range open {
		if pictures := c.picturesOf(m.ID); m.Message == message && len(pictures) > 0 {
			if err := c.bindPictures(ctx, newID, pictures); err != nil {
				return hostlog.QueuedMessage{}, err
			}
		}
	}
	m, err := c.queue.SendAgain(ctx, message, newID)
	if err == nil {
		c.want(true)
		c.publish()
	}
	return m, err
}

// Arrived is the owner's answer that an uncertain message did arrive.
func (c *HostSession) Arrived(ctx context.Context, message string) error {
	err := c.queue.Arrived(ctx, message)
	if err == nil {
		c.want(true)
		c.publish()
	}
	return err
}

// Stop interrupts the running turn and holds what waits; see SessionQueue.Stop.
// Requests of the turn can no longer be answered.
func (c *HostSession) Stop(ctx context.Context) error {
	c.mu.Lock()
	turn := chattransport.TurnID(c.turn.ID)
	c.mu.Unlock()
	forget := c.stopping(string(turn))
	err := c.queue.Stop(ctx, c.driver)
	if err != nil {
		forget()
	}
	if err == nil && turn != "" {
		c.withdraw(func(o chattransport.Observation) bool { return o.Turn == turn })
	}
	c.publish()
	return err
}

// Continue lets the held messages go out again.
func (c *HostSession) Continue(ctx context.Context) error {
	err := c.queue.Continue(ctx)
	if err == nil {
		c.want(true)
		c.publish()
	}
	return err
}

// Wake makes the conversation look again for a message to send, for example
// after one that waited was edited.
func (c *HostSession) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// wakeAll is Wake for every open conversation.
func (s *HostSessions) wakeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.open {
		c.Wake()
	}
}

// hostRetryPause is how long the conversation waits after the journal failed.
const hostRetryPause = 5 * time.Second

// wakeLater is Wake after a pause.
func (c *HostSession) wakeLater() { time.AfterFunc(hostRetryPause, c.Wake) }

func (c *HostSession) allowResume() {
	c.mu.Lock()
	c.mayResume = true
	c.mu.Unlock()
}

// want wakes the sender. An action of the owner also allows one new start of a
// provider that has ended, so a provider that ends at once is not started over
// and over.
func (c *HostSession) want(owner bool) {
	if owner {
		c.allowResume()
	}
	c.Wake()
}

func (c *HostSession) pump() {
	defer close(c.pumped)
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
			for c.sendNext() {
			}
		}
	}
}

// sendNext sends the first message that waits and reports whether to look for
// another one. After an error it is asked again by the next event.
func (c *HostSession) sendNext() bool {
	defer c.beginSending()()
	if c.ctx.Err() != nil || c.closing.Load() || c.sessions.draining() {
		return false
	}
	if err := c.outbox.saveUnsaved(c.ctx); err != nil {
		c.fail(err)
		c.wakeLater()
		return false
	}
	open, err := c.queue.Open(c.ctx)
	if err != nil {
		c.fail(err)
		return false
	}
	ready, onlyNotices, held := false, true, false
	for _, m := range open {
		switch {
		case m.Held:
			held = true
		case m.State == hostlog.MessageIntent:
			ready = true
			onlyNotices = onlyNotices && m.Notice
		case m.State != hostlog.MessageRefused:
			return false // under way or uncertain
		}
	}
	// After a stop a notice of Marshal does not start the agent again; it waits
	// until the owner goes on.
	if !ready || held && onlyNotices || c.sessions.limit(c.id) != nil {
		return false
	}
	generation, err := c.ensureRunning()
	if err != nil {
		c.fail(err)
		c.publish()
		return false
	}
	m, err := c.queue.Next(c.ctx, hostSender{c.driver, c, generation}, generation)
	switch {
	case errors.Is(err, hostlog.ErrNoMessage), errors.Is(err, hostlog.ErrMessageBusy), errors.Is(err, hostlog.ErrMessageHeld):
		return false
	case err != nil:
		c.fail(err)
		if c.outbox.hasUnsaved() {
			c.wakeLater()
		}
		if m.State == hostlog.MessageRefused {
			c.limitRefused(err.Error())
		}
	}
	c.publish()
	return err == nil && m.State != hostlog.MessageIntent || m.State == hostlog.MessageRefused
}

// ensureRunning returns the generation of the provider process. One that has
// ended is started again, once for each action of the owner.
func (c *HostSession) ensureRunning() (uint64, error) {
	c.resuming.Lock()
	defer c.resuming.Unlock()
	c.mu.Lock()
	generation, conversation, may, ended := c.runningLocked(), c.conversation, c.mayResume, c.ended
	c.mayResume = false
	c.mu.Unlock()
	switch {
	case generation != 0:
		return generation, nil
	case ended:
		return 0, fmt.Errorf("%w: this conversation is not running", model.ErrUnavailable)
	case !may:
		return 0, fmt.Errorf("%w: the provider has ended; the next message starts it again", model.ErrUnavailable)
	case conversation.ProviderSession == "" || !c.driver.Capabilities().Resume:
		return 0, fmt.Errorf("%w: the provider has ended and this conversation cannot be continued", model.ErrUnavailable)
	}
	next := conversation
	next.Generation++
	err := c.outbox.Ended(c.ctx, conversation.Generation)
	if err == nil {
		err = c.sessions.note(c.ctx, next)
	}
	if err == nil {
		err = c.sessions.mark(c.ctx, c.id, next.Generation, hostlog.CheckpointStarting, "")
	}
	if err != nil {
		// The journal failed and nothing was started, so this was no attempt.
		c.allowResume()
		c.wakeLater()
		return 0, err
	}
	c.continuing(next.Generation)
	if err := c.driver.Resume(c.ctx, chattransport.SessionRef{ID: conversation.ProviderSession}); err != nil {
		return 0, c.notStarted(next.Generation, true, err)
	}
	c.save(func(ctx context.Context) error {
		return c.sessions.mark(ctx, c.id, next.Generation, hostlog.CheckpointRunning, "")
	})
	c.mu.Lock()
	c.conversation.Generation = max(c.conversation.Generation, next.Generation)
	afresh := c.conversation.Afresh
	c.mu.Unlock()
	if afresh {
		c.goOnFrom(c.ctx, "") // before the message that waits
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.trouble = ""
	if generation = c.runningLocked(); generation == 0 {
		return 0, fmt.Errorf("%w: the provider ended right after its start", model.ErrUnavailable)
	}
	return generation, nil
}

// hostSender records a turn before the provider gets it and adds its pictures.
type hostSender struct {
	chattransport.SessionDriver
	c          *HostSession
	generation uint64
}

func (s hostSender) Send(ctx context.Context, turn chattransport.Turn, how chattransport.Delivery) error {
	c := s.c
	pictures, err := c.readPictures(ctx, turn.ID)
	if err != nil {
		return err
	}
	how.Attachments = append(how.Attachments, pictures...)
	if how.Steer != "" {
		c.mu.Lock()
		into := c.shownAs
		if string(how.Steer) != c.turn.ID {
			into = "" // it runs no more, and the driver refuses
		}
		c.mu.Unlock()
		if err := s.SessionDriver.Send(ctx, turn, how); err != nil {
			return err
		}
		c.noteAdded(ctx, into, turn)
		return nil
	}
	if c.running() != s.generation {
		return chattransport.Refuse(chattransport.ErrNotRunning)
	}
	if err := c.beginTurn(ctx, s.generation, turn); err != nil {
		return err
	}
	undo := c.turns.begin(turn)
	err = s.SessionDriver.Send(ctx, turn, how)
	if err != nil {
		undo()
		// Refused, or without a known outcome: nothing of it will be shown.
		c.interruptTurn(s.generation, turn.ID)
	}
	return err
}

func (c *HostSession) readPictures(ctx context.Context, sentAs string) ([]chattransport.Attachment, error) {
	open, err := c.queue.Open(ctx)
	if err != nil {
		return nil, chattransport.Refuse(fmt.Errorf("%w: %w", chattransport.ErrTurnBusy, err))
	}
	at := slices.IndexFunc(open, func(m hostlog.QueuedMessage) bool { return m.Message == sentAs })
	if at < 0 {
		return nil, nil
	}
	names := c.picturesOf(open[at].ID)
	if len(names) == 0 {
		return nil, nil
	}
	if !c.driver.Capabilities().Pictures {
		return nil, chattransport.Refuse(errors.New("this provider takes no pictures here"))
	}
	pictures, err := c.sessions.pictures.Read(c.id, names)
	if err != nil {
		return nil, chattransport.Refuse(err)
	}
	attachments := make([]chattransport.Attachment, len(pictures))
	for i, picture := range pictures {
		attachments[i] = chattransport.Attachment{MediaType: picture.Type, Data: picture.Data}
	}
	return attachments, nil
}

// beginTurn puts the turn into the transcript. A message that went back into the
// queue after an attempt is shown as a new turn.
func (c *HostSession) beginTurn(ctx context.Context, generation uint64, turn chattransport.Turn) error {
	if c.closing.Load() {
		return chattransport.Refuse(chattransport.ErrNotRunning) // it still waits
	}
	shown := turn
	var err error
	for try := 2; ; try++ {
		if _, err = c.transcript.RecordTurn(ctx, generation, shown, TranscriptRunning); !errors.Is(err, ErrTranscriptTurn) || try > 9 {
			break
		}
		shown.ID = turn.ID + "~" + strconv.Itoa(try)
	}
	switch {
	case errors.Is(err, ErrTranscriptTurn):
		return chattransport.Refuse(err)
	case err != nil:
		// The journal did not take it. That says nothing about the message.
		return chattransport.Refuse(fmt.Errorf("%w: %w", chattransport.ErrTurnBusy, err))
	}
	c.mu.Lock()
	c.turn, c.shownAs, c.diff = turn, shown.ID, nil
	c.mu.Unlock()
	c.publish()
	return nil
}

// interruptTurn closes a turn whose end the provider does not tell. It reports
// false when that could not be saved.
func (c *HostSession) interruptTurn(generation uint64, id string) bool {
	c.mu.Lock()
	turn := c.turn
	if turn.ID == "" || id != "" && turn.ID != id {
		c.mu.Unlock()
		return true
	}
	shown := turn
	shown.ID = c.shownAs
	c.turn, c.shownAs = chattransport.Turn{}, ""
	c.mu.Unlock()
	return c.save(func(ctx context.Context) error {
		_, err := c.transcript.RecordTurn(hostlog.Settling(ctx), generation, shown, TranscriptInterrupted)
		if errors.Is(err, ErrTranscriptTurn) {
			return nil // its end was recorded meanwhile
		}
		return err
	})
}

// closeStopped records the end of a turn that was stopped in the middle, before
// the provider's own words for it, which read like a failure. It is the owner's
// doing only when the owner asked for it.
func (c *HostSession) closeStopped(seen chattransport.Observation) {
	end := *seen.Event
	c.mu.Lock()
	turn, shown := c.turn, c.turn
	shown.ID = c.shownAs
	byOwner := turn.ID != "" && c.stopped == turn.ID
	c.mu.Unlock()
	id := string(seen.Turn)
	if id == "" {
		id = end.TurnID
	}
	stopped := end.Kind == chattransport.EventResult && end.IsError && end.Text == "interrupted" ||
		end.Kind == chattransport.EventExit && byOwner
	if !stopped || turn.ID == "" || id != "" && id != turn.ID {
		return
	}
	by := ""
	if byOwner {
		by = stoppedByOwner
	}
	c.save(func(ctx context.Context) error {
		_, err := c.transcript.CutTurn(hostlog.Settling(ctx), seen.Generation, shown, by)
		if errors.Is(err, ErrTranscriptTurn) {
			return nil // its end was recorded meanwhile
		}
		return err
	})
}

// stoppedByOwner is SessionTranscriptRecord.CutBy of a turn that the owner stopped.
const stoppedByOwner = "owner"

// stopping remembers that the owner stops this turn, before the provider hears
// of it: its end can come first. The returned function forgets it again.
func (c *HostSession) stopping(turn string) (forget func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = turn
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.stopped == turn {
			c.stopped = ""
		}
	}
}

// save writes something that already happened. It is not bound to a client or to
// the end of the host, and tries again when the disk was busy.
func (c *HostSession) save(write func(context.Context) error) bool {
	var err error
	for try := range hostSaveTries {
		if try > 0 {
			time.Sleep(time.Duration(try) * 50 * time.Millisecond)
		}
		ctx, cancel := saveContext(context.Background())
		err = write(ctx)
		cancel()
		if err == nil {
			return true
		}
	}
	c.fail(err)
	return false
}

func (c *HostSession) observe() {
	defer close(c.observed)
	for seen := range c.driver.Events() {
		c.see(seen)
	}
	c.mu.Lock()
	c.ended = true
	generation := c.conversation.Generation
	c.exited = max(c.exited, generation)
	for f := range c.followers {
		c.unfollowLocked(f)
	}
	c.mu.Unlock()
	c.processEnded(generation, "")
	c.publish()
}

// see handles one step of the provider, in order.
func (c *HostSession) see(seen chattransport.Observation) {
	c.mu.Lock()
	c.conversation.Generation = max(c.conversation.Generation, seen.Generation)
	c.facts.Apply(seen)
	if seen.Generation == c.unproven && proves(seen) {
		c.unproven = 0
	}
	c.tellLocked(seen)
	c.mu.Unlock()
	if seen.Ask != nil {
		c.ask(seen)
		return
	}
	if seen.Event == nil {
		return
	}
	if len(seen.Questions) > 0 {
		c.asked(seen, "")
	}
	switch seen.Event.Kind {
	case chattransport.EventFacts:
		c.learnTitle()
		c.publish()
		return
	case chattransport.EventAskWithdrawn:
		c.withdraw(func(o chattransport.Observation) bool {
			return o.Generation == seen.Generation && o.Ask.ID == seen.Withdrawn
		})
		c.publish()
		return
	case chattransport.EventDiff:
		c.keepDiff(seen)
		return
	case chattransport.EventThinking, chattransport.EventThinkingDelta:
		return // the transcript does not know them; followers have them
	case chattransport.EventText, chattransport.EventTextDelta:
		if seen.Parent != "" {
			return // written by a helper, not a reply to the owner
		}
	case chattransport.EventSession:
		c.learnProviderSession(seen)
	case chattransport.EventResult:
		c.followLimit(seen)
	}

	c.turns.callsOver(seen)
	c.closeStopped(seen)
	c.save(func(ctx context.Context) error { return c.outbox.Observe(ctx, seen) })
	var shown []SessionTranscriptRecord
	c.save(func(ctx context.Context) (err error) {
		if seen.Event.Kind == chattransport.EventResult || seen.Event.Kind == chattransport.EventExit {
			ctx = hostlog.Settling(ctx) // the end of a turn
		}
		shown, err = c.transcript.Observe(ctx, c.asShown(seen))
		return err
	})
	switch seen.Event.Kind {
	case chattransport.EventResult:
		c.finishTurn(seen)
		c.Wake()
		// Not here: the provider's stream must be read on.
		go c.sessions.tryMakeRoom(context.Background())
	case chattransport.EventExit:
		c.mu.Lock()
		c.exited = max(c.exited, seen.Generation)
		current := seen.Generation >= c.conversation.Generation
		c.mu.Unlock()
		if current {
			c.processEnded(seen.Generation, seen.Event.Text)
		}
		c.Wake()
	default:
		if len(shown) == 0 {
			return
		}
	}
	c.publish()
}

// asShown names the turn as the transcript knows it.
func (c *HostSession) asShown(seen chattransport.Observation) chattransport.Observation {
	c.mu.Lock()
	id, shown := c.turn.ID, c.shownAs
	c.mu.Unlock()
	if id == "" || id == shown {
		return seen
	}
	if string(seen.Turn) == id {
		seen.Turn = chattransport.TurnID(shown)
	}
	if seen.Event.TurnID == id {
		event := *seen.Event
		event.TurnID = shown
		seen.Event = &event
	}
	return seen
}

func (c *HostSession) learnProviderSession(seen chattransport.Observation) {
	c.mu.Lock()
	changed := seen.Event.SessionID != "" && seen.Generation == c.conversation.Generation && c.conversation.ProviderSession != seen.Event.SessionID
	if changed {
		c.conversation.ProviderSession = seen.Event.SessionID
	}
	conversation := c.conversation
	c.mu.Unlock()
	if changed {
		c.save(func(ctx context.Context) error { return c.sessions.note(ctx, conversation) })
	}
}

// learnTitle keeps the provider's title, so that the list has it when the
// conversation is not open.
func (c *HostSession) learnTitle() {
	c.mu.Lock()
	facts, _ := c.facts.Facts()
	c.mu.Unlock()
	title := c.outbox.mask(chattransport.OneLine(importer.WithoutEarlier(facts.Title), sessionTitleRunes))
	c.mu.Lock()
	changed := title != "" && title != c.conversation.Title
	if changed {
		c.conversation.Title = title
	}
	conversation := c.conversation
	c.mu.Unlock()
	if changed {
		c.save(func(ctx context.Context) error { return c.sessions.note(ctx, conversation) })
	}
}

// finishTurn follows a result. Requests of that turn are over, and so are its
// pictures: the provider had them.
func (c *HostSession) finishTurn(seen chattransport.Observation) {
	turn := string(seen.Turn)
	if turn == "" {
		turn = seen.Event.TurnID
	}
	c.mu.Lock()
	mine := turn != "" && c.turn.ID == turn
	if mine {
		c.turn, c.shownAs = chattransport.Turn{}, ""
	}
	c.mu.Unlock()
	if !mine {
		return
	}
	c.questionTurnEnded(turn, seen.Event.IsError)
	c.withdraw(func(o chattransport.Observation) bool { return string(o.Turn) == turn })
	c.dropPictures()
}

// dropPictures removes the pictures of messages that are over: the one that had
// the turn, and those that were added to it.
func (c *HostSession) dropPictures() {
	// The pictures of a message are bound before it is saved. One that is being
	// accepted now is not over; the next turn looks again.
	if !c.adding.TryLock() {
		return
	}
	defer c.adding.Unlock()
	c.mu.Lock()
	none := len(c.pictures) == 0
	c.mu.Unlock()
	if none {
		return
	}
	ctx, cancel := saveContext(context.Background())
	defer cancel()
	open, err := c.queue.Open(ctx)
	if err != nil {
		return // the next host removes them
	}
	var names, used []string
	c.mu.Lock()
	for message, pictures := range c.pictures {
		if slices.ContainsFunc(open, func(m hostlog.QueuedMessage) bool { return m.ID == message }) {
			used = append(used, pictures...)
		} else {
			names = append(names, pictures...)
			delete(c.pictures, message)
		}
	}
	c.mu.Unlock()
	// A message that is sent again has the pictures of the first one.
	names = slices.DeleteFunc(names, func(name string) bool { return slices.Contains(used, name) })
	if len(names) > 0 {
		c.fail(c.sessions.pictures.Remove(c.id, names...))
	}
}

// processEnded settles what ended with a provider process. why is what the
// provider said last, or empty.
func (c *HostSession) processEnded(generation uint64, why string) {
	c.turns.endCalls(func(allowedCall) bool { return true })
	settled := c.save(func(ctx context.Context) error { return c.outbox.Ended(ctx, generation) })
	settled = c.interruptTurn(generation, "") && settled
	c.dropQuestion(func(q *providerQuestion) bool { return !q.turnOver })
	c.mu.Lock()
	refused := c.unproven == generation && generation != 0 && !c.closing.Load() && c.ctx.Err() == nil
	for id, ask := range c.asks {
		if ask.Seen.Generation <= generation {
			delete(c.asks, id)
		}
	}
	c.mu.Unlock()
	settled = c.save(func(ctx context.Context) error {
		_, err := c.sessions.Decisions().ProcessEnded(ctx, c.id, generation)
		return err
	}) && settled
	if !settled {
		return // the next host finds the process open and settles it then
	}
	state, reason := hostlog.CheckpointEnded, ""
	if refused {
		state, reason = hostlog.CheckpointRefused, "The provider ended before it showed that it continued the conversation."
		if why = c.reason(why); why != "" {
			reason += " It said: " + why
		}
	}
	c.save(func(ctx context.Context) error { return c.sessions.mark(ctx, c.id, generation, state, reason) })
}

// ask puts a request of the provider to the owner. One that cannot be recorded
// is turned down, with the reason, because nobody could answer it.
func (c *HostSession) ask(seen chattransport.Observation) {
	ctx, cancel := saveContext(context.Background())
	defer cancel()
	decision, err := c.sessions.Decisions().Masking(c.outbox.mask).AskProvider(ctx, c.id, "", seen)
	if errors.Is(err, hostlog.ErrDecisionEnded) {
		return // its process is gone
	}
	if err != nil {
		c.fail(fmt.Errorf("a request of the provider could not be recorded and was refused: %w", err))
		c.publish()
		// The driver may need its stream read while it takes the answer.
		go func() {
			_ = c.driver.Decide(c.ctx, *seen.Ask, chattransport.Decision{Message: "Marshal could not record this request, so it was not put to the owner."})
		}()
		return
	}
	if decision.State != hostlog.DecisionOpen {
		return
	}
	c.mu.Lock()
	c.asks[decision.ID] = HostAsk{Decision: decision, Seen: seen}
	c.mu.Unlock()
	if len(seen.Questions) > 0 && c.asked(seen, decision.ID) {
		c.mu.Lock()
		if ask, waits := c.asks[decision.ID]; waits && c.question != nil && c.question.decision == decision.ID {
			ask.onCard = true
			c.asks[decision.ID] = ask
		}
		c.mu.Unlock()
	}
	c.publish()
}

// withdraw takes back requests that nobody has answered.
func (c *HostSession) withdraw(over func(chattransport.Observation) bool) {
	var ids []string
	c.mu.Lock()
	for id, ask := range c.asks {
		if over(ask.Seen) {
			ids = append(ids, id)
			delete(c.asks, id)
		}
	}
	c.mu.Unlock()
	c.dropQuestion(func(q *providerQuestion) bool { return slices.Contains(ids, q.decision) })
	for _, id := range ids {
		c.save(func(ctx context.Context) error {
			_, err := c.sessions.Decisions().Withdraw(ctx, id)
			if errors.Is(err, hostlog.ErrDecisionAnswered) || errors.Is(err, hostlog.ErrDecisionEnded) || errors.Is(err, hostlog.ErrDecisionWithdrawn) {
				return nil
			}
			return err
		})
	}
}

// Decide records the owner's answer and gives it to the provider, once. ctx
// carries the owner's identity. It works in a draining host too. After an error
// from the provider the answer is not given again.
func (c *HostSession) Decide(ctx context.Context, answer HostAnswer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := c.sessions.runtime.decisionOwner(ctx); err != nil {
		return err
	}
	// The answer must not get lost between the record and the provider.
	ctx, cancel := saveContext(ctx)
	defer cancel()
	c.mu.Lock()
	ask, waits := c.asks[answer.ID]
	c.mu.Unlock()
	if !waits {
		return c.whyNotWaiting(ctx, answer.ID)
	}
	questions := ask.Seen.Questions
	kept := answer.Message
	if len(questions) > 0 && answer.Allow {
		if err := chattransport.CheckAnswers(questions, answer.Answers); err != nil {
			return err
		}
		kept = "" // an answer can be a secret, and the provider has it
	}
	choice := SessionDecisionDeny
	if answer.Allow {
		choice = SessionDecisionAllow
	}
	if answer.Surface == "" {
		answer.Surface = "terminal"
	}
	if _, err := c.sessions.Decisions().Masking(c.outbox.mask).Answer(ctx, SessionDecisionAnswer{
		ID: answer.ID, Shown: ask.Decision.DecisionBinding, Choice: choice, Message: kept, Surface: answer.Surface,
	}); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.asks, answer.ID)
	c.mu.Unlock()
	defer c.publish()
	if answer.Allow && len(questions) == 0 {
		c.turns.allow(ask.Seen)
	}
	var err error
	if len(questions) > 0 && answer.Allow {
		err = chattransport.AnswerQuestions(c.ctx, c.driver, *ask.Seen.Ask, answer.Answers)
	} else {
		decision := chattransport.Decision{Allow: answer.Allow, Message: answer.Message}
		if !answer.Allow && answer.Message != marshal.RootCommandRefusal {
			decision.Words = chattransport.OwnerWords(answer.Message)
		}
		err = c.driver.Decide(c.ctx, *ask.Seen.Ask, decision)
	}
	return c.outbox.maskError(err)
}

func (c *HostSession) whyNotWaiting(ctx context.Context, id string) error {
	d, err := c.sessions.Decisions().log.Get(ctx, id)
	switch {
	case err != nil:
		return err
	case d.Session != c.id:
		return hostlog.ErrNoDecision
	case d.State == hostlog.DecisionAnswered:
		return hostlog.ErrDecisionAnswered
	case d.State == hostlog.DecisionWithdrawn:
		return hostlog.ErrDecisionWithdrawn
	}
	return hostlog.ErrDecisionEnded
}

// cutOff closes the turn that runs now, because the work mode
// changed to mode and the provider is ended for it. It returns the ID of the
// turn in the transcript, or empty when no answer to the owner was cut. The
// caller ends the conversation next.
//
// It is recorded before the provider ends: what a dying process still says must
// not turn an unfinished answer into a finished one.
func (c *HostSession) cutOff(mode string) (shownAs string) {
	c.closing.Store(true) // nothing more is sent
	c.mu.Lock()
	turn, shown, generation := c.turn, c.turn, c.conversation.Generation
	shown.ID = c.shownAs
	c.mu.Unlock()
	if turn.ID == "" {
		return ""
	}
	cut := false
	c.save(func(ctx context.Context) error {
		records, err := c.transcript.CutTurn(ctx, generation, shown, mode)
		cut = cut || len(records) > 0
		if errors.Is(err, ErrTranscriptTurn) {
			return nil // it has just ended by itself
		}
		return err
	})
	if !cut || !turn.Owner {
		return ""
	}
	c.save(func(ctx context.Context) error {
		return c.outbox.Cut(ctx, turn.ID, "The answer was cut off by the change to "+mode+".")
	})
	return shown.ID
}

// stop ends the provider and waits until everything about it is saved.
func (c *HostSession) stop() error {
	c.closing.Store(true)
	err := c.driver.Close()
	<-c.observed
	c.cancel()
	<-c.pumped
	return c.outbox.maskError(err)
}

// hostSessionError gives an error of a conversation the kind that a client
// understands.
func hostSessionError(err error) error {
	for _, known := range []struct {
		kind   error
		causes []error
	}{
		{model.ErrInvalid, []error{hostlog.ErrInvalid, hostlog.ErrDecisionChoice, chattransport.ErrBadAnswer}},
		{model.ErrNotFound, []error{hostlog.ErrNoMessage, hostlog.ErrNoDecision, hostlog.ErrNoSession}},
		{model.ErrConflict, []error{
			hostlog.ErrQueueFull, hostlog.ErrQueueChanged, hostlog.ErrMessageConflict, hostlog.ErrMessageState, hostlog.ErrMessageBusy,
			hostlog.ErrMessageHeld, hostlog.ErrDecisionForeign, hostlog.ErrDecisionStale, hostlog.ErrDecisionAnswered,
			hostlog.ErrDecisionWithdrawn, hostlog.ErrDecisionEnded, hostlog.ErrDecisionConflict, chattransport.ErrNotPending,
		}},
		{model.ErrUnavailable, []error{os.ErrClosed, hostlog.ErrFull, hostlog.ErrNoSpace, chattransport.ErrUnsupported, chattransport.ErrNotRunning, chattransport.ErrDriverClosed}},
	} {
		if errors.Is(err, known.kind) {
			return err
		}
		for _, cause := range known.causes {
			if errors.Is(err, cause) {
				return fmt.Errorf("%w: %w", known.kind, err)
			}
		}
	}
	return err
}
