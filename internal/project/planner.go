package project

import (
	"os"

	"github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/statepath"
)

// SavedPlanner falls back to the original project default on older installations.
// A plain OpenCode session can remain the default for provider-neutral commands.
func SavedPlanner(root string) string {
	if root == "" {
		return ""
	}
	for _, file := range []string{"marshal-provider", "default-provider"} {
		path := statepath.Path(root, file)
		if statepath.CheckPath(root, path) != nil {
			continue
		}
		data, err := os.ReadFile(path)
		if err == nil && provider.CanBeMarshal(string(data)) {
			spec, _ := provider.Lookup(string(data))
			return spec.ID
		}
	}
	return ""
}
