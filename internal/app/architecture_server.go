package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Zen1th53/marshal/internal/architecturereview"
	"github.com/Zen1th53/marshal/internal/architectureworkspace"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/projectcontext"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

// ArchitectureReviewSession owns a local view and its read-only model turns.
// It never starts a worker or grants plan or execution authority.
type ArchitectureReviewSession struct {
	URL  string
	Done <-chan struct{}
	// ReadOnly is true for a session that shows the accepted architecture
	// and cannot approve.
	ReadOnly bool
	close    func() error
	// SourceContractDigest lets the workspace reopen when a new project
	// revision replaces a view it already has open.
	SourceContractDigest string
	accept               func(context.Context, *ArchitectureView) (json.RawMessage, error)
	shown                func() ArchitectureView
	requestControl       func() architecturereview.RequestControl
	actOnRequest         func(context.Context, string, string) error
}

// ArchitectureView is what an architecture review shows at one moment (its
// revision, digests and builders) for a bound approval.
type ArchitectureView = architecturereview.AcceptView

// Shown is what the review shows now; ok is false for a session that serves
// no review here.
func (s *ArchitectureReviewSession) Shown() (ArchitectureView, bool) {
	if s == nil || s.shown == nil {
		return ArchitectureView{}, false
	}
	return s.shown(), true
}

func (s *ArchitectureReviewSession) RequestControl() architecturereview.RequestControl {
	if s == nil || s.requestControl == nil {
		return architecturereview.RequestControl{}
	}
	return s.requestControl()
}

func (s *ArchitectureReviewSession) ActOnRequest(ctx context.Context, action, id string) error {
	if s == nil || s.actOnRequest == nil {
		return model.ErrUnavailable
	}
	return s.actOnRequest(ctx, action, id)
}

// Accept invokes the review's approval handler against the current view.
func (s *ArchitectureReviewSession) Accept(ctx context.Context) (json.RawMessage, error) {
	return s.AcceptShown(ctx, nil)
}

// AcceptShown is Accept bound to shown, what the review showed when the
// owner armed it (nil: what it shows now); a review that changed since is
// refused (architecturereview.ErrChangedSinceShown).
func (s *ArchitectureReviewSession) AcceptShown(ctx context.Context, shown *ArchitectureView) (json.RawMessage, error) {
	if s == nil || s.accept == nil {
		return nil, model.ErrUnavailable
	}
	select {
	case <-s.Done:
		return nil, model.ErrUnavailable
	default:
	}
	return s.accept(ctx, shown)
}

// ArchitectureReviewHooks connect the browser's Accept to the workspace.
// BeforeAccept runs inside the acceptance and can refuse it; Accepted
// runs after it was saved; AcceptBlocked is shown on the page.
type ArchitectureReviewHooks struct {
	BeforeAccept  func(context.Context, json.RawMessage) error
	AcceptBlocked func() string
	Accepted      func(json.RawMessage)
	AcceptedFrom  func(json.RawMessage, architecturereview.AcceptSource)
	Changed       func()
	KnownSecrets  func() []string
	BuilderLimits func() map[string]string
	// FrameAncestors lists the origins allowed to frame the review page (the
	// owner's Web Board); nil: none.
	FrameAncestors func() []string
	// Forward hands an owner's request on a contract-built page to the live
	// Marshal chat and waits for its answer. Without it such requests stay
	// closed.
	Forward func(context.Context, ArchitectureRequest) (ArchitectureAnswer, error)
	// Exchanged tells the workspace about a request answered by the Marshal's
	// own model turn (a review not built from a project contract): once when
	// it is sent and once with the answer or the failure, so the Marshal chat
	// and the Board show it. It must not block.
	Exchanged func(ArchitectureExchange)
	// ChatAnswersDrafts, with Forward, sends requests on a page not built from
	// a project contract to the live Marshal chat too, and the page shows the
	// chat's answer: no separate model turn answers them. Set only where the
	// chat has the tool that answers a page request.
	ChatAnswersDrafts bool
	// pendingContract, set with fromContract, reads the newest pending
	// project contract of the launch as a review seed.
	pendingContract func(context.Context) (*contractReviewSeed, error)
	// fromContract, set only by StartArchitectureReviewFromContract, opens
	// the review on the pending project contract itself: no model turn.
	fromContract    *contractReviewSeed
	currentContract bool
	manualGoal      *store.ManualGoalBinding
	manualReview    bool
	inspectSaved    string
	// design, set by StartArchitectureReviewForSession, reads the session's
	// design review for the browser; nil when there is no session.
	design func(context.Context) (json.RawMessage, error)
}

