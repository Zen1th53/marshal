package mcp

import (
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/auth"
)

func TestLegacyLearningToolsAreAbsent(t *testing.T) {
	server := NewServer(nil)
	for _, tool := range server.listTools() {
		if strings.HasPrefix(tool.Name, "process07_") {
			t.Errorf("legacy learning tool is still advertised: %s", tool.Name)
		}
	}
	for _, name := range []string{"process07_memory_commit", "process07_memory_search", "process07_memory_history", "process07_routing_trust", "process07_playbooks"} {
		if _, err := server.dispatchTool(t.Context(), auth.Principal{ID: "owner", Kind: auth.KindLocalUser}, name, nil); err == nil || !strings.Contains(err.Error(), "unknown tool") {
			t.Errorf("dispatch %s = %v, want unknown tool", name, err)
		}
	}

}
