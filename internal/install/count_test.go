package install_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/install"
)

func TestCountChoiceAcrossWindows(t *testing.T) {
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("sent without permission") }))
	defer server.Close()
	n := install.Needs{Folder: t.TempDir(), CountAddress: server.URL, CountEnabled: func() bool { return true }}
	web, terminal := install.New(), install.New()
	web.Connect(n)
	terminal.Connect(n)
	ctx := context.Background()
	web.StartCount(ctx)
	q := web.CountChoice()
	if q.Question == "" || q.Yes != "Yes" || q.No != "No" || q != terminal.CountChoice() {
		t.Fatalf("missing common question: %+v", q)
	}
	for _, word := range []string{"installation ID", "public key", "version", "operating system", "processor", "start", "projects", "code", "prompts", "files", "Settings"} {
		if !strings.Contains(q.Question, word) {
			t.Errorf("missing %s", word)
		}
	}
	if err := web.SetCount(ctx, false); err != nil {
		t.Fatal(err)
	}
	terminal.StartCount(ctx)
	if got := terminal.CountChoice(); got.Question != "" || got.Enabled {
		t.Fatalf("forgot No: %+v", got)
	}
}
