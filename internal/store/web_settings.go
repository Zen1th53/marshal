package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// WebIntent contains only admitted, canonical settings data and trusted identity.
type WebIntent struct {
	AuthGeneration  string `json:"authGeneration"`
	ProjectEpoch    string `json:"projectEpoch"`
	TargetKind      string `json:"targetKind"`
	MarshalProvider string `json:"marshalProvider,omitempty"`
	RequestBinding  string `json:"requestBinding,omitempty"`
	RequestID       string `json:"requestId"`
	ProjectID       string `json:"projectId"`
	Owner           string `json:"-"`
	Session         string `json:"-"`
	Digest          string `json:"-"`
	Op              string `json:"op"`
	Key             string `json:"key"`
	Value           string `json:"value"`
	Revision        int64  `json:"revision"`
	RunID           string `json:"runId,omitempty"`
	AttemptID       string `json:"attemptId,omitempty"`
}

type WebReceipt struct {
	RequestID string   `json:"requestId"`
	Status    string   `json:"status"`
	Code      string   `json:"code"`
	Revision  int64    `json:"revision"`
	Effects   []string `json:"effects"`
	Result    string   `json:"result,omitempty"`
}

func init() {
	registerCanonicalMigration(112, ddlMigration(`CREATE TABLE IF NOT EXISTS web_settings_actions (
 project_id TEXT NOT NULL, owner TEXT NOT NULL, request_id TEXT NOT NULL,
 digest TEXT NOT NULL, session TEXT NOT NULL, intent TEXT NOT NULL,
 status TEXT NOT NULL, receipt TEXT NOT NULL, created INTEGER NOT NULL,
 PRIMARY KEY(project_id,owner,request_id));
 CREATE TABLE IF NOT EXISTS ultra_preference_revisions (project_id TEXT PRIMARY KEY, revision INTEGER NOT NULL);
 CREATE TRIGGER IF NOT EXISTS ultra_preference_insert_revision AFTER INSERT ON ultra_execution_preferences BEGIN
 INSERT INTO ultra_preference_revisions VALUES(NEW.project_id,1) ON CONFLICT(project_id) DO UPDATE SET revision=revision+1; END;
 CREATE TRIGGER IF NOT EXISTS ultra_preference_update_revision AFTER UPDATE ON ultra_execution_preferences BEGIN
 INSERT INTO ultra_preference_revisions VALUES(NEW.project_id,1) ON CONFLICT(project_id) DO UPDATE SET revision=revision+1; END;`))
}

// WebReceipt keeps a compact digest tombstone after the receipt retention period.
func (s *Store) WebReceipt(ctx context.Context, project, owner, id, digest string) (WebReceipt, error) {
	s.retryConsoleReceipt(ctx, consoleReceiptKey{project, owner, id})
	var raw, saved string
	var created int64
	err := s.db.QueryRowContext(ctx, `SELECT receipt,digest,created FROM web_settings_actions WHERE project_id=? AND owner=? AND request_id=?`, project, owner, id).Scan(&raw, &saved, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return WebReceipt{}, model.ErrNotFound
	}
	if err != nil {
		return WebReceipt{}, err
	}
	if digest != "" && saved != digest {
		return WebReceipt{}, model.ErrConflict
	}
	var r WebReceipt
	if err = json.Unmarshal([]byte(raw), &r); err != nil {
		return r, err
	}
	if r.Result == webSettingOldRefusal {
		r.Result = webSettingUnexplained
	}
	if time.Now().Unix()-created > int64((7*24*time.Hour)/time.Second) {
		r = WebReceipt{RequestID: id, Status: "refused", Code: "expired", Effects: []string{}}
		raw, _ := json.Marshal(r)
		// Keep the identity and digest for the project lifetime, without old payloads.
		_, err = s.withoutHoldingReaders().ExecContext(ctx, `UPDATE web_settings_actions SET intent='{}',receipt=?,status='expired' WHERE project_id=? AND owner=? AND request_id=? AND status NOT IN ('queued','applying')`, string(raw), project, owner, id)
		if err != nil {
			return WebReceipt{}, err
		}
	}
	return r, nil
}

// WebJournalContext limits a sequence of journal operations under the
// Board action lock to the busy wait of a single SQLite writer.
func WebJournalContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, sqliteBusyWait)
}

