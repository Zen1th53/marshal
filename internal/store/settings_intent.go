package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// Settings that Marshal may choose one day already hold values in existing
// projects. This file says whose those values are. It reads the settings, their
// change history and the Web Board's receipts, and changes none of them. The
// owner's answers go into the same history, so they need no table of their own
// and an older Marshal still opens the project.

// SettingHolder says who decides the value of a setting in this project.
type SettingHolder string

const (
	// SettingHeldByOwner means the value stays as it is.
	SettingHeldByOwner SettingHolder = "owner"
	// SettingUndecided means nothing shows a choice of the owner. The value
	// stays as it is until they answer.
	SettingUndecided SettingHolder = "undecided"
	// SettingHeldByMarshal means the owner let Marshal decide.
	SettingHeldByMarshal SettingHolder = "marshal"
)

// SettingIntentReason is a short code for why a setting has its holder.
type SettingIntentReason string

const (
	SettingIntentKept       SettingIntentReason = "owner-kept"         // they answered that the value stays
	SettingIntentSet        SettingIntentReason = "owner-set"          // they made the latest change
	SettingIntentSaved      SettingIntentReason = "saved-value"        // a value of its own, whoever saved it
	SettingIntentNone       SettingIntentReason = "no-choice"          // the default, never chosen
	SettingIntentHandedOver SettingIntentReason = "owner-handed-over"  // they answered that Marshal decides
	SettingIntentUnreadable SettingIntentReason = "unreadable-history" // the evidence cannot be read, so nothing is assumed
)

// SettingIntent is the answer for one setting.
type SettingIntent struct {
	Key    string
	Holder SettingHolder
	Reason SettingIntentReason
	// Offered means the owner was already asked about this setting. They are asked
	// once; no answer means that the value stays.
	Offered bool
}

// MarshalMayChoose reports whether the owner handed the setting over. An
// undecided setting is not Marshal's to choose.
func (i SettingIntent) MarshalMayChoose() bool { return i.Holder == SettingHeldByMarshal }

// SettingIntents holds every project setting that Marshal could choose in this
// edition, in catalogue order.
type SettingIntents struct {
	Revision int64 // of the settings that were read
	Settings []SettingIntent
}

// Find returns the intent for a key or one of its aliases. It reports false for
// a setting that is never Marshal's to choose.
func (s SettingIntents) Find(key string) (SettingIntent, bool) {
	key = settingscatalog.Canonical(key)
	for _, i := range s.Settings {
		if i.Key == key {
			return i, true
		}
	}
	return SettingIntent{}, false
}

// SettingAnswer is what the owner decides about a setting.
type SettingAnswer string

const (
	SettingAnswerKeep           SettingAnswer = "keep"
	SettingAnswerMarshalDecides SettingAnswer = "marshal-decides"

	settingOffered SettingAnswer = "offered" // they were asked; this decides nothing
)

const (
	settingIntentEvent  = "marshal.settings.intent"
	settingIntentFormat = 1
)

type settingIntentRecord struct {
	Format int           `json:"format"`
	Answer SettingAnswer `json:"answer"`
	Actor  string        `json:"actor"`
	// Values holds the value each setting had of its own, blank for none.
	Values map[string]string `json:"values"`
}