// contractReviewSeed is a browser review built from a pending project
// contract: the architecture graph, its display overlay and the contract it
// stands for (architecture.source_contract).
type contractReviewSeed struct {
	Architecture, UI json.RawMessage
	Source           contractReviewSource
}

// contractRequestsClosed answers requests on a review built from a pending
// project contract: no Marshal model turn may run before it is accepted.
var contractRequestsClosed = errors.New("The Marshal can answer requests here once you accept this project summary. To change it now, tell the Marshal in the chat; it will send a new summary.")

// ArchitectureReviewOwnedError is a review another MARSHAL process serves.
// Its link is that process's: the review's key is never written to disk,
// where any process of the same user (the Marshal chat, a host worker) could
// read it and press Accept, so this error cannot carry it.
type ArchitectureReviewOwnedError struct{}

func (e *ArchitectureReviewOwnedError) Error() string {
	return "the architecture review is already open in another MARSHAL window; use the link that window shows"
}
func (e *ArchitectureReviewOwnedError) Unwrap() error { return ErrRuntimeOwned }

// staleArchitectureURL is the file in the review directory where releases
// up to v0.3.8 kept the review's link with its key. It is removed whenever a
// review starts or the lease is taken, so an old key is not left behind.
const staleArchitectureURL = "url.txt"

// removeStaleArchitectureURL deletes an old link file in directory.
func removeStaleArchitectureURL(directory string) error {
	err := os.Remove(filepath.Join(directory, staleArchitectureURL))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *ArchitectureReviewSession) Close() error {
	if s == nil || s.close == nil {
		return nil
	}
	return s.close()
}

func (r *Runtime) StartArchitectureReview(ctx context.Context, provider, goal string) (*ArchitectureReviewSession, error) {
	return r.StartArchitectureReviewForSession(ctx, provider, goal, "", ArchitectureReviewHooks{})
}

// StartArchitectureReviewForSession binds browser model turns to the current
// canonical Goal even before a plan exists. It conveys no acceptance authority.
func (r *Runtime) StartArchitectureReviewForSession(ctx context.Context, provider, goal, sessionID string, hooks ArchitectureReviewHooks) (*ArchitectureReviewSession, error) {
	if r == nil || r.store == nil {
		return nil, model.ErrUnavailable
	}
	// A contract already contains the drawing. Opening it must not require a
	// live goal, installed model or a new model turn.
	if hooks.fromContract != nil {
		hooks.design = r.architectureDesign(sessionID)
		return r.startArchitectureReview(ctx, &MarshalCLI{runtime: r}, goal, hooks)
	}
	service, err := r.MarshalWired(MarshalWiring{Provider: provider, SessionID: sessionID, Approver: func(context.Context, string, string) (string, error) {
		return "", errors.New("architecture view cannot authorize execution")
	}})
	if err != nil {
		return nil, err
	}
	// The review model gets bounded source observation, never recalled facts.
	reviewModel := *service.Model.(*MarshalCLI)
	reviewModel.ProjectContext = r.MarshalArchitectureDiscoveryContext
	hooks.design = r.architectureDesign(sessionID)
	return r.startArchitectureReview(ctx, &reviewModel, goal, hooks)
}