// These refusals are conflicts, but nothing the page showed has changed.
var (
	ErrWebQueueFull     = fmt.Errorf("%w: too many Web Board changes are waiting", model.ErrConflict)
	ErrWebNudgeRepeated = fmt.Errorf("%w: this worker was nudged less than 30 seconds ago", model.ErrConflict)
)

// AdmitWebSetting commits a bounded durable queue entry before any input-loop wakeup.
func (s *Store) AdmitWebSetting(ctx context.Context, i WebIntent) (WebReceipt, error) {
	if i.Op == "settings/set" && i.Key == settingscatalog.ConsolePreferenceKey {
		var cancel context.CancelFunc
		ctx, cancel = WebJournalContext(ctx)
		defer cancel()
		// A new tab may submit without polling the previous receipt.
		s.consoleReceipts.Range(func(k, _ any) bool {
			key := k.(consoleReceiptKey)
			if key.project == i.ProjectID && key.owner == i.Owner {
				s.retryConsoleReceipt(ctx, key)
			}
			return ctx.Err() == nil
		})
	}
	// Admission shares the connection used to repaint the Board.
	conn, tx, err := s.withoutHoldingReaders().BeginTx(ctx)
	if err != nil {
		return WebReceipt{}, err
	}
	defer conn.Close()
	defer tx.Rollback()
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM web_settings_actions WHERE status IN ('queued','applying')`).Scan(&count); err != nil {
		return WebReceipt{}, err
	}
	if count >= 64 {
		return WebReceipt{}, ErrWebQueueFull
	}
	if i.Op == "lane/nudge" {
		if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM web_settings_actions WHERE project_id=? AND json_extract(intent,'$.op')=? AND json_extract(intent,'$.key')=? AND created>?`, i.ProjectID, i.Op, i.Key, time.Now().Add(-30*time.Second).Unix()).Scan(&count); err != nil {
			return WebReceipt{}, err
		}
		if count != 0 {
			return WebReceipt{}, ErrWebNudgeRepeated
		}
	}
	var revision int64
	switch i.Op {
	case "architecture/note.add", "architecture/finding.status":
		err = tx.QueryRowContext(ctx, `SELECT revision FROM architecture_workspace_records WHERE project_id=?`, i.ProjectID).Scan(&revision)
	case "settings/set":
		if settingscatalog.Canonical(i.Key) == "work-mode" {
			if i.Value == string(marshal.WorkModeAuto) && marshal.AutoLocked() {
				return WebReceipt{}, marshal.ErrAutoLocked
			}
			if err := checkWorkModeUnlocked(ctx, tx, i.ProjectID); err != nil {
				return WebReceipt{}, err
			}
			if err := settingscatalog.Validate(marshal.DefaultSettings(), i.Key, i.Value); err != nil {
				return WebReceipt{}, err
			}
		}
		err = tx.QueryRowContext(ctx, `SELECT revision FROM marshal_settings WHERE project_id=?`, i.ProjectID).Scan(&revision)
	case "manual/goal", "manual/plan", "manual/architecture", "manual/tasks", "manual/tasks.import", "manual/approve", "manual/use-plan", "manual/build", "manual/build.skip-tests", "manual/build.from-scratch", "manual/review", "manual/accept-unreviewed", "manual/merge", "manual/drop", "manual/check", "manual/close", "task/retry", "task/retry.debug", "task/stop", "task/reassign", "task/skip", "task/accept", "task/return", "task/approve-task", "task/deny-task", "task/model.set", "lane/nudge", "lane/restart", "run/pause", "run/stop", "run/resume", "run/close", "run/stop-workers", "run/amend.deny", "run/chat.send", "run/plan.comment", "run/architecture.comment", "run/goal.intake", "run/goal.amend.propose", "team/provider.choose", "team/provider.check", "team/provider.verify", "team/provider.route-around", "team/provider.signin.start", "team/session.import.request", "team/architecture.open", "team/architecture.sync", "team/telemetry.choose", "team/crash-reports.choose", "team/tools.reconnect", "team/update.install", "team/chat.retry", "team/chat.new",
		// Owner memory ops: the record's own revision and digest are checked
		// by the memory command, not by the queue.
		"memory/confirm", "memory/edit", "memory/reject", "memory/tombstone":
		revision = i.Revision
	default:
		return WebReceipt{}, model.ErrInvalid
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return WebReceipt{}, err
	}
	if revision != i.Revision {
		return WebReceipt{}, model.ErrConflict
	}
	// A queued settings revision can be claimed by only one tab.
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM web_settings_actions WHERE project_id=? AND status IN ('queued','applying') AND json_extract(intent,'$.op')=? AND json_extract(intent,'$.revision')=? AND json_extract(intent,'$.key')=?`, i.ProjectID, i.Op, i.Revision, i.Key).Scan(&count); err != nil {
		return WebReceipt{}, err
	}
	if count != 0 {
		return WebReceipt{}, model.ErrConflict
	}
	raw, _ := json.Marshal(i)
	r := WebReceipt{RequestID: i.RequestID, Status: "queued", Code: "queued", Revision: i.Revision, Effects: []string{}}
	receipt, _ := json.Marshal(r)
	_, err = tx.ExecContext(ctx, `INSERT INTO web_settings_actions VALUES(?,?,?,?,?,?, 'queued',?,?)`, i.ProjectID, i.Owner, i.RequestID, i.Digest, i.Session, string(raw), string(receipt), time.Now().Unix())
	if err != nil {
		return r, err
	}
	return r, tx.Commit()
}

// FenceWebSettings refuses unstarted work from a previous Board process.
func (s *Store) FenceWebSettings(ctx context.Context, project, session string) error {
	_, err := s.withoutHoldingReaders().ExecContext(ctx, `UPDATE web_settings_actions SET status='refused', receipt=json_set(receipt,'$.status','refused','$.code','session_changed','$.result','The authenticated Board session changed before this operation started.') WHERE project_id=? AND session<>? AND status='queued'`, project, session)
	if err != nil {
		return err
	}
	_, err = s.withoutHoldingReaders().ExecContext(ctx, `UPDATE web_settings_actions SET status='interrupted',receipt=json_set(receipt,'$.status','interrupted','$.code','outcome_unknown','$.result','Request outcome unknown; check the current project state before trying again.') WHERE project_id=? AND session<>? AND status='applying'`, project, session)
	return err
}

// Only the checks that know why an edit failed can supply public detail.
// In particular, a journal conflict is not evidence of a settings revision change.
type webSettingFailure struct {
	error
	code, result string
}

func (e *webSettingFailure) Unwrap() error { return e.error }

func webValidationFailure(i WebIntent, cause error) error {
	d, err := settingscatalog.Find(i.Key)
	if err != nil {
		return cause
	}
	// Apply formats locks using the canonical key and catalogue-owned
	// reasons. A locked value is itself a public catalogue choice.
	if _, locked := d.LockedValues[i.Value]; locked || d.LockReason != "" {
		return &webSettingFailure{cause, "locked", cause.Error()}
	}

	if errors.Is(cause, marshal.ErrReviewPolicyLocked) {
		return &webSettingFailure{cause, "locked", marshal.ErrReviewPolicyLocked.Error()}
	}

	// This refusal names a program of a fixed list and nothing the owner typed.
	var refusal *settingRefusal
	if errors.As(cause, &refusal) {
		return &webSettingFailure{cause, "invalid_value", refusal.text}
	}

	// Some validators quote commands, paths or provider names. Only pass
	// through complete input-independent diagnostics from the catalogue.
	text := cause.Error()
	switch text {
	case fmt.Sprintf("manual-build-minutes needs a number of minutes from 1 to %d (24 hours), or default", marshal.MaxManualBuildMinutes),
		d.Key + " needs a non-negative number (" + d.Units + ")",
		d.Key + " needs on|off", d.Key + " needs " + strings.Join(d.Values, " or "),
		"worker-stall-minutes needs a non-negative number (minutes) or off",
		"worker-test-command needs a plain command prefix",
		"worker-allow-commands: empty entry. Give each program as its own entry, separated by commas.",
		"worker-read-dirs: cannot locate the home folder",
		"worker-read-dirs: the home folder itself cannot be granted; name the folder inside it.",
		"invalid work mode", "invalid acceptance mode", "invalid control level",
		"invalid settings limit", "invalid runtime limit setting",
		"runtime time limit exceeds the maximum duration", "failover order cannot be empty":
	default:
		text = "The setting value is invalid. Check the value and try again."
	}
	return &webSettingFailure{cause, "invalid_value", text}
}

// RefuseWebSettingError records the public outcome after a failed apply rolls back.
func (s *Store) RefuseWebSettingError(ctx context.Context, i WebIntent, cause error) (WebReceipt, error) {
	r := webSettingRefusal(i, "writer_refused")
	var failure *webSettingFailure
	var refusal *settingRefusal
	switch {
	case errors.As(cause, &failure):
		r.Code, r.Result = failure.code, failure.result
	case errors.Is(cause, marshal.ErrWorkModeLocked):
		r.Code, r.Result = "locked", marshal.ErrWorkModeLocked.Error()
	case errors.As(cause, &refusal):
		// The store's own sentence. It names no private value.
		r.Code, r.Result = "not_allowed", refusal.Error()
	}
	raw, _ := json.Marshal(r)
	result, err := s.withoutHoldingReaders().ExecContext(ctx, `UPDATE web_settings_actions SET status='refused',receipt=?
		WHERE project_id=? AND owner=? AND request_id=? AND session=? AND digest=? AND status='queued'`,
		string(raw), i.ProjectID, i.Owner, i.RequestID, i.Session, i.Digest)
	if err != nil {
		return WebReceipt{}, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 1 {
		return r, err
	}
	// A session fence or an earlier refusal may have won the race.
	saved, err := s.WebReceipt(ctx, i.ProjectID, i.Owner, i.RequestID, i.Digest)
	if err != nil {
		return WebReceipt{}, err
	}
	if saved.Status != "refused" {
		return WebReceipt{}, model.ErrConflict
	}
	return saved, nil
}

// Earlier versions stored one sentence for every refusal, whatever its reason
// was. Their records are read back with the sentence that is true for all.
const (
	webSettingOldRefusal  = "The setting changed or is locked; refresh and preview again."
	webSettingUnexplained = "The change was not saved, and its record does not say why. Refresh and try again."
)

func webSettingRefusal(i WebIntent, code string) WebReceipt {
	r := WebReceipt{RequestID: i.RequestID, Status: "refused", Code: code, Revision: i.Revision, Effects: []string{}}
	switch code {
	case "stale_or_locked":
		r.Result = webSettingUnexplained
	case "authority_changed", "session_changed":
		r.Result = "The project or authenticated session changed before this operation started."
	case "writer_refused":
		r.Result = "The Board could not apply this change; refresh and preview again."
	}
	return r
}

func (s *Store) RefuseWebSetting(ctx context.Context, i WebIntent, code string) (WebReceipt, error) {
	r := webSettingRefusal(i, code)
	if i.Op == "settings/set" && i.Key == settingscatalog.ConsolePreferenceKey {
		return r, s.recordConsoleReceipt(ctx, i, "queued", r)
	}
	raw, _ := json.Marshal(r)
	_, err := s.withoutHoldingReaders().ExecContext(ctx, `UPDATE web_settings_actions SET status='refused',receipt=? WHERE project_id=? AND owner=? AND request_id=? AND status='queued'`, string(raw), i.ProjectID, i.Owner, i.RequestID)
	return r, err
}

// ApplyWebSetting commits the local effect, audit facts and terminal receipt together.
func (s *Store) ApplyWebSetting(ctx context.Context, i WebIntent) (WebReceipt, error) {
	r, _, err := s.ApplyWebSettingChanges(ctx, i, false)
	return r, err
}

// ApplyWebSettingForManualBuild records next-build timing for a setting
// the owner surface has checked against the current standalone Manual run.
func (s *Store) ApplyWebSettingForManualBuild(ctx context.Context, i WebIntent) (WebReceipt, error) {
	r, _, err := s.ApplyWebSettingChanges(ctx, i, true)
	return r, err
}

// ApplyWebSettingChanges returns the committed audit facts to the publisher.
// A work-mode restart must not depend on a later bounded history read.
func (s *Store) ApplyWebSettingChanges(ctx context.Context, i WebIntent, nextBuild bool) (WebReceipt, []SettingChange, error) {
	result := settingscatalog.SavedSentence(i.Key)
	if nextBuild {
		result = "Saved. It applies to the next build of the current Manual run."
	}
	conn, tx, err := s.withoutHoldingReaders().BeginTx(ctx)
	if err != nil {
		return WebReceipt{}, nil, err
	}
	defer conn.Close()
	defer tx.Rollback()
	var state, session, digest string
	err = tx.QueryRowContext(ctx, `SELECT status,session,digest FROM web_settings_actions WHERE project_id=? AND owner=? AND request_id=?`, i.ProjectID, i.Owner, i.RequestID).Scan(&state, &session, &digest)
	if err != nil {
		return WebReceipt{}, nil, err
	}
	if state != "queued" || session != i.Session || digest != i.Digest {
		return WebReceipt{}, nil, model.ErrConflict
	}
	var next int64
	var changes []SettingChange
	switch i.Op {
	case "settings/set":
		if settingscatalog.Canonical(i.Key) == "work-mode" {
			if err := checkWorkModeUnlocked(ctx, tx, i.ProjectID); err != nil {
				return WebReceipt{}, nil, err
			}
		}
		old := marshal.DefaultSettings()
		var raw string
		var rev int64
		err = tx.QueryRowContext(ctx, `SELECT data_json,revision FROM marshal_settings WHERE project_id=?`, i.ProjectID).Scan(&raw, &rev)
		if err == nil {
			err = json.Unmarshal([]byte(raw), &old)
		} else if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		if err != nil {
			return WebReceipt{}, nil, err
		}
		if rev != i.Revision {
			return WebReceipt{}, nil, &webSettingFailure{model.ErrConflict, "changed_elsewhere", "The setting changed elsewhere. Refresh and preview again."}
		}
		value, e := settingscatalog.Apply(old, i.Key, i.Value)
		if e != nil {
			return WebReceipt{}, nil, webValidationFailure(i, e)
		}
		if settingscatalog.WorkerGrantKey(i.Key) {
			result = settingscatalog.WorkerGrantReply(value, i.Key)
		}
		next, changes, err = s.commitMarshalSettingsTx(ctx, tx, i.ProjectID, value, i.Revision, "owner")
		if err == nil && len(changes) == 0 {
			err = s.keepSameValueTx(ctx, tx, i.ProjectID, "owner", webChoiceKeys(i.Key))
		}
	default:
		return WebReceipt{}, nil, model.ErrInvalid
	}
	if err != nil {
		return WebReceipt{}, nil, err
	}
	r := WebReceipt{RequestID: i.RequestID, Status: "applied", Code: "applied", Revision: next, Effects: []string{i.Key}, Result: result}
	raw, _ := json.Marshal(r)
	_, err = tx.ExecContext(ctx, `UPDATE web_settings_actions SET status='applied',receipt=? WHERE project_id=? AND owner=? AND request_id=?`, string(raw), i.ProjectID, i.Owner, i.RequestID)
	if err != nil {
		return r, nil, err
	}
	if err := tx.Commit(); err != nil {
		return r, nil, err
	}
	return r, changes, nil
}

// StartWebRequest records the exact external journal binding before network work.
func (s *Store) StartWebRequest(ctx context.Context, i WebIntent, binding string) error {
	query := `UPDATE web_settings_actions SET status='applying', intent=json_set(intent,'$.requestBinding',?), receipt=json_set(receipt,'$.status','applying','$.code','request_started') WHERE project_id=? AND owner=? AND request_id=? AND session=? AND digest=? AND status='queued'`
	args := []any{binding, i.ProjectID, i.Owner, i.RequestID, i.Session, i.Digest}
	if i.Op == "settings/set" && i.Key == settingscatalog.ConsolePreferenceKey {
		// The dispatch snapshot may already be stale. Claim and compare in
		// one statement, treating an absent settings row as revision zero.
		query += ` AND json_extract(intent,'$.revision')=?
			AND COALESCE((SELECT revision FROM marshal_settings WHERE project_id=?),0)=?`
		args = append(args, i.Revision, i.ProjectID, i.Revision)
	}
	result, err := s.withoutHoldingReaders().ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return model.ErrConflict
	}
	return err
}

// UnfinishedWebRequests returns trusted journal identities for observation only.
func (s *Store) UnfinishedWebRequests(ctx context.Context, project string) ([]WebIntent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT intent,owner,session,digest FROM web_settings_actions WHERE project_id=? AND status IN ('applying','interrupted')`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WebIntent
	for rows.Next() {
		var raw string
		var i WebIntent
		var owner, session, digest string
		if err = rows.Scan(&raw, &owner, &session, &digest); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(raw), &i); err != nil {
			return nil, err
		}
		i.Owner, i.Session, i.Digest = owner, session, digest
		out = append(out, i)
	}
	return out, rows.Err()
}

