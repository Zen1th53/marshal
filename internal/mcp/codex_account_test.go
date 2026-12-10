package mcp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
)

func TestMarshalStatusShowsPlannerCodexAccountAndLimits(t *testing.T) {
	home := t.TempDir()
	codex := filepath.Join(home, ".codex-work")
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", codex)
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	now := time.Now().Add(-time.Minute).UTC()
	day := filepath.Join(codex, "sessions", now.Format("2006/01/02"))
	if err := os.MkdirAll(day, 0700); err != nil {
		t.Fatal(err)
	}
	record := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","primary":{"used_percent":47,"window_minutes":300,"resets_at":%d}}}}`+"\n",
		now.Format(time.RFC3339), now.Add(time.Hour).Unix())
	if err := os.WriteFile(filepath.Join(day, "rollout-"+now.Format("2006-01-02T15-04-05")+"-s.jsonl"), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	root := runtimeRepo(t).Path()
	if _, err := app.Bootstrap(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	rt, err := app.OpenWithOptions(t.Context(), root, app.Options{ClientOnly: true, DeferKnowledgeIndex: true})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	server := NewServer(rt)
	server.role = "marshal"
	value, err := server.marshalStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var status app.Status
	if err := json.Unmarshal(data, &status); err != nil {
		t.Fatal(err)
	}
	account := status.CodexAccount
	if account == nil || account.Label != "~/.codex-work" || len(account.Windows) != 1 || account.Windows[0].LeftPercent != 53 || strings.Contains(string(data), codex) {
		t.Fatalf("planner status: %s", data)
	}
	summary := server.marshalResultContent("marshal_status", string(data))[0]["text"].(string)
	if !strings.Contains(summary, "~/.codex-work") || !strings.Contains(summary, "53% left") {
		t.Fatalf("planner summary: %s", summary)
	}
	server.role = "worker"
	value, err = server.marshalStatus(t.Context())
	if err != nil || value.(app.Status).CodexAccount != nil {
		t.Fatalf("worker status exposed planner account: %+v %v", value, err)
	}
}