func (r *Runtime) startArchitectureReview(ctx context.Context, cli *MarshalCLI, goal string, hooks ArchitectureReviewHooks) (*ArchitectureReviewSession, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r == nil || cli == nil || r.layout.RuntimeDir != filepath.Join(r.layout.Root, statepath.DirName) {
		return nil, model.ErrPolicyDenied
	}
	if cli.runtime == nil {
		cli.runtime = r
	}
	if cli.ProjectID == "" {
		cli.ProjectID = r.ProjectIdentity()
	}
	if cli.Dir == "" {
		cli.Dir = r.ProjectRoot()
	}
	directory, err := architectureReviewDirectory(r.layout.RuntimeDir)
	if err != nil {
		return nil, err
	}
	// The accepted contract has its own read-only server and state directory.
	// Its lease protects that copy while a pending review keeps its own lease.
	if hooks.currentContract {
		directory = filepath.Join(directory, "current")
		if err := ensureArchitectureDirectory(directory); err != nil {
			return nil, err
		}
	}
	lease, err := acquireArchitectureDirectoryLease(directory)
	if err != nil {
		return nil, err
	}
	leased := false
	defer func() {
		if !leased {
			_ = lease.Close()
		}
	}()
	// The review's link (with its key) lives in this process only: it is
	// handed to the browser and shown to the owner, never written to disk.
	if err := removeStaleArchitectureURL(directory); err != nil {
		return nil, err
	}
	if hooks.manualGoal != nil {
		directory = filepath.Join(directory, manualArchitectureKey(*hooks.manualGoal))
		if err := ensureArchitectureDirectory(directory); err != nil {
			return nil, err
		}
	}
	config := architecturereview.Config{Project: r.ProjectIdentity(), ArchitectureID: "architecture-" + r.ProjectIdentity(), StateDir: directory}
	config.ReadOnly = hooks.currentContract || hooks.inspectSaved != ""
	r.configureArchitectureHistory(&config)
	config.WorkspaceEvidence = r.architectureReviewEvidence
	config.KnownSecrets = hooks.KnownSecrets
	config.Builders = r.architectureBuilders()
	config.BuilderLimits = hooks.BuilderLimits
	config.FrameAncestors = hooks.FrameAncestors
	config.CodeRoot = r.ProjectRoot()
	language, err := r.ApprovedMarshalLanguage()
	if err != nil {
		return nil, err
	}
	config.Language = language
	file := filepath.Join(directory, "state.json")
	seed := hooks.fromContract
	if seed != nil {
		config.UI = seed.UI
		if err := replaceSupersededContractReview(directory, seed); err != nil {
			return nil, err
		}
		config.InitialRevision, err = nextContractReviewRevision(directory)
		if err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(file)
	if err == nil {
		if goal != "" && hooks.manualGoal == nil {
			return nil, errors.New("architecture already exists; submit a selected change request in its browser view")
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return nil, model.ErrPolicyDenied
		}
		data, err := readArchitecturePrivateFile(directory, "state.json", architectureContextLimit)
		if err != nil {
			return nil, err
		}
		packet, err := architecturereview.ValidateStoredState(data, config.Project)
		if err != nil {
			return nil, err
		}
		if hooks.inspectSaved != "" {
			if fmt.Sprintf("saved:%x", sha256.Sum256(packet)) != hooks.inspectSaved {
				return nil, model.ErrConflict
			}
			config.InspectSaved = true
		}
		if hooks.manualReview && hooks.inspectSaved == "" {
			var saved struct {
				Status string `json:"status"`
			}
			if err := json.Unmarshal(packet, &saved); err != nil {
				return nil, err
			}
			config.ReadOnly = saved.Status == "accepted"
			config.InspectSaved = config.ReadOnly
		}
		var state struct {
			ArchitectureID string `json:"architecture_id"`
			Language       string `json:"language"`
		}
		if err = json.Unmarshal(data, &state); err != nil {
			return nil, err
		}
		config.ArchitectureID = state.ArchitectureID
		if state.Language == language {
			config.UI = nil
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	} else if hooks.inspectSaved != "" {
		return nil, model.ErrNotFound
	} else if seed != nil {
		config.Proposal = seed.Architecture
		config.Layouts, err = architecturereview.GenericLayouts(config.Proposal)
		if err != nil {
			return nil, err
		}
	} else {
		if goal == "" {
			goal = "Derive the current imported project's architecture from its observed purpose, tracked code and interfaces. Cite evidence for every existing component and connection. Identify unknown facts explicitly; do not guess topology or implementation. Prepare the browser draft for the owner to review."
		}
		config.Proposal, err = cli.DraftArchitecture(ctx, goal+"\nOwner-approved language: "+language)
		if err != nil {
			return nil, err
		}
		config.Layouts, err = architecturereview.GenericLayouts(config.Proposal)
		if err != nil {
			return nil, err
		}
	}
	config.AllowUntranslatedUI = seed == nil
	serverCtx, cancel := context.WithCancel(ctx)
	config.Context = serverCtx
	if isExtremeBuild && !config.ReadOnly {
		if project, err := r.store.Project(serverCtx); err == nil {
			config.AutoDeliveryBranch = project.DefaultBranch
		}
	}
	config.Manual = func() bool {
		manual, err := r.ManualWorkMode(serverCtx)
		return err == nil && manual
	}
	if hooks.BeforeAccept != nil {
		config.OnApprove = func(raw json.RawMessage) error { return hooks.BeforeAccept(serverCtx, raw) }
	}
	config.AcceptBlocked = hooks.AcceptBlocked
	config.Withdrawn = r.cachedWithdrawnNote(serverCtx)
	config.OnAccepted = hooks.Accepted
	config.OnAcceptedFrom = hooks.AcceptedFrom
	config.OnChange = hooks.Changed
	config.Design = hooks.design
	var turns sync.WaitGroup
	var mu sync.Mutex
	closed := false
	config.Feedback = func(turnCtx context.Context, envelope json.RawMessage) (json.RawMessage, error) {
		mu.Lock()
		if closed {
			mu.Unlock()
			return nil, context.Canceled
		}
		turns.Add(1)
		mu.Unlock()
		defer turns.Done()
		if hooks.manualGoal != nil {
			if err := r.store.CheckManualGoal(turnCtx, r.ProjectID(), *hooks.manualGoal); err != nil {
				return nil, err
			}
		}
		var input map[string]json.RawMessage
		if err := json.Unmarshal(envelope, &input); err != nil {
			return nil, err
		}
		input["language"], _ = json.Marshal(language)
		encoded, marshalErr := json.Marshal(input)
		if marshalErr != nil {
			return nil, marshalErr
		}
		envelope = encoded
		exchange := architectureExchangeFor(envelope)
		if hooks.Exchanged != nil {
			hooks.Exchanged(exchange)
		}
		response, err := cli.ArchitectureFeedback(turnCtx, envelope)
		if err == nil && cli.MarshalConversationID() == "" {
			err = errors.New("architecture model returned no provider session receipt")
		}
		var result map[string]json.RawMessage
		if err == nil {
			err = json.Unmarshal(response, &result)
		}
		if hooks.Exchanged != nil {
			done := exchange
			if err != nil {
				done.Status, done.Error = "failed", err.Error()
			} else {
				_ = json.Unmarshal(result["status"], &done.Status)
				_ = json.Unmarshal(result["reply"], &done.Reply)
			}
			hooks.Exchanged(done)
		}
		if err != nil {
			return nil, err
		}
		result["provider"], _ = json.Marshal(cli.Provider)
		result["session_id"], _ = json.Marshal(cli.MarshalConversationID())
		return json.Marshal(result)
	}
	config.Localize = func(ctx context.Context, language string, architecture json.RawMessage) (json.RawMessage, error) {
		mu.Lock()
		if closed {
			mu.Unlock()
			return nil, context.Canceled
		}
		turns.Add(1)
		mu.Unlock()
		defer turns.Done()
		turnCtx, turnCancel := context.WithTimeout(ctx, 600*time.Second)
		defer turnCancel()
		return cli.GenerateArchitectureUI(turnCtx, language, architecture)
	}
	if seed != nil && (hooks.Forward == nil || hooks.pendingContract == nil) {
		config.Feedback = func(context.Context, json.RawMessage) (json.RawMessage, error) { return nil, contractRequestsClosed }
		config.Localize = func(context.Context, string, json.RawMessage) (json.RawMessage, error) {
			return nil, contractRequestsClosed
		}
	} else if seed != nil {
		// The owner's selected request goes to the live Marshal chat; a change
		// comes back as the revised pending contract. No hidden model turn runs.
		forward := contractFeedback(hooks.Forward, hooks.pendingContract)
		config.Feedback = func(turnCtx context.Context, envelope json.RawMessage) (json.RawMessage, error) {
			mu.Lock()
			if closed {
				mu.Unlock()
				return nil, context.Canceled
			}
			turns.Add(1)
			mu.Unlock()
			defer turns.Done()
			return forward(turnCtx, envelope)
		}
		config.Localize = func(_ context.Context, language string, architecture json.RawMessage) (json.RawMessage, error) {
			return contractUIFor(architecture, language)
		}
	} else if hooks.Forward != nil && hooks.ChatAnswersDrafts {
		// Issue #559: the owner's request reaches the live Marshal chat with
		// its exact selection, and the chat's own answer is what the page
		// shows. The Localize model turn (display text only) is unchanged.
		forward := draftedChatFeedback(hooks.Forward)
		config.Feedback = func(turnCtx context.Context, envelope json.RawMessage) (json.RawMessage, error) {
			mu.Lock()
			if closed {
				mu.Unlock()
				return nil, context.Canceled
			}
			turns.Add(1)
			mu.Unlock()
			defer turns.Done()
			if hooks.manualGoal != nil {
				if err := r.store.CheckManualGoal(turnCtx, r.ProjectID(), *hooks.manualGoal); err != nil {
					return nil, err
				}
			}
			return forward(turnCtx, envelope)
		}
	}
	if hooks.manualGoal != nil && hooks.inspectSaved == "" {
		if err := r.store.CheckManualGoal(ctx, r.ProjectID(), *hooks.manualGoal); err != nil {
			cancel()
			return nil, err
		}
	}
	review, err := architecturereview.New(config)
	if err != nil {
		cancel()
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		return nil, err
	}
	secret := make([]byte, 32)
	if _, err = rand.Read(secret); err != nil {
		cancel()
		listener.Close()
		return nil, err
	}
	token := hex.EncodeToString(secret)
	url := "http://" + listener.Addr().String() + "/?token=" + token
	// Handlers still running when Close returns would keep writing review
	// state, so each request is counted with the model turns that Close joins.
	reviewHandler := review.Handler(token)
	tracked := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		if closed {
			mu.Unlock()
			http.Error(w, "architecture review is closed", http.StatusServiceUnavailable)
			return
		}
		turns.Add(1)
		mu.Unlock()
		defer turns.Done()
		reviewHandler.ServeHTTP(w, req)
	})
	server := &http.Server{Handler: tracked, ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context { return serverCtx }}
	done := make(chan struct{})
	session := &ArchitectureReviewSession{URL: url, Done: done, ReadOnly: config.ReadOnly}
	session.accept = func(ctx context.Context, shown *ArchitectureView) (json.RawMessage, error) {
		mu.Lock()
		if closed {
			mu.Unlock()
			return nil, model.ErrUnavailable
		}
		turns.Add(1)
		mu.Unlock()
		defer turns.Done()
		return review.AcceptShown(ctx, shown)
	}
	session.shown = review.Shown
	session.requestControl = review.RequestControl
	session.actOnRequest = func(ctx context.Context, action, id string) error {
		mu.Lock()
		if closed {
			mu.Unlock()
			return model.ErrUnavailable
		}
		turns.Add(1)
		mu.Unlock()
		defer turns.Done()
		return review.ActOnRequest(ctx, action, id)
	}
	if seed != nil {
		session.SourceContractDigest = seed.Source.Digest
	}
	var once sync.Once
	var closeErr error
	session.close = func() error {
		once.Do(func() {
			mu.Lock()
			closed = true
			cancel()
			mu.Unlock()
			closeErr = server.Close()
			_ = listener.Close()
			turns.Wait()
			review.Wait()
			_ = lease.Close()
			close(done)
		})
		return closeErr
	}
	go func() { _ = server.Serve(listener); _ = session.Close() }()
	go func() { <-serverCtx.Done(); _ = session.Close() }()
	leased = true
	return session, nil
}