// FinishWebRequest records the outcome of a journaled action.
func (s *Store) FinishWebRequest(ctx context.Context, i WebIntent, r WebReceipt) error {
	if i.Op == "settings/set" && i.Key == settingscatalog.ConsolePreferenceKey {
		return s.recordConsoleReceipt(ctx, i, "applying", r)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.withoutHoldingReaders().ExecContext(ctx, `UPDATE web_settings_actions SET status=?,receipt=? WHERE project_id=? AND owner=? AND request_id=? AND session=? AND digest=? AND status IN ('applying','interrupted')`, r.Status, string(raw), i.ProjectID, i.Owner, i.RequestID, i.Session, i.Digest)
	return err
}

// Keep only the terminal outcome. Never retain an executable intent or
// infer success from a later file revision. A session fence wins over retries.
type consoleReceiptKey struct{ project, owner, id string }
type pendingConsoleReceipt struct{ session, digest, from, status, raw string }

func (s *Store) recordConsoleReceipt(ctx context.Context, i WebIntent, from string, r WebReceipt) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	key := consoleReceiptKey{i.ProjectID, i.Owner, i.RequestID}
	outcome := &pendingConsoleReceipt{i.Session, i.Digest, from, r.Status, string(raw)}
	err = s.persistConsoleReceipt(ctx, key, outcome)
	if err != nil {
		// A fallback refusal must never replace a known post-claim result
		// or the original reason for refusing a queued request.
		if from == "queued" {
			s.consoleReceipts.LoadOrStore(key, outcome)
		} else {
			s.consoleReceipts.Store(key, outcome)
		}
	}
	return err
}

