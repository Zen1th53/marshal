package app

import (
	"github.com/Zen1th53/marshal/internal/settingscatalog"
)

// SettingsPolicies exposes runtime constants without inventing writable settings.
func SettingsPolicies() []settingscatalog.Row {
	rows := settingscatalog.PolicyRows()
	rows = append(rows, editionSettingsPolicies()...)
	rows = append(rows, settingscatalog.Row{Key: "role-turn-timeout", Value: defaultMarshalRoleTurnTimeout.String(), Effective: marshalRoleTurnTimeout().String(), Next: marshalRoleTurnTimeout().String(), Scope: "launch", Applies: "next role turn", Source: "environment or runtime default", Help: "Limit of one Marshal turn and of a Manual review, merge or check. Set MARSHAL_ROLE_TURN_TIMEOUT (for example 30m) before launching Marshal. A Manual build has its own limit: /marshal settings manual-build-minutes <minutes>.", LockedReason: "set by MARSHAL_ROLE_TURN_TIMEOUT before launch; for a Manual build use /marshal settings manual-build-minutes <minutes>"})
	return rows
}