// SettingIntents reads whose the project's settings are. It writes nothing.
func (s *Store) SettingIntents(ctx context.Context, projectID string) (SettingIntents, error) {
	if projectID == "" {
		return SettingIntents{}, fmt.Errorf("%w: missing project", model.ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return SettingIntents{}, err
	}
	defer tx.Rollback()
	h, err := readSettingHistory(ctx, tx, projectID)
	return h.intents, err
}

// AnswerSettingOffer records the owner's answer to the question about undecided
// settings. Revision is the one the question was shown with. The first answer
// stands: a different one from another screen is a conflict, and a repeated one
// writes nothing.
func (s *Store) AnswerSettingOffer(ctx context.Context, projectID, actor string, answer SettingAnswer, keys []string, revision int64) error {
	return s.answerSettings(ctx, projectID, actor, answer, keys, revision, true)
}

// SetSettingIntent records the owner's later decision about settings they name:
// keep their values, or let Marshal decide. The values themselves do not change.
func (s *Store) SetSettingIntent(ctx context.Context, projectID, actor string, answer SettingAnswer, keys []string, revision int64) error {
	return s.answerSettings(ctx, projectID, actor, answer, keys, revision, false)
}

// Actor must come from the authenticated caller. Not even the system may answer
// for the owner.
func (s *Store) answerSettings(ctx context.Context, projectID, actor string, answer SettingAnswer, keys []string, revision int64, offer bool) error {
	if actor != "owner" {
		return &settingRefusal{text: "Only the owner can say who decides a setting.", owner: true}
	}
	holder, reason := SettingHeldByOwner, SettingIntentKept
	switch answer {
	case SettingAnswerKeep:
	case SettingAnswerMarshalDecides:
		holder, reason = SettingHeldByMarshal, SettingIntentHandedOver
	default:
		return fmt.Errorf("%w: unknown answer about a setting", model.ErrInvalid)
	}
	return s.recordSettingIntent(ctx, projectID, actor, answer, keys, func(h settingHistory, open []SettingIntent) ([]string, error) {
		var write []string
		for _, i := range open {
			if i.Reason == SettingIntentUnreadable {
				return nil, fmt.Errorf("%w: the settings history cannot be read, so %s stays as it is", model.ErrConflict, i.Key)
			}
			if i.Holder == holder && i.Reason == reason {
				continue
			}
			if offer && i.Holder != SettingUndecided {
				return nil, fmt.Errorf("%w: %s was already decided", model.ErrConflict, i.Key)
			}
			write = append(write, i.Key)
		}
		if len(write) > 0 && h.intents.Revision != revision {
			return nil, fmt.Errorf("%w: marshal_settings revision %d, expected %d", model.ErrConflict, h.intents.Revision, revision)
		}
		return write, nil
	})
}

// MarkSettingsOffered remembers that the owner was asked about these settings,
// so that they are not asked again. It decides nothing.
func (s *Store) MarkSettingsOffered(ctx context.Context, projectID string, keys []string) error {
	return s.recordSettingIntent(ctx, projectID, "system", settingOffered, keys, func(_ settingHistory, open []SettingIntent) ([]string, error) {
		var write []string
		for _, i := range open {
			if !i.Offered && i.Reason != SettingIntentUnreadable {
				write = append(write, i.Key)
			}
		}
		return write, nil
	})
}

// recordSettingIntent appends one record for the keys that choose returns, or
// nothing when there are none.
func (s *Store) recordSettingIntent(ctx context.Context, projectID, actor string, answer SettingAnswer, keys []string, choose func(settingHistory, []SettingIntent) ([]string, error)) error {
	if projectID == "" || len(keys) == 0 {
		return fmt.Errorf("%w: missing project or setting", model.ErrInvalid)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.recordSettingIntentTx(ctx, tx, projectID, actor, answer, keys, choose); err != nil {
		return err
	}
	return tx.Commit()
}

// KeepSameValue records that the owner saved a setting with the value it
// already had. That is a choice too, but it leaves no change in the history.
func (s *Store) KeepSameValue(ctx context.Context, projectID, actor, key string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.keepSameValueTx(ctx, tx, projectID, actor, []string{key}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) keepSameValueTx(ctx context.Context, tx *sql.Tx, projectID, actor string, keys []string) error {
	var automatic []string
	for _, key := range keys {
		if d, err := settingscatalog.Find(key); err == nil && d.Policy.Decider.Automatic() && d.LockReason == "" {
			automatic = append(automatic, d.Key)
		}
	}
	if actor != "owner" || len(automatic) == 0 {
		return nil
	}
	return s.recordSettingIntentTx(ctx, tx, projectID, actor, SettingAnswerKeep, automatic, func(_ settingHistory, open []SettingIntent) ([]string, error) {
		var write []string
		for _, i := range open {
			if i.Reason != SettingIntentUnreadable && i.Holder != SettingHeldByOwner {
				write = append(write, i.Key)
			}
		}
		return write, nil
	})
}

func (s *Store) recordSettingIntentTx(ctx context.Context, tx *sql.Tx, projectID, actor string, answer SettingAnswer, keys []string, choose func(settingHistory, []SettingIntent) ([]string, error)) error {
	h, err := readSettingHistory(ctx, tx, projectID)
	if err != nil {
		return err
	}
	var named []SettingIntent
	for _, key := range keys {
		i, ok := h.intents.Find(key)
		if !ok {
			return fmt.Errorf("%w: %s is not a setting Marshal can choose", model.ErrInvalid, settingscatalog.Canonical(key))
		}
		named = append(named, i)
	}
	write, err := choose(h, named)
	if err != nil || len(write) == 0 {
		return err
	}
	values := map[string]string{}
	for _, key := range write {
		values[key] = ownSettingValue(h.settings, key)
	}
	revision := h.intents.Revision
	event := model.Event{
		ID:   fmt.Sprintf("settings-intent:%x:%d:%d", sha256.Sum256([]byte(projectID)), revision, h.records+1),
		Type: settingIntentEvent, ProjectID: projectID, AggregateRevision: revision, Timestamp: time.Now().UTC(),
		Data: map[string]any{"format": settingIntentFormat, "answer": answer, "actor": actor, "values": values},
	}
	return s.appendEventTx(ctx, tx, event)
}

// ownSettingValue is the value a project saved for a setting beyond what every
// project saves, or blank. The whole settings record is saved at once, so a
// value equal to the one a new project starts with shows no choice, and neither
// does a field that an older version did not have.
func ownSettingValue(s marshal.Settings, key string) string {
	raw, err := settingscatalog.Get(s, key)
	if err != nil {
		return ""
	}
	if settingscatalog.IsWorkerDefaultKey(key) {
		if !workerDefaultSaved(s, key) {
			return ""
		}
		return raw
	}
	defaults := marshal.DefaultSettings()
	if def, _ := settingscatalog.Get(defaults, key); raw == def ||
		raw == "" && settingscatalog.Effective(s, key) == settingscatalog.Effective(defaults, key) {
		return ""
	}
	return raw
}

// workerDefaultSaved reports whether a worker model or effort has an entry of
// its own. It has one even when it names the built-in model or none.
func workerDefaultSaved(s marshal.Settings, key string) bool {
	reset := s
	if provider, ok := strings.CutSuffix(key, "-worker-model"); ok {
		err := reset.SetWorkerDefaultModel(provider, "default")
		return err != nil || reset.WorkerModels != s.WorkerModels
	}
	err := reset.SetWorkerDefaultEffort(strings.TrimSuffix(key, "-worker-effort"), "default")
	return err != nil || reset.WorkerEfforts != s.WorkerEfforts
}

// settingEvidence is what the history says about one setting so far.
type settingEvidence struct {
	revision int64 // of the latest change or answer
	at       time.Time
	ownerSet bool // the latest change is the owner's
	answer   SettingAnswer
	value    string // its own value when Marshal was allowed to decide
	offered  bool
}

// set notes a change. It ends the permission for Marshal to decide, but not the
// owner's wish to keep the setting.
func (e *settingEvidence) set(revision int64, at time.Time, byOwner bool) {
	e.revision, e.at, e.ownerSet = revision, at, byOwner
	if e.answer == SettingAnswerMarshalDecides {
		e.answer = ""
	}
}

type settingHistory struct {
	settings marshal.Settings
	intents  SettingIntents
	records  int // answers and offers recorded so far
	// explained holds the settings revisions of which it is known what they
	// changed.
	explained map[int64]bool
}

// explainedSince reports whether it is known what every save after a revision
// changed. Saving the same value again raises the revision without a change in
// the history, and it may have been the owner's choice for any setting.
func (h *settingHistory) explainedSince(revision int64) bool {
	for r := h.intents.Revision; r > revision; r-- {
		if !h.explained[r] {
			return false
		}
	}
	return true
}

func readSettingHistory(ctx context.Context, tx *sql.Tx, projectID string) (settingHistory, error) {
	h := settingHistory{settings: marshal.DefaultSettings(), explained: map[int64]bool{}}
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT data_json, revision FROM marshal_settings WHERE project_id=?`, projectID).Scan(&raw, &h.intents.Revision)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return h, fmt.Errorf("read settings: %w", err)
	default:
		h.settings = marshal.Settings{}
		if err := json.Unmarshal([]byte(raw), &h.settings); err != nil {
			return h, fmt.Errorf("decode settings: %w", err)
		}
	}
	evidence, readable, err := h.readEvents(ctx, tx, projectID)
	if err != nil {
		return h, fmt.Errorf("read settings history: %w", err)
	}
	if err := h.readWebChoices(ctx, tx, projectID, evidence); err != nil {
		return h, fmt.Errorf("read Web Board receipts: %w", err)
	}
	for _, d := range settingscatalog.Catalogue() {
		if !d.Policy.Decider.Automatic() || d.LockReason != "" {
			continue
		}
		e := evidence.of(d.Key)
		i := SettingIntent{Key: d.Key, Holder: SettingHeldByOwner, Offered: e.offered}
		own := ownSettingValue(h.settings, d.Key)
		switch {
		case !readable:
			i.Reason = SettingIntentUnreadable
		case e.answer == SettingAnswerKeep:
			i.Reason = SettingIntentKept
		case e.answer == SettingAnswerMarshalDecides && e.value == own && h.explainedSince(e.revision):
			i.Holder, i.Reason = SettingHeldByMarshal, SettingIntentHandedOver
		case e.ownerSet:
			i.Reason = SettingIntentSet
		case own != "":
			i.Reason = SettingIntentSaved
		default:
			i.Holder, i.Reason = SettingUndecided, SettingIntentNone
		}
		h.intents.Settings = append(h.intents.Settings, i)
	}
	return h, nil
}

type settingEvidences map[string]*settingEvidence

func (m settingEvidences) of(key string) *settingEvidence {
	key = settingscatalog.Canonical(key)
	if m[key] == nil {
		m[key] = &settingEvidence{}
	}
	return m[key]
}

// readEvents reads all changes and answers in the order they were written. It
// reports false when one of them cannot be understood.
func (h *settingHistory) readEvents(ctx context.Context, tx *sql.Tx, projectID string) (settingEvidences, bool, error) {
	evidence, readable := settingEvidences{}, true
	rows, err := tx.QueryContext(ctx, `SELECT event_type, aggregate_revision, timestamp, data_json FROM audit_events
		WHERE project_id=? AND event_type IN ('marshal.settings.changed', ?) ORDER BY rowid`, projectID, settingIntentEvent)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, stamp, raw string
		var revision int64
		if err := rows.Scan(&kind, &revision, &stamp, &raw); err != nil {
			return nil, false, err
		}
		at, _ := time.Parse(time.RFC3339Nano, stamp)
		if kind == settingIntentEvent {
			h.records++
			var r settingIntentRecord
			if json.Unmarshal([]byte(raw), &r) != nil || r.Format != settingIntentFormat ||
				!slices.Contains([]SettingAnswer{SettingAnswerKeep, SettingAnswerMarshalDecides, settingOffered}, r.Answer) {
				readable = false
				continue
			}
			for key, value := range r.Values {
				e := evidence.of(key)
				e.offered = true
				if r.Answer != settingOffered {
					e.revision, e.at, e.answer, e.value = revision, at, r.Answer, value
				}
			}
			continue
		}
		var c SettingChange
		if json.Unmarshal([]byte(raw), &c) != nil || c.Key == "" {
			readable = false
			continue
		}
		h.explained[revision] = true
		// The system only carries values over; that is nobody's choice.
		if c.Actor != "system" {
			evidence.of(c.Key).set(revision, at, c.Actor == "owner")
		}
	}
	return evidence, readable, rows.Err()
}

// readWebChoices adds the owner's Web Board edits that saved the value a setting
// already had. They leave a receipt but no change in the history.
func (h *settingHistory) readWebChoices(ctx context.Context, tx *sql.Tx, projectID string, evidence settingEvidences) error {
	rows, err := tx.QueryContext(ctx, `SELECT json_extract(intent,'$.key'), json_extract(receipt,'$.revision'), created FROM web_settings_actions
		WHERE project_id=? AND owner='owner' AND status='applied' AND json_extract(intent,'$.op')='settings/set' ORDER BY created, rowid`, projectID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var revision, created int64
		if err := rows.Scan(&key, &revision, &created); err != nil {
			return err
		}
		h.explained[revision] = true
		at := time.Unix(created, 0)
		for _, key := range webChoiceKeys(key) {
			e := evidence.of(key)
			// Saving the same model again does not raise the revision, so then
			// the time decides.
			if revision > e.revision || revision == e.revision && created > e.at.Unix() {
				e.set(revision, at, true)
			}
		}
	}
	return rows.Err()
}

// webChoiceKeys names the settings that one Web Board choice saves.
func webChoiceKeys(key string) []string {
	if key == settingscatalog.MarshalChoiceKey {
		return []string{settingscatalog.MarshalModelKey, settingscatalog.MarshalEffortKey}
	}
	if provider := settingscatalog.WorkerChoiceProvider(key); provider != "" {
		return []string{provider + "-worker-model", provider + "-worker-effort"}
	}
	return []string{key}
}