func (s *Store) persistConsoleReceipt(ctx context.Context, key consoleReceiptKey, r *pendingConsoleReceipt) error {
	_, err := s.withoutHoldingReaders().ExecContext(ctx, `UPDATE web_settings_actions SET status=?,receipt=?
		WHERE project_id=? AND owner=? AND request_id=? AND session=? AND digest=? AND status=?`,
		r.status, r.raw, key.project, key.owner, key.id, r.session, r.digest, r.from)
	return err
}

func (s *Store) retryConsoleReceipt(ctx context.Context, key consoleReceiptKey) {
	if value, ok := s.consoleReceipts.Load(key); ok {
		if s.persistConsoleReceipt(ctx, key, value.(*pendingConsoleReceipt)) == nil {
			s.consoleReceipts.CompareAndDelete(key, value)
		}
	}
}

// PendingConsoleRequest identifies receipts requiring replacement recovery
// without attempting a write on behalf of an unrelated receipt lookup.
func (s *Store) PendingConsoleRequest(ctx context.Context, project, owner, id, session string) (bool, error) {
	var pending bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM web_settings_actions
		WHERE project_id=? AND owner=? AND request_id=? AND session=? AND status IN ('queued','applying')
		AND json_extract(intent,'$.op')='settings/set' AND json_extract(intent,'$.key')=?)`,
		project, owner, id, session, settingscatalog.ConsolePreferenceKey).Scan(&pending)
	return pending, err
}

// RecoverConsoleJournal runs under the Board target lock before admitting Console
// work on a replacement store. Console commits hold that lock throughout
// the file write. Only the failed receipt updates can carry over. A later
// preference revision cannot prove the result of a lost claim.
func (s *Store) RecoverConsoleJournal(ctx context.Context, project, session string, previous *Store) error {
	if previous == nil || previous == s {
		return nil
	}
	var err error
	previous.consoleReceipts.Range(func(k, v any) bool {
		key, outcome := k.(consoleReceiptKey), v.(*pendingConsoleReceipt)
		if key.project == project && outcome.session == session {
			err = s.persistConsoleReceipt(ctx, key, outcome)
		}
		return err == nil
	})
	if err != nil {
		return err
	}
	_, err = s.withoutHoldingReaders().ExecContext(ctx, `UPDATE web_settings_actions SET
		status=CASE status WHEN 'queued' THEN 'refused' ELSE 'interrupted' END,
		receipt=CASE status WHEN 'queued' THEN json_set(receipt,'$.status','refused','$.code','authority_changed',
			'$.result','The project changed before this operation started.')
		ELSE json_set(receipt,'$.status','interrupted','$.code','outcome_unknown',
			'$.result','Request outcome unknown; check Console preferences before trying again.') END
		WHERE project_id=? AND session=? AND status IN ('queued','applying')
		AND json_extract(intent,'$.op')='settings/set' AND json_extract(intent,'$.key')=?`,
		project, session, settingscatalog.ConsolePreferenceKey)
	return err
}