func (r *Runtime) architectureReviewEvidence(ctx context.Context, contract projectcontext.Contract) ([]architectureworkspace.Finding, architectureworkspace.Records, string) {
	records, err := r.store.ReadArchitectureWorkspace(ctx, r.ProjectID())
	observations, notice := r.architectureReviewConformance(ctx, contract)
	if err != nil {
		notice = "Stored architecture findings unavailable. " + notice
	}
	return observations, records, notice
}

// AcquireArchitectureReviewLease prevents two browser servers from replacing
// each other's canonical revision. The kernel releases the lease after a crash.
func (r *Runtime) AcquireArchitectureReviewLease() (*os.File, error) {
	if r == nil || !filepath.IsAbs(r.layout.Root) || r.layout.RuntimeDir != filepath.Join(r.layout.Root, statepath.DirName) {
		return nil, model.ErrPolicyDenied
	}
	directory, err := architectureReviewDirectory(r.layout.RuntimeDir)
	if err != nil {
		return nil, err
	}
	return acquireArchitectureDirectoryLease(directory)
}

func acquireArchitectureDirectoryLease(directory string) (*os.File, error) {
	path := filepath.Join(directory, "runtime-owner.lock")
	if info, err := os.Lstat(path); err == nil && (!info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0) {
		return nil, model.ErrPolicyDenied
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	lease, err := acquireRuntimeOwner(directory)
	if errors.Is(err, ErrRuntimeOwned) {
		return nil, &ArchitectureReviewOwnedError{}
	}
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	opened, statErr := lease.Stat()
	if err != nil || statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || !os.SameFile(info, opened) {
		_ = lease.Close()
		return nil, model.ErrPolicyDenied
	}
	return lease, nil
}

func architectureReviewDirectory(state string) (string, error) {
	for _, path := range []string{state, filepath.Join(state, "architecture"), filepath.Join(state, "architecture", "review")} {
		if err := ensureArchitectureDirectory(path); err != nil {
			return "", err
		}
	}
	return filepath.Join(state, "architecture", "review"), nil
}

func ensureArchitectureDirectory(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
			return err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return model.ErrPolicyDenied
	}
	return nil
}

