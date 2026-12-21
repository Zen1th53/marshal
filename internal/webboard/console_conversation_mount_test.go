package webboard

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
)

func TestConsoleConversationAssets(t *testing.T) {
	s := Server{port: "8080"}
	handler := s.Handler()
	for _, name := range []string{"console-thread.js", "console-composer.js", "console-conversation.js", "console-thread.css", "console-composer.css"} {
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

func TestConsoleConversationMount(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/console-conversation-mount.cjs").CombinedOutput(); err != nil {
		t.Fatalf("console conversation mount: %v\n%s", err, out)
	}
}
