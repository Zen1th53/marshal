package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/statepath"
	"github.com/Zen1th53/marshal/internal/store"
)

const (
	legacyThermalObject = "/marshal settings global-cap "
	legacyThermalScope  = "this project, next Marshal run"
	legacyThermalReason = "halve lanes"
)

type thermalRepairStore interface {
	GetMarshalSettings(ctx context.Context, projectID string) (store.MarshalRecord[marshal.Settings], error)
	MarshalSettingsChanges(ctx context.Context, projectID string) ([]store.SettingChange, error)
	ListEvents(ctx context.Context) ([]model.Event, error)
}

// RepairLegacyThermalCap reports a global-cap value that an earlier release
// may have saved for the thermal guard. Ambiguous values are left for review.
func RepairLegacyThermalCap(ctx context.Context, st thermalRepairStore, projectID string) (restored bool, notice string, err error) {
	rec, err := st.GetMarshalSettings(ctx, projectID)
	if err != nil {
		return false, "", err
	}
	cur := projectGlobalCap(rec.Value)
	if cur == 0 {
		return false, "", nil
	}
	all, err := st.MarshalSettingsChanges(ctx, projectID)
	if err != nil {
		return false, "", err
	}
	var caps []store.SettingChange
	for _, change := range all {
		if change.Key == "global-cap" {
			caps = append(caps, change)
		}
	}
	events, err := st.ListEvents(ctx)
	if err != nil {
		return false, "", err
	}
	var lowered []time.Time
	for _, event := range events {
		if event.Type != "PERMISSION_DECIDED" || event.ProjectID != projectID || event.Data["requester"] != "host-watch" || event.Data["allow"] != true {
			continue
		}
		object, _ := event.Data["object"].(string)
		scope, _ := event.Data["scope"].(string)
		reason, _ := event.Data["reason"].(string)
		if object == legacyThermalObject+strconv.Itoa(cur) && strings.HasPrefix(scope, legacyThermalScope) && strings.Contains(reason, legacyThermalReason) {
			lowered = append(lowered, event.Timestamp)
		}
	}
	if len(lowered) == 0 {
		return false, "", nil
	}
	notice = fmt.Sprintf("global-cap %d may be a lane cap the thermal guard saved in an earlier session; check it with /marshal settings global-cap", cur)
	if len(caps) == 0 || caps[0].New != strconv.Itoa(cur) {
		for _, at := range lowered {
			if len(caps) == 0 || at.After(caps[0].At) {
				return false, notice, nil
			}
		}
		return false, "", nil
	}
	latest := caps[0]
	thermal := false
	for _, at := range lowered {
		if !at.After(latest.At) && (len(caps) == 1 || at.After(caps[1].At)) {
			thermal = true
		}
	}
	if !thermal {
		return false, "", nil
	}
	return false, notice, nil
}

func ThermalRepairNoticePath(root string) string {
	return filepath.Join(root, statepath.DirName, "thermal-cap-notice")
}

// ThermalRepairOnce emits a repair notice once per settings revision.
func ThermalRepairOnce(root string, revision int64, notice string) string {
	if notice == "" || root == "" {
		return ""
	}
	path := ThermalRepairNoticePath(root)
	if statepath.CheckPath(root, path) != nil {
		return ""
	}
	mark := strconv.FormatInt(revision, 10)
	if data, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(data)) == mark {
		return ""
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err := os.WriteFile(path, []byte(mark+"\n"), 0o600); err != nil {
		return ""
	}
	return notice
}

// RepairThermalCap runs the persisted repair check for this runtime's project.
func (r *Runtime) RepairThermalCap(ctx context.Context) string {
	if r == nil {
		return ""
	}
	service := r.Marshal()
	if service == nil || service.Store == nil {
		return ""
	}
	restored, notice, err := RepairLegacyThermalCap(ctx, service.Store, service.ProjectID)
	if err != nil {
		return ""
	}
	if restored {
		return "restored global-cap saved by the thermal guard in an earlier session"
	}
	if notice == "" {
		return ""
	}
	record, err := service.Store.GetMarshalSettings(ctx, service.ProjectID)
	if err != nil {
		return ""
	}
	return ThermalRepairOnce(r.ProjectRoot(), record.Revision, notice)
}