// ApprovedMarshalLanguage reads only the owner's saved intake preference.
// English is used for an absent or blank choice; process locale is irrelevant.
func (r *Runtime) ApprovedMarshalLanguage() (string, error) {
	if r == nil || r.layout.RuntimeDir != filepath.Join(r.layout.Root, statepath.DirName) {
		return "", model.ErrPolicyDenied
	}
	data, err := readArchitecturePrivateFile(r.layout.RuntimeDir, "marshal-intake.json", 4096)
	if os.IsNotExist(err) {
		return "English", nil
	}
	if err != nil {
		return "", err
	}
	if _, err = architecturereview.CanonicalDigest(data); err != nil {
		return "", err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		return "", err
	}
	if raw, present := fields["language"]; present && string(raw) == "null" {
		return "", errors.New("saved Marshal language must be a string")
	}
	var intake struct {
		Language    string `json:"language"`
		EarlierWork string `json:"earlier_work"`
	}
	if err = json.Unmarshal(data, &intake); err != nil {
		return "", err
	}
	language := strings.TrimSpace(intake.Language)
	if language == "" {
		return "English", nil
	}
	if len(language) > 100 || strings.ContainsFunc(language, unicode.IsControl) {
		return "", errors.New("saved Marshal language is invalid")
	}
	return language, nil
}

