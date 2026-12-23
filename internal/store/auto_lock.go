package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
)

const autoLockNoticeEvent = "marshal.auto.locked"

// MoveAutoProjectToManual saves Manual for a project that is in Auto while
// Auto is locked, with the change in the settings history. A project without
// saved settings is in Auto once it has a goal or a run; a new one is still
// asked for its mode. It reports whether the mode changed.
func (s *Store) MoveAutoProjectToManual(ctx context.Context, projectID string) (bool, error) {
	if !marshal.AutoLocked() {
		return false, nil
	}
	asks, err := s.ProjectNeedsWorkModeChoice(ctx, projectID)
	if err != nil || asks {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	settings := marshal.DefaultSettings()
	var raw string
	var revision int64
	err = tx.QueryRowContext(ctx, `SELECT data_json, revision FROM marshal_settings WHERE project_id=?`, projectID).Scan(&raw, &revision)
	if err == nil {
		settings = marshal.Settings{}
		err = json.Unmarshal([]byte(raw), &settings)
	} else if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return false, err
	}
	if settings.EffectiveWorkMode() == marshal.WorkModeManual {
		return false, nil
	}
	settings.WorkMode = marshal.WorkModeManual
	if _, _, err := s.commitMarshalSettingsTx(ctx, tx, projectID, settings, revision, "system"); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// RecordAutoLockNotice keeps what the owner is told about a project that was
// moved out of Auto, until a Board has shown it.
func (s *Store) RecordAutoLockNotice(ctx context.Context, projectID, text string, at time.Time) error {
	id, err := model.NewID("auto-locked-")
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.appendEventTx(ctx, tx, model.Event{ID: id, Type: autoLockNoticeEvent, ProjectID: projectID, Timestamp: at.UTC(), Data: map[string]any{"text": text}}); err != nil {
		return err
	}
	return tx.Commit()
}

// AutoLockNotice returns the newest such notice; its ID is empty when there is
// none.
func (s *Store) AutoLockNotice(ctx context.Context, projectID string) (id, text string, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT event_id, COALESCE(json_extract(data_json, '$.text'), '') FROM audit_events
		WHERE project_id=? AND event_type=? ORDER BY rowid DESC LIMIT 1`, projectID, autoLockNoticeEvent).Scan(&id, &text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("read the Auto notice: %w", err)
	}
	return id, text, nil
}
