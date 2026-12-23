package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// SettingChange is a committed change, identified independently of its delivery.
type SettingChange = settingscatalog.Change

// SetMarshalSettingsAs commits settings and their audit facts in the same CAS transaction.
// Actor must come from the authenticated caller, never from a proposed setting value.
func (s *Store) SetMarshalSettingsAs(ctx context.Context, projectID string, settings marshal.Settings, expected int64, actor string) (int64, error) {
	revision, _, err := s.CommitMarshalSettings(ctx, projectID, settings, expected, actor)
	return revision, err
}

// CommitMarshalSettings returns receipts only after their transaction commits.
func (s *Store) CommitMarshalSettings(ctx context.Context, projectID string, settings marshal.Settings, expected int64, actor string) (int64, []SettingChange, error) {
	if projectID == "" || actor == "" {
		return 0, nil, fmt.Errorf("%w: missing settings identity", model.ErrInvalid)
	}
	if err := settings.Validate(); err != nil {
		return 0, nil, fmt.Errorf("%w: %w", model.ErrInvalid, err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	next, changes, err := s.commitMarshalSettingsTx(ctx, tx, projectID, settings, expected, actor)
	if err != nil {
		return 0, nil, err
	}
	if err = tx.Commit(); err != nil {
		return 0, nil, err
	}
	return next, changes, nil
}

// ErrSettingsHistory says that entries of the settings history cannot be read.
var ErrSettingsHistory = errors.New("a part of the settings history cannot be read")

// MarshalSettingsChanges returns a bounded, newest-first history. With
// ErrSettingsHistory it is the readable part: enough to show, but nothing may be
// decided from it, because the entry that is missing can be the newest one.
func (s *Store) MarshalSettingsChanges(ctx context.Context, projectID string) ([]SettingChange, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT data_json FROM audit_events WHERE project_id=? AND event_type='marshal.settings.changed' ORDER BY timestamp DESC, event_id LIMIT 100`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SettingChange{}
	var unread error
	for rows.Next() {
		var raw []byte
		var c SettingChange
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &c); err != nil {
			unread = fmt.Errorf("%w: %w", ErrSettingsHistory, err)
			continue
		}
		out = append(out, c.ForAudit())
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return out, unread
}

func (s *Store) commitMarshalSettingsTx(ctx context.Context, tx *sql.Tx, projectID string, settings marshal.Settings, expected int64, actor string) (int64, []SettingChange, error) {
	old := marshal.DefaultSettings()
	var raw string
	var current int64
	err := tx.QueryRowContext(ctx, "SELECT data_json, revision FROM marshal_settings WHERE project_id=?", projectID).Scan(&raw, &current)
	if err == nil {
		old = marshal.Settings{}
		if err = json.Unmarshal([]byte(raw), &old); err != nil {
			return 0, nil, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, nil, err
	}
	if !ownerOrSystem(actor) && current != expected {
		// Against newer settings, an old proposal would look like an attempt
		// to undo what the owner changed meanwhile.
		return 0, nil, fmt.Errorf("%w: marshal_settings revision %d, expected %d", model.ErrConflict, current, expected)
	}
	before := old
	if marshal.AutoLocked() {
		if settings.WorkMode == marshal.WorkModeAuto && old.WorkMode != marshal.WorkModeAuto {
			return 0, nil, marshal.ErrAutoLocked
		}
		// While Auto is locked the project is in Manual already. Any saved
		// setting saves that mode, and it is nobody's change to refuse.
		settings.WorkMode, before.WorkMode = marshal.WorkModeManual, marshal.WorkModeManual
	}
	if err := checkSettingsAuthority(actor, before, settings); err != nil {
		return 0, nil, err
	}
	if err := checkOutsidePrograms(actor, before, settings); err != nil {
		return 0, nil, err
	}
	if settings.WorkMode != before.WorkMode {
		if err := checkWorkModeUnlocked(ctx, tx, projectID); err != nil {
			return 0, nil, err
		}
	}
	next, err := marshalWriteTx(ctx, tx, "marshal_settings", []string{"project_id"}, []any{projectID}, settings, expected)
	if err != nil {
		return 0, nil, err
	}
	changes := []SettingChange{}
	for _, d := range settingscatalog.Catalogue() {
		before, _ := settingscatalog.Get(old, d.Key)
		after, _ := settingscatalog.Get(settings, d.Key)
		if before == after {
			continue
		}
		id := fmt.Sprintf("settings:%x:%d:%s", sha256.Sum256([]byte(projectID)), next, d.Key)
		change := (SettingChange{ID: id, Revision: next, Key: d.Key, Old: before, New: after, Actor: actor, At: time.Now().UTC(), Scope: d.Scope, Applies: d.Applies}).ForAudit()
		if settingscatalog.IsWorkerDefaultKey(d.Key) {
			change.OldSaved = settingscatalog.OldSavedDefault
			if workerDefaultSaved(old, d.Key) {
				change.OldSaved = settingscatalog.OldSavedOwn
			}
		}
		changes = append(changes, change)
		data := map[string]any{"id": change.ID, "revision": next, "key": d.Key, "old": change.Old, "new": change.New, "actor": actor, "at": change.At, "scope": d.Scope, "applies": d.Applies}
		if change.OldSaved != "" {
			data["old_saved"] = change.OldSaved
		}
		err = s.appendEventTx(ctx, tx, model.Event{ID: id, Type: "marshal.settings.changed", ProjectID: projectID, AggregateRevision: next, Timestamp: change.At, Data: data})
		if err != nil {
			return 0, nil, err
		}
	}
	return next, changes, nil
}
