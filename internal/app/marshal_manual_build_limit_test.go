package app

import (
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/marshal"
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// A Manual build gets 60 minutes by default; the owner's setting wins over
// MARSHAL_ROLE_TURN_TIMEOUT, which still applies when no setting is saved.
// Other Manual steps keep the role turn limit.
func TestManualBuildLimitDefaultSettingAndEnvironment(t *testing.T) {
	ctx := t.Context()
	service := &MarshalService{}
	t.Setenv(marshalRoleTurnTimeoutEnv, "")
	if got := service.manualBuildLimit(ctx); got != 60*time.Minute {
		t.Fatalf("default Manual build limit = %s, want 60m", got)
	}
	if got := marshalRoleTurnTimeout(); got != defaultMarshalRoleTurnTimeout {
		t.Fatalf("role turn limit = %s, want it unchanged", got)
	}
	t.Setenv(marshalRoleTurnTimeoutEnv, "30m")
	if got := service.manualBuildLimit(ctx); got != 30*time.Minute {
		t.Fatalf("Manual build limit with %s=30m = %s", marshalRoleTurnTimeoutEnv, got)
	}
	if _, err := settingscatalog.Apply(marshal.DefaultSettings(), "manual-build-minutes", "0"); err == nil {
		t.Fatal("a zero build limit was accepted")
	}
	next, err := settingscatalog.Apply(marshal.DefaultSettings(), "manual-build-minutes", "90")
	if err != nil || next.ManualBuildMinutes != 90 {
		t.Fatalf("/marshal settings manual-build-minutes 90 = %d, %v", next.ManualBuildMinutes, err)
	}
	if row := findPolicyRow(SettingsPolicies(), "role-turn-timeout"); !strings.Contains(row.LockedReason, "MARSHAL_ROLE_TURN_TIMEOUT") || !strings.Contains(row.LockedReason, "manual-build-minutes") {
		t.Fatalf("role-turn-timeout row tells the owner %q", row.LockedReason)
	}
	timeout := &ManualBuildTimeoutError{TaskID: "T2", Limit: time.Hour, KeptWork: "/work/T2"}
	if text := timeout.Error(); !strings.Contains(text, "1h") || !strings.Contains(text, "/work/T2") || !strings.Contains(text, "/marshal build T2") || !strings.Contains(text, "manual-build-minutes") || strings.Contains(text, "deadline exceeded") {
		t.Fatalf("timeout message = %q", text)
	}
}

func findPolicyRow(rows []settingscatalog.Row, key string) settingscatalog.Row {
	for _, row := range rows {
		if row.Key == key {
			return row
		}
	}
	return settingscatalog.Row{}
}
