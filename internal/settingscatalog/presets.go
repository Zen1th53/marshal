package settingscatalog

import "github.com/Zen1th53/marshal/internal/marshal"

type presetEntry struct {
	key   string
	value string
}

func presetEntries(name string) []presetEntry {
	switch name {
	case "fast":
		return []presetEntry{
			{key: "control", value: string(marshal.ControlFree)},
			{key: "cross-review", value: string(marshal.CrossReviewOff)},
			{key: "design-review", value: string(marshal.DesignReviewOff)},
			{key: "architecture-conformance", value: string(marshal.ConformanceWarn)},
		}
	case "balanced":
		return []presetEntry{
			{key: "control", value: string(marshal.ControlFree)},
			{key: "cross-review", value: string(marshal.CrossReviewRequired)},
			{key: "design-review", value: string(marshal.DesignReviewOnDemand)},
			{key: "architecture-conformance", value: string(marshal.ConformanceEnforce)},
		}
	case "strict":
		return []presetEntry{
			{key: "control", value: string(marshal.ControlStrict)},
			{key: "cross-review", value: string(marshal.CrossReviewRequired)},
			{key: "design-review", value: string(marshal.DesignReviewRequired)},
			{key: "architecture-conformance", value: string(marshal.ConformanceEnforce)},
		}
	default:
		return nil
	}
}

// PresetFor identifies whether settings match a built-in preset or custom.
func PresetFor(s marshal.Settings) string {
	for _, name := range []string{"balanced", "strict", "fast"} {
		entries := presetEntries(name)
		matched := true
		for _, entry := range entries {
			if Effective(s, entry.key) != entry.value {
				matched = false
				break
			}
		}
		if matched {
			return name
		}
	}
	return "custom"
}