func readArchitecturePrivateFile(directory, name string, limit int64) ([]byte, error) {
	info, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0077 != 0 {
		return nil, model.ErrPolicyDenied
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return nil, model.ErrPolicyDenied
	}
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 {
		return nil, model.ErrPolicyDenied
	}
	if before.Size() > limit {
		return nil, fmt.Errorf("%w: %s is %d KB, limit %d KB", architecturereview.ErrStateTooLarge, name, before.Size()/1000, limit/1000)
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(before, actual) {
		return nil, model.ErrPolicyDenied
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	after, err := root.Lstat(name)
	if err != nil || !os.SameFile(before, after) || !after.Mode().IsRegular() || after.Mode().Perm()&0077 != 0 || !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() || len(data) > int(limit) {
		return nil, model.ErrPolicyDenied
	}
	return data, nil
}

// cachedWithdrawnNote is WithdrawnReviewNote for a review page, read at
// most every few seconds per contract: the page asks on each refresh.
func (r *Runtime) cachedWithdrawnNote(ctx context.Context) func(string, int64, string) string {
	var mu sync.Mutex
	var key, note string
	var at time.Time
	return func(id string, revision int64, digest string) string {
		mu.Lock()
		defer mu.Unlock()
		k := fmt.Sprintf("%s\x00%d\x00%s", id, revision, digest)
		if k == key && time.Since(at) < 3*time.Second {
			return note
		}
		read, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		n, err := r.WithdrawnReviewNote(read, id, revision, digest)
		if err != nil {
			// A failed read never invents a withdrawal; the Accept itself
			// still checks the contract.
			n = ""
		}
		key, note, at = k, n, time.Now()
		return note
	}
}
