package webboard

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/store"
)

type Target struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}
type SettingPayload struct {
	Key        string `json:"key,omitempty"`
	Value      string `json:"value,omitempty"`
	Enabled    *bool  `json:"enabled,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Provider   string `json:"provider,omitempty"`
	Model      string `json:"model,omitempty"`
	ApprovalID string `json:"approvalId,omitempty"`
	Text       string `json:"text,omitempty"`
	// Memory ops only (memory/confirm, memory/edit, memory/reject,
	// memory/tombstone): the record's compare-and-set and the new content.
	MemoryRevision int64  `json:"memoryRevision,omitempty"`
	MemoryDigest   string `json:"memoryDigest,omitempty"`
	Category       string `json:"category,omitempty"`
	Title          string `json:"title,omitempty"`
	Body           string `json:"body,omitempty"`
}
type Confirmation struct {
	Digest   string `json:"digest"`
	Nonce    string `json:"nonce"`
	Revision int64  `json:"revision"`
	Expires  int64  `json:"expires"`
	Provider string `json:"provider,omitempty"`
}
type Command struct {
	RequestID    string         `json:"requestId"`
	Target       Target         `json:"target"`
	Op           string         `json:"op"`
	ProjectID    string         `json:"projectId"`
	RunID        string         `json:"runId,omitempty"`
	Revision     int64          `json:"revision"`
	AttemptID    string         `json:"attemptId,omitempty"`
	Payload      SettingPayload `json:"payload"`
	Confirmation *Confirmation  `json:"confirmation,omitempty"`
	Preview      bool           `json:"preview,omitempty"`
}
type SettingCapability struct {
	Warning         string   `json:"warning,omitempty"`
	TaskID          string   `json:"taskId,omitempty"`
	Worker          string   `json:"worker,omitempty"`
	Op              string   `json:"op"`
	Target          Target   `json:"target"`
	Revision        int64    `json:"revision"`
	Token           string   `json:"token"`
	Values          []string `json:"values,omitempty"`
	RunID           string   `json:"runId,omitempty"`
	AttemptID       string   `json:"attemptId,omitempty"`
	ApprovalID      string   `json:"approvalId,omitempty"`
	MarshalProvider string   `json:"-"`
	// About says what an earlier session's source is, when that is known.
	About *SessionsAbout `json:"about,omitempty"`
}

// SessionsAbout is the engine that has earlier sessions of this project, how
// many there are and when the last one was used. What is not known is left out.
type SessionsAbout struct {
	Provider string     `json:"provider"`
	Sessions int        `json:"sessions,omitempty"`
	Last     *time.Time `json:"last,omitempty"`
}

type SettingsState struct {
	Console         *ConsoleSettings `json:"console,omitempty"`
	consolePath     string
	projectRevision int64
	ProjectID       string              `json:"projectId"`
	Fence           string              `json:"-"`
	Capabilities    []SettingCapability `json:"capabilities"`
}
type SettingsConfig struct {
	Source        func() SettingsState
	SourceContext func(context.Context) SettingsState
	// Revision, when set, changes whenever what Source reads may have
	// changed (a store write, a repaint). Passive frames reuse the last
	// read while it holds (frame_settings.go); action admission always
	// reads Source.
	Revision               func() uint64
	Store                  *store.Store
	CurrentStore           func() *store.Store
	journals               map[string]settingsJournal
	Session                string
	Reconcile              func(context.Context)
	ManualArchitectureLink func(store.WebReceipt) string
	AuditContinue          func(context.Context) error
}
type settingsPointer struct{ atomic.Pointer[SettingsConfig] }

// revision is c.Revision(); tracked is false without one.
func (c *SettingsConfig) revision() (rev uint64, tracked bool) {
	if c == nil || c.Revision == nil {
		return 0, false
	}
	return c.Revision(), true
}

func (c *SettingsConfig) readState(ctx context.Context) SettingsState {
	if c.SourceContext != nil {
		return c.SourceContext(ctx)
	}
	return c.Source()
}

type settingsWaitKey struct{}

// A frame is painted again soon, so a slow read of the settings is cut short.
// An owner's change waits for it: on a busy disk the actions that were cut off
// would look as if the change was no longer offered.
const (
	readSettingsWait   = 250 * time.Millisecond * raceSlowdown
	changeSettingsWait = 3 * time.Second
)

// SettingsReadWait is how long a SettingsConfig.SourceContext may take under ctx.
func SettingsReadWait(ctx context.Context) time.Duration {
	if wait, ok := ctx.Value(settingsWaitKey{}).(time.Duration); ok {
		return wait
	}
	return readSettingsWait
}

// Admission tracks the session fence separately from the last store that
// could have run Console work. Keep that store across failed recoveries
// and further replacements until its pending outcomes are resolved.
type settingsJournal struct {
	current, console *store.Store
}

// journal is called under admission so a target switch cannot replace its store.
func (c *SettingsConfig) journal(ctx context.Context, project string) (*store.Store, error) {
	st := c.Store
	if c.CurrentStore != nil {
		st = c.CurrentStore()
	}
	if st == nil {
		return nil, errors.New("settings store unavailable")
	}
	j := c.journals[project]
	if j.current != st {
		if err := st.FenceWebSettings(ctx, project, c.Session); err != nil {
			return nil, err
		}
		if c.journals == nil {
			c.journals = map[string]settingsJournal{}
		}
		j.current = st
		if j.console == nil {
			j.console = st
		}
		c.journals[project] = j
	}
	return st, nil
}

// Called under admission after journal, for a Console command or a receipt
// lookup. A receipt ID alone carries no authority to identify the operation.
func (c *SettingsConfig) recoverConsole(ctx context.Context, project, receiptID string) error {
	j := c.journals[project]
	if j.console == j.current {
		return nil
	}
	if receiptID != "" {
		pending, err := j.current.PendingConsoleRequest(ctx, project, "owner", receiptID, c.Session)
		if err != nil || !pending {
			return err
		}
	}
	if err := j.current.RecoverConsoleJournal(ctx, project, c.Session, j.console); err != nil {
		return err
	}
	j.console = j.current
	c.journals[project] = j
	return nil
}

// ConfigureSettings enables only operations supplied by the ready settings writer.
func (s *Server) ConfigureSettings(c SettingsConfig) error {
	if c.Store == nil || (c.Source == nil && c.SourceContext == nil) {
		return errors.New("settings writer unavailable")
	}
	session, err := randomToken(32)
	if err != nil {
		return err
	}
	c.Session = session
	state := c.readState(s.ctx)
	if state.consolePath != "" {
		state.attachConsole(readConsoleSettings(state.consolePath), s.sink != nil)
	}
	if _, err = c.journal(s.ctx, state.ProjectID); err != nil {
		return err
	}
	s.actMu.Lock()
	defer s.actMu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	s.settingsReadMu.Lock()
	s.settingsRead = &frameSettingsRead{config: &c, state: &state}
	s.settings.Store(&c)
	s.settingsReadMu.Unlock()
	s.invalidateFrame()
	return nil
}

// SettingsEpoch conceals the workspace session identity while binding its generation.
func SettingsEpoch(fence string) string {
	sum := sha256.Sum256([]byte(fence))
	return hex.EncodeToString(sum[:])
}

// LockSettingsTarget serializes trusted workspace target changes with admission.
// Release it before waiting for the input loop or starting external work.
func (s *Server) LockSettingsTarget() func() {
	s.actMu.Lock()
	return func() {
		s.settingsGeneration++
		s.spend()
		s.actMu.Unlock()
	}
}

type commandClaims struct {
	ConsoleRevision                               int64 `json:",omitempty"`
	Project, Fence, Auth, Op                      string
	Target                                        Target
	Revision                                      int64
	Nonce                                         string
	Expires                                       int64
	RunID, AttemptID, ApprovalID, MarshalProvider string
}

func (s *Server) authIdentity() string {
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	sum := sha256.Sum256([]byte(s.token))
	return hex.EncodeToString(sum[:])
}
func (s *Server) signClaims(c commandClaims) string {
	raw, _ := json.Marshal(c)
	m := hmac.New(sha256.New, s.actKey)
	m.Write(raw)
	return base64.RawURLEncoding.EncodeToString(raw) + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}
func (s *Server) readClaims(token string) (commandClaims, bool) {
	var c commandClaims
	body, sig, ok := strings.Cut(token, ".")
	if !ok {
		return c, false
	}
	raw, e := base64.RawURLEncoding.DecodeString(body)
	if e != nil {
		return c, false
	}
	actual, e := base64.RawURLEncoding.DecodeString(sig)
	if e != nil {
		return c, false
	}
	m := hmac.New(sha256.New, s.actKey)
	m.Write(raw)
	if !hmac.Equal(actual, m.Sum(nil)) || json.Unmarshal(raw, &c) != nil {
		return c, false
	}
	return c, true
}
func (s *Server) mintSettingsFrame(state SettingsState) *SettingsState {
	state.Capabilities = slices.Clone(state.Capabilities)
	auth := s.authIdentity()
	now := time.Now()
	s.settingsTokMu.Lock()
	defer s.settingsTokMu.Unlock()
	if s.settingsTokens == nil {
		s.settingsTokens = map[string]cachedSettingsToken{}
	}
	for key, t := range s.settingsTokens {
		if t.expires <= now.Unix() {
			delete(s.settingsTokens, key)
		}
	}
	for n := range state.Capabilities {
		cap := &state.Capabilities[n]
		// Reuse an unspent token for the same binding while it has at least a
		// minute left, so an idle Board's frame (and its stream) stays stable.
		key := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%v\x00%v", state.ProjectID, SettingsEpoch(state.Fence), auth, cap.Op, cap.Target, fmt.Sprint(cap.Revision, "|", cap.RunID, "|", cap.AttemptID, "|", cap.ApprovalID, "|", cap.MarshalProvider))
		var consoleRevision int64
		if cap.Op == "settings/set" && cap.Target.ID == settingscatalog.ConsolePreferenceKey && state.Console != nil {
			consoleRevision = state.Console.Revision
			key += fmt.Sprintf("|%d", consoleRevision)
		}
		if t, ok := s.settingsTokens[key]; ok && t.expires-now.Unix() >= 60 {
			cap.Token = t.token
			continue
		}
		nonce, err := randomToken(16)
		if err != nil {
			return nil
		}
		expires := now.Add(2 * time.Minute).Unix()
		cap.Token = s.signClaims(commandClaims{consoleRevision, state.ProjectID, SettingsEpoch(state.Fence), auth, cap.Op, cap.Target, cap.Revision, nonce, expires, cap.RunID, cap.AttemptID, cap.ApprovalID, cap.MarshalProvider})
		s.settingsTokens[key] = cachedSettingsToken{token: cap.Token, nonce: nonce, expires: expires}
	}
	return &state
}

// cachedSettingsToken is a minted settings action token kept until it is
// spent or close to expiry.
type cachedSettingsToken struct {
	token, nonce string
	expires      int64
}

// forgetSettingsToken drops a spent token so the next frame carries a new one.
func (s *Server) forgetSettingsToken(nonce string) {
	s.settingsTokMu.Lock()
	defer s.settingsTokMu.Unlock()
	for key, t := range s.settingsTokens {
		if t.nonce == nonce {
			delete(s.settingsTokens, key)
		}
	}
}
func commandDigest(c Command) string {
	c.Confirmation = nil
	c.Preview = false
	// Request identity and credentials do not describe the requested effect.
	c.RequestID = ""
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// Read capabilities outside actMu. A project switch during the read
// invalidates the snapshot even if the workspace switches back.
func (s *Server) readSettingsAuthority(ctx context.Context, config *SettingsConfig) (SettingsState, uint64) {
	s.actMu.Lock()
	generation := s.settingsGeneration
	s.actMu.Unlock()
	return config.readState(ctx), generation
}

// settingsAuthorityCurrent is called under actMu.
func (s *Server) settingsAuthorityCurrent(config *SettingsConfig, generation uint64) bool {
	return s.ctx.Err() == nil && s.settings.Load() == config && s.settingsGeneration == generation
}

func (s *Server) commandEligible(state SettingsState, c Command, claims commandClaims) bool {
	if state.ProjectID != c.ProjectID || claims.Project != state.ProjectID || claims.Fence != SettingsEpoch(state.Fence) || claims.Auth != s.authIdentity() || claims.Expires <= time.Now().Unix() {
		return false
	}
	if c.Op == "settings/set" && c.Target.ID == settingscatalog.ConsolePreferenceKey {
		_, revision, err := parseConsoleEdit(c.Payload.Value)
		if err != nil || state.Console == nil || revision != state.Console.Revision || revision != claims.ConsoleRevision {
			return false
		}
	}
	if c.Op == "task/stop" {
		// The exact attempt can finish between rendering and clicking Stop.
		// The signed claim still binds it; the registry makes the stop a no-op.
		return claims.Op == c.Op && claims.Target == c.Target && claims.Revision == c.Revision &&
			claims.RunID == c.RunID && claims.AttemptID == c.AttemptID
	}
	for _, cap := range state.Capabilities {
		if cap.Op == c.Op && cap.Target == c.Target && cap.Revision == c.Revision && claims.Op == c.Op && claims.Target == c.Target && claims.Revision == c.Revision && cap.RunID == c.RunID && claims.RunID == c.RunID && cap.AttemptID == c.AttemptID && claims.AttemptID == c.AttemptID && claims.ApprovalID == cap.ApprovalID && claims.MarshalProvider == cap.MarshalProvider && (cap.ApprovalID == "" || cap.ApprovalID == c.Payload.ApprovalID) {
			return true
		}
	}
	return false
}
func validRequestID(id string) bool {
	b, e := hex.DecodeString(id)
	return e == nil && len(b) == 16 && id == strings.ToLower(id)
}

// serveCommand runs only after the shared bounded JSON and browser-origin checks.
func (s *Server) serveCommand(w http.ResponseWriter, q *http.Request, req actRequest) {
	c := req.Command
	if !validRequestID(c.RequestID) || !validCommandTarget(c) || c.Revision < 0 {
		s.refuseAction(w, q, 400, "Invalid settings request.")
		return
	}
	key, value := c.Payload.Key, c.Payload.Value
	if !IsMemoryOp(c.Op) && !memoryFieldsEmpty(c.Payload) {
		s.refuseAction(w, q, 400, "Memory fields belong to memory operations only.")
		return
	}
	switch c.Op {
	case "memory/confirm", "memory/edit", "memory/reject", "memory/tombstone":
		if !validMemoryPayload(c) {
			s.refuseAction(w, q, 400, "Invalid memory payload.")
			return
		}
		// The journal keeps a digest of the owner's text, not the text.
		key = c.Payload.Key
		value = MemoryJournalValue(c.Payload)
	case "architecture/finding.status":
		if !validFindingStatusPayload(c.Payload) {
			s.refuseAction(w, q, 400, "Invalid finding status payload.")
			return
		}
		key = c.Target.ID
		raw, _ := json.Marshal(c.Payload)
		value = string(raw)
	case "architecture/note.add":
		if !memoryFieldsEmpty(c.Payload) || strings.TrimSpace(c.Payload.Text) == "" || len(c.Payload.Text) > 8000 || c.Payload.Key != "" || c.Payload.Value != "" || c.Payload.Enabled != nil || c.Payload.Reason != "" || c.Payload.Provider != "" || c.Payload.Model != "" || c.Payload.ApprovalID != "" {
			s.refuseAction(w, q, 400, "Invalid note payload.")
			return
		}
		key = c.Target.ID
		raw, _ := json.Marshal(c.Payload)
		value = string(raw)
	case "manual/goal", "manual/plan", "manual/architecture", "manual/tasks", "manual/tasks.import", "manual/approve", "manual/use-plan", "manual/build", "manual/build.skip-tests", "manual/build.from-scratch", "manual/review", "manual/accept-unreviewed", "manual/merge", "manual/drop", "manual/check", "manual/close", "task/retry", "task/retry.debug", "task/stop", "task/reassign", "task/skip", "task/accept", "task/return", "task/approve-task", "task/deny-task", "task/model.set", "lane/nudge", "lane/restart", "run/pause", "run/stop", "run/resume", "run/close", "run/stop-workers", "run/amend.deny", "run/chat.send", "run/plan.comment", "run/architecture.comment", "run/goal.intake", "run/goal.amend.propose":
		if !validWorkPayload(c) {
			s.refuseAction(w, q, 400, "Invalid work payload.")
			return
		}
		key = c.Target.ID
		raw, _ := json.Marshal(c.Payload)
		value = string(raw)
	case "team/provider.choose", "team/provider.check", "team/provider.verify", "team/provider.route-around", "team/provider.signin.start", "team/session.import.request", "team/architecture.open", "team/architecture.sync", "team/telemetry.choose", "team/crash-reports.choose", "team/tools.reconnect", "team/update.install", "team/chat.retry", "team/chat.new":
		if !validTeamPayload(c) {
			s.refuseAction(w, q, 400, "Invalid team payload.")
			return
		}
		key = c.Target.ID
		raw, _ := json.Marshal(c.Payload)
		value = string(raw)
	case "settings/set":
		if key == settingscatalog.ConsolePreferenceKey {
			if _, _, err := parseConsoleEdit(value); err != nil || c.Payload != (SettingPayload{Key: key, Value: value}) {
				s.refuseAction(w, q, 400, "Invalid Console preference.")
				return
			}
		}
		if c.Target.Kind != "setting" {
			s.refuseAction(w, q, 400, "Invalid setting target.")
			return
		}
		if key != c.Target.ID || key == "" || c.Payload.Enabled != nil {
			s.refuseAction(w, q, 400, "Invalid setting payload.")
			return
		}
	default:
		s.refuseAction(w, q, 400, "This operation is not available.")
		return
	}
	config := s.settings.Load()
	if config == nil {
		s.refuseAction(w, q, 403, "Settings are read-only.")
		return
	}
	digest := commandDigest(c)
	readAuthority := func(ctx context.Context) (SettingsState, uint64) {
		state, generation := s.readSettingsAuthority(context.WithValue(ctx, settingsWaitKey{}, changeSettingsWait), config)
		if c.Op == "settings/set" && key == settingscatalog.ConsolePreferenceKey && state.consolePath != "" {
			state.attachConsole(readConsoleSettings(state.consolePath), s.sink != nil)
		}
		return state, generation
	}
	state, generation := readAuthority(q.Context())
	s.actMu.Lock()
	unlock := true
	defer func() {
		if unlock {
			s.actMu.Unlock()
		}
	}()
	// Recheck authentication inside admission, serialized with reauthentication.
	if !s.authorized(q) {
		refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
		return
	}
	if !s.settingsAuthorityCurrent(config, generation) || state.ProjectID != c.ProjectID {
		s.refuseAction(w, q, 409, "The project changed.")
		return
	}
	// Fencing, receipt repair, duplicate lookup and admission share the
	// writer wait while unrelated actions are excluded by actMu.
	admission := q.Context()
	if c.Op == "settings/set" && key == settingscatalog.ConsolePreferenceKey {
		var cancel context.CancelFunc
		admission, cancel = store.WebJournalContext(admission)
		defer cancel()
	}
	journal, err := config.journal(admission, c.ProjectID)
	if err == nil && c.Op == "settings/set" && key == settingscatalog.ConsolePreferenceKey {
		err = config.recoverConsole(admission, c.ProjectID, "")
	}
	if err != nil {
		s.refuseAction(w, q, 503, "Settings store unavailable; check again before retrying.")
		return
	}
	if !c.Preview {
		receipt, err := journal.WebReceipt(admission, c.ProjectID, "owner", c.RequestID, digest)
		if err == nil {
			config.writeReceipt(w, receipt)
			return
		}
		if !errors.Is(err, model.ErrNotFound) {
			s.refuseAction(w, q, 409, "Request identity conflicts with an earlier request.")
			return
		}
	}
	// This request has no receipt, and actMu keeps another copy of it out.
	// A refusal from here to its admission is final: nothing was started.
	refuseUnstarted := func(status int, reason string) {
		result := s.publishActionFailure(q, reason)
		if !c.Preview {
			result.Code = "not_started"
		}
		writeJSON(w, status, result)
	}
	claims, ok := s.readClaims(req.Token)
	if ok && state.Capabilities == nil && !s.commandEligible(state, c, claims) {
		// The read was cut off, which says nothing about the change.
		refuseUnstarted(503, "Marshal could not read the settings in time. Nothing was changed; try again.")
		return
	}
	if !ok || !s.commandEligible(state, c, claims) {
		refuseUnstarted(409, "The settings or session changed; refresh the page.")
		return
	}
	now := time.Now().Unix()
	if s.commandSpent == nil {
		s.commandSpent = map[string]int64{}
	}
	if s.previews == nil {
		s.previews = map[string]Confirmation{}
	}
	for id, expiry := range s.commandSpent {
		if expiry <= now {
			delete(s.commandSpent, id)
		}
	}
	for id, p := range s.previews {
		if p.Expires <= now {
			delete(s.previews, id)
		}
	}
	if _, spent := s.commandSpent[claims.Nonce]; spent {
		refuseUnstarted(409, "This action token was already used.")
		return
	}
	if c.Preview {
		if c.Op == "settings/set" && settingscatalog.WorkerGrantKey(key) {
			if _, err := marshal.WorkerGrants(value, key == settingscatalog.WorkerDirsKey); err != nil {
				s.refuseAction(w, q, 400, err.Error())
				return
			}
		}
		if len(s.previews) >= 128 {
			s.refuseAction(w, q, 503, "Too many pending confirmations.")
			return
		}
		nonce, err := randomToken(16)
		if err != nil {
			s.refuseAction(w, q, 503, "Could not prepare confirmation.")
			return
		}
		preview := Confirmation{Digest: digest, Nonce: nonce, Revision: c.Revision, Expires: time.Now().Add(time.Minute).Unix(), Provider: claims.MarshalProvider}
		s.previews[nonce] = preview
		s.invalidateFrame()
		s.commandSpent[claims.Nonce] = claims.Expires
		s.forgetSettingsToken(claims.Nonce)
		writeJSON(w, 200, map[string]any{"status": "preview", "confirmation": preview})
		return
	}
	var preview Confirmation
	// A message to the Marshal goes at once: the owner wrote it and pressed Send,
	// and a reply can be stopped.
	if c.Op != "task/stop" && (c.Op != "run/chat.send" || c.Confirmation != nil) {
		if c.Confirmation == nil {
			refuseUnstarted(409, "Preview this exact change before confirming.")
			return
		}
		preview, ok = s.previews[c.Confirmation.Nonce]
		if ok && preview.Provider != claims.MarshalProvider {
			refuseUnstarted(409, "The Marshal provider changed. Preview the setting again.")
			return
		}
		if !ok || preview != *c.Confirmation || preview.Digest != digest || preview.Revision != c.Revision || preview.Expires <= now {
			refuseUnstarted(409, "The confirmation expired or the change differs from its preview.")
			return
		}
	}
	i := store.WebIntent{AuthGeneration: claims.Auth, ProjectEpoch: claims.Fence, TargetKind: c.Target.Kind, MarshalProvider: claims.MarshalProvider, RequestID: c.RequestID, ProjectID: c.ProjectID, Owner: "owner", Session: config.Session, Digest: digest, Op: c.Op, Key: key, Value: value, Revision: c.Revision, RunID: c.RunID, AttemptID: c.AttemptID}
	receipt, err := journal.AdmitWebSetting(admission, i)
	if err != nil {
		s.refuseAction(w, q, 409, admissionRefusal(c.Op, err))
		return
	}
	s.commandSpent[claims.Nonce] = claims.Expires
	s.forgetSettingsToken(claims.Nonce)
	delete(s.previews, preview.Nonce)
	s.actMu.Unlock()
	unlock = false
	// HTTP cancellation never cancels an admitted operation.
	done := make(chan struct{})
	go func() {
		defer close(done)
		a := Action{Kind: "cmd", Command: &i}
		if IsMemoryOp(c.Op) {
			memory := c.Payload
			a.Memory = &memory
		}
		a.Commit = func(effect func() Result) Result {
			state, generation := readAuthority(s.ctx)
			s.actMu.Lock()
			// Replacement can precede the dispatch read and the first poll
			// of the new journal. Never claim the old queue on a new store.
			replaced := c.Op == "settings/set" && key == settingscatalog.ConsolePreferenceKey &&
				config.CurrentStore != nil && config.CurrentStore() != journal
			if replaced || !s.settingsAuthorityCurrent(config, generation) || !s.commandEligible(state, c, claims) {
				s.actMu.Unlock()
				if !replaced && state.Capabilities == nil {
					_, _ = journal.RefuseWebSetting(context.Background(), i, "writer_refused")
					return Result{Status: "refused", Text: "Marshal could not read the settings in time. Nothing was changed; try again."}
				}
				_, _ = journal.RefuseWebSetting(context.Background(), i, "authority_changed")
				return Result{Status: "refused", Text: "Settings authority changed before the change started."}
			}
			defer s.actMu.Unlock()
			return effect()
		}
		res := s.sink(s.ctx, a)
		s.invalidateFrame()
		if res.Status != "done" && res.Status != "started" {
			_, _ = journal.RefuseWebSetting(context.Background(), i, "writer_refused")
		}
	}()
	select {
	case <-done:
	case <-q.Context().Done():
		return
	case <-time.After(actWait):
	}
	receipt, err = journal.WebReceipt(context.Background(), c.ProjectID, "owner", c.RequestID, digest)
	if err != nil {
		s.refuseAction(w, q, 503, "Receipt unavailable; query this request before retrying.")
		return
	}
	config.writeReceipt(w, receipt)
}
func (s *Server) serveReceipt(w http.ResponseWriter, q *http.Request) {
	if !s.authorized(q) {
		refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
		return
	}
	c := s.settings.Load()
	id := strings.TrimPrefix(q.URL.Path, "/api/act/receipts/")
	if c == nil || !validRequestID(id) {
		refuse(w, 404, "Receipt not found.")
		return
	}
	if c.Reconcile != nil {
		c.Reconcile(q.Context())
	}
	state, generation := s.readSettingsAuthority(q.Context(), c)
	s.actMu.Lock()
	defer s.actMu.Unlock()
	if !s.authorized(q) {
		refuse(w, http.StatusUnauthorized, s.sessionRequired(w, q))
		return
	}
	if !s.settingsAuthorityCurrent(c, generation) {
		refuse(w, 409, "The project changed.")
		return
	}
	ctx, cancel := store.WebJournalContext(q.Context())
	defer cancel()
	journal, err := c.journal(ctx, state.ProjectID)
	if err == nil {
		err = c.recoverConsole(ctx, state.ProjectID, id)
	}
	if err != nil {
		refuse(w, 503, "Receipt unavailable; check again before retrying.")
		return
	}
	r, err := journal.WebReceipt(ctx, state.ProjectID, "owner", id, "")
	if errors.Is(err, model.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		refuse(w, 503, "Receipt unavailable; check again before retrying.")
		return
	}
	c.writeReceipt(w, r)
}

func (c *SettingsConfig) writeReceipt(w http.ResponseWriter, receipt store.WebReceipt) {
	if c.ManualArchitectureLink != nil && receipt.Code == "manual-architecture-ready" {
		writeJSON(w, 200, struct {
			store.WebReceipt
			Link string `json:"link,omitempty"`
		}{receipt, c.ManualArchitectureLink(receipt)})
		return
	}
	writeJSON(w, 200, receipt)
}

func validFindingStatusPayload(p SettingPayload) bool {
	switch p.Value {
	case "open", "planned", "fixing", "fixed", "verified":
	default:
		return false
	}
	return memoryFieldsEmpty(p) && len(p.Text) <= 8000 && p.Key == "" && p.Enabled == nil && p.Reason == "" && p.Provider == "" && p.Model == "" && p.ApprovalID == "" && ((p.Value != "fixed" && p.Value != "verified") || strings.TrimSpace(p.Text) != "")
}

// admissionRefusal says why an order from the page was not taken, in the words
// of what the owner did: an answer to a decision, or a change of a setting.
func admissionRefusal(op string, err error) string {
	switch {
	case errors.Is(err, store.ErrWebQueueFull):
		return "Too many changes from the Web Board are still waiting. Nothing was changed; try again when they finish."
	case errors.Is(err, store.ErrWebNudgeRepeated):
		return "This worker was nudged a moment ago. Wait 30 seconds before nudging it again."
	case errors.Is(err, marshal.ErrAutoLocked):
		return marshal.AutoLockedText
	case errors.Is(err, marshal.ErrWorkModeLocked):
		return "The work mode cannot change while a goal or run is open. Nothing was changed."
	case errors.Is(err, model.ErrConflict) && op == "settings/set":
		return "This setting changed, or the same change is already being saved, since the page showed it. Nothing was changed by this request; refresh to see the current value."
	case errors.Is(err, model.ErrConflict):
		return "This was changed or already answered since the page showed it, so this answer was not used. Refresh to see what is waiting now."
	}
	return "Marshal could not save this request, so nothing was changed. Refresh and try again."
}
