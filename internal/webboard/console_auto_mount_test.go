package webboard

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestConsoleAutoAssets(t *testing.T) {
	s := Server{port: "8080"}
	handler := s.Handler()
	for _, name := range []string{"console-auto.js", "console-auto-adapter.js", "console-auto.css"} {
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

func TestConsoleAutoMount(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-auto-mount.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console auto mount: %v\n%s", err, out)
	}
}

// TestConsoleAutoMode presses the status line's mode beside a finished goal.
func TestConsoleAutoMode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-auto-mode.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console auto mode: %v\n%s", err, out)
	}
}
