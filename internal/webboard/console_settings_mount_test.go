package webboard

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestConsoleSettingsAssets(t *testing.T) {
	s := Server{port: "8080"}
	handler := s.Handler()
	for _, name := range []string{"console-settings.js", "console-settings-adapter.js", "console-settings.css"} {
		want, err := pageFS.ReadFile("page/" + name)
		if err != nil {
			t.Fatal(err)
		}
		mime := "text/javascript; charset=utf-8"
		if strings.HasSuffix(name, ".css") {
			mime = "text/css; charset=utf-8"
		}
		req := httptest.NewRequest(http.MethodGet, "/"+name, nil)
		req.Host = "localhost:" + s.port
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != mime || !bytes.Equal(w.Body.Bytes(), want) {
			t.Errorf("%s returned %d %q (%d bytes)", name, w.Code, w.Header().Get("Content-Type"), w.Body.Len())
		}
	}
}

func TestConsoleSettingsMount(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	cmd := exec.Command(node, "testdata/console-settings-mount.cjs")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("console settings mount: %v\n%s", err, out)
	}
}
