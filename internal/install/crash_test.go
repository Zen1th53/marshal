package install

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCrashIsSafeDuringDelivery(t *testing.T) {
	for _, choice := range []string{"once", "always"} {
		t.Run(choice, func(t *testing.T) {
			mode := ""
			if choice == "always" {
				mode = choice
			}
			h, n, _ := connected(t, &mode)
			leaveCrash(t, n.Folder)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if _, err := os.Stat(filepath.Join(n.Folder, "crash-1.trace")); err != nil {
					t.Error("trace retired before delivery")
				}
				files, _ := filepath.Glob(filepath.Join(n.Folder, "report-*.json"))
				if len(files) != 1 {
					t.Error("missing local copy during delivery")
				}
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer server.Close()
			n.ReportAddress = server.URL
			h.Connect(n)
			q, o := h.Crashed(t.Context())
			if (q != nil) != (choice == "once") {
				t.Fatal("unexpected consent question state")
			}
			if q != nil {
				answer := h.AnswerCrash(t.Context(), q.ID, "once")
				o = &answer
			}
			if o == nil || o.Sent || o.File == "" {
				t.Fatal(o)
			}
			body, err := os.ReadFile(o.File)
			if err != nil || !bytes.Contains(body, []byte(`"version": "unknown"`)) {
				t.Error("legacy crash attributed to current build")
			}
			if _, err := os.Stat(filepath.Join(n.Folder, "crash-1.trace")); !os.IsNotExist(err) {
				t.Error("saved trace still pending")
			}
		})
	}
}

func TestCrashKeepsProducingBuild(t *testing.T) {
	h, n, got := connected(t, new(string))
	h.reporter.Version, h.reporter.Commit = "1.1.0", "abcdef"
	stop, err := h.WatchCrashes()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	files, _ := filepath.Glob(filepath.Join(n.Folder, "crash-*.trace"))
	if len(files) != 1 {
		t.Fatal("missing armed trace")
	}
	header, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(n.Folder, "crash-old.trace"), append(header, "panic: test\n"...), 0600); err != nil {
		t.Fatal(err)
	}
	h.reporter.Version, h.reporter.Commit = "1.1.1", "123456"
	q, _ := h.Crashed(t.Context())
	if q == nil {
		t.Fatal("missing question")
	}
	if q.Fields[2].Value != "1.1.0 abcdef" {
		t.Error("wrong preview build")
	}
	if o := h.AnswerCrash(t.Context(), q.ID, "once"); !o.Sent || len(*got) != 1 || !strings.Contains((*got)[0].body, `"version":"1.1.0","commit":"abcdef"`) {
		t.Error("wrong report build")
	}
}

func TestFailedCrashSaveLeavesTraceForRetry(t *testing.T) {
	h, n, _ := connected(t, new(string))
	leaveCrash(t, n.Folder)
	q, _ := h.Crashed(t.Context())
	if q == nil {
		t.Fatal("missing question")
	}
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	// A regular file cannot hold the approved report.
	h.reporter.Folder = filepath.Join(n.Folder, "crash-1.trace")
	o := h.AnswerCrash(t.Context(), q.ID, "once")
	if o.Sent || o.File != "" || strings.Contains(o.Sentence, "already") {
		t.Fatal(o)
	}
	h.reporter.Folder = n.Folder
	if _, saved := h.Crashed(t.Context()); saved == nil || saved.File == "" {
		t.Fatal("lost trace after write failure")
	}
}

func TestCrashAnswerLeavesReplacementAlone(t *testing.T) {
	h, n, got := connected(t, new(string))
	leaveCrash(t, n.Folder)
	q, _ := h.Crashed(t.Context())
	if q == nil {
		t.Fatal("missing question")
	}
	path := filepath.Join(n.Folder, "crash-1.trace")
	if err := os.WriteFile(path, []byte("panic: different crash\n"), 0600); err != nil {
		t.Fatal(err)
	}
	o := h.AnswerCrash(t.Context(), q.ID, "once")
	if len(*got) != 0 || strings.Contains(o.Sentence, "already") {
		t.Fatal(o)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}
