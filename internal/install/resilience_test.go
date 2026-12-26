package install

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestConsentBelongsToPreview(t *testing.T) {
	mode := ""
	a, n, got := connected(t, &mode)
	b := New()
	b.Connect(n)
	leaveCrash(t, n.Folder)
	q, _ := a.Crashed(t.Context())
	other, _ := b.Crashed(t.Context())
	b.AnswerCrash(t.Context(), other.ID, "never")
	a.AnswerCrash(t.Context(), q.ID, "always")
	if mode != "never" {
		t.Error("old answer changed refusal")
	}
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	d, _ := a.PrepareReportWithContact("local only", "")
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "")
	if o := a.SendBugReport(t.Context(), d.ID); o.Sent || o.File == "" || len(*got) != 0 {
		t.Error("sent a local preview")
	}
}

func TestNewCrashAtSamePathNeedsFreshConsent(t *testing.T) {
	h, n, got := connected(t, new(string))
	leaveCrash(t, n.Folder)
	q, _ := h.Crashed(t.Context())
	if err := os.WriteFile(filepath.Join(n.Folder, "crash-1.trace"), []byte("panic: send on closed channel\n"), 0600); err != nil {
		t.Fatal(err)
	}
	next, _ := h.Crashed(t.Context())
	if next == nil || next.ID == q.ID {
		t.Fatal("reused old preview")
	}
	h.AnswerCrash(t.Context(), q.ID, "always")
	if o := h.AnswerCrash(t.Context(), next.ID, "once"); !o.Sent || len(*got) != 1 || !strings.Contains((*got)[0].body, "runtime.send_on_closed_channel") {
		t.Fatal(o)
	}
}

func TestDraftSurvivesRefusedSave(t *testing.T) {
	h, n, _ := connected(t, new(string))
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	d, _ := h.PrepareReportWithContact("retry", "")
	file := filepath.Join(n.Folder, "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	h.reporter.Folder = file
	if o := h.SendBugReport(t.Context(), d.ID); o.File != "" || o.Sentence == "" {
		t.Fatal(o)
	}
	if _, err := h.WatchCrashes(); err == nil || strings.Contains(err.Error(), file) {
		t.Error("raw disk error")
	}
	h.reporter.Folder = n.Folder
	o := h.KeepBugReport(d.ID)
	if o.File == "" {
		t.Fatal(o)
	}
	if err := os.WriteFile(o.File, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	again := h.KeepBugReport(d.ID)
	if again.File == o.File || again.Sentence == "" {
		t.Error("claimed damaged file was saved")
	}
}

func TestHistoryDamage(t *testing.T) {
	h, n, _ := connected(t, new(string))
	path := filepath.Join(n.Folder, "reports-sent.jsonl")
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	d, _ := h.PrepareReportWithContact("report", "")
	o := h.KeepBugReport(d.ID)
	data, _ := os.ReadFile(path)
	if string(data) != "{" || !strings.Contains(o.Sentence, "history") {
		t.Fatal(o)
	}
}

func TestLargePreviewAndConcurrentClicks(t *testing.T) {
	if testing.Short() {
		t.SkipNow()
	}
	h, _, got := connected(t, new(string))
	const sample = "Oʻzbek \u040e\u0437\u0431\u0435\u043a \u0420\u0443\u0441\u0441\u043a\u0438\u0439 \U0001f600"
	text := strings.Repeat(sample+"\x00\u202e\n", 32768)
	lines := make([]string, 100000)
	lines[len(lines)-1] = sample
	lines[len(lines)-2] = text
	h.reporter.Lines = func() []string { return lines }
	start := time.Now()
	d, err := h.PrepareReportWithContact(text, sample)
	t.Logf("%d bytes, %d lines in %v", len(text), len(lines), time.Since(start))
	if err != nil {
		t.Fatal(err)
	}
	_, body, err := h.BugReportFile(d.ID)
	if err != nil || !json.Valid(body) || !utf8.Valid(body) || !bytes.Contains(body, []byte(sample)) || strings.ContainsAny(d.Fields[0].Value, "\x00\u202e") || len(d.Fields[0].Value) > 32768 {
		t.Fatal("bad preview")
	}
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() { h.SendBugReport(t.Context(), d.ID) })
	}
	wg.Wait()
	if len(*got) != 1 {
		t.Fatal("duplicate delivery")
	}
}

func TestDamagedCrashIsPreserved(t *testing.T) {
	_, n, got := connected(t, new(string))
	path := filepath.Join(n.Folder, "crash-4.trace")
	for _, part := range []string{"{", "{\"Version\":\npanic: value", "pan"} {
		if err := os.WriteFile(path, []byte(part), 0600); err != nil {
			t.Fatal(err)
		}
		fresh := New()
		fresh.Connect(n)
		q, o := fresh.Crashed(t.Context())
		data, err := os.ReadFile(path)
		if q != nil || o == nil || o.Sentence == "" || err != nil || string(data) != part || len(*got) != 0 {
			t.Fatal("damaged trace was lost or reported")
		}
	}
}

func TestInterruptedReportStages(t *testing.T) {
	_, n, got := connected(t, new(string))
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	for _, name := range []string{"crash-1.new", "reports-sent-2.new", "report-20261201-030405-3.new"} {
		if err := os.WriteFile(filepath.Join(n.Folder, name), []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
		h := New()
		h.Connect(n)
		if q, o := h.Crashed(t.Context()); q != nil || o != nil {
			t.Fatal("partial crash published")
		}
		d, _ := h.PrepareReportWithContact("local", "")
		o := h.KeepBugReport(d.ID)
		data, err := os.ReadFile(o.File)
		if err != nil || !json.Valid(data) || len(*got) != 0 {
			t.Fatal(o)
		}
	}
	fresh := New()
	fresh.Connect(n)
	if len(fresh.EarlierReports()) != 3 {
		t.Fatal("missing completed reports")
	}
}

func TestSameSizeCrashChangeAndConsentFailure(t *testing.T) {
	h, n, got := connected(t, new(string))
	path := filepath.Join(n.Folder, "crash-1.trace")
	if err := os.WriteFile(path, []byte("panic: one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := h.Crashed(t.Context())
	if err := os.WriteFile(path, []byte("panic: two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if o := h.AnswerCrash(t.Context(), q.ID, "always"); o.Sent || len(*got) != 0 {
		t.Fatal(o)
	}
	q, _ = h.Crashed(t.Context())
	h.reporter.Choice = func() (string, error) { return "always", os.ErrPermission }
	if o := h.AnswerCrash(t.Context(), q.ID, "once"); o.Sent || len(*got) != 0 {
		t.Fatal(o)
	}
}

func TestWrappedJournalAndLongCommand(t *testing.T) {
	h, _, _ := connected(t, new(string))
	key := strings.Repeat("x", 43)
	h.reporter.Lines = func() []string { return []string{"http://localhost:80/?t=" + key[:12], key[12:]} }
	d, _ := h.PrepareReportWithContact("curl"+strings.Repeat(" -u sample:hidden", 12), "")
	if strings.Contains(d.Fields[0].Value, "hidden") || strings.Contains(d.Fields[3].Value, key[12:]) {
		t.Fatal("private text remains in preview")
	}
}

func TestManyCrashesAcrossRestarts(t *testing.T) {
	if testing.Short() {
		t.SkipNow()
	}
	mode := "never"
	_, n, got := connected(t, &mode)
	for i := range 1000 {
		path := filepath.Join(n.Folder, fmt.Sprintf("crash-%d.trace", i))
		if err := os.WriteFile(path, []byte("panic: text\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	h := New()
	h.Connect(n)
	q, o := h.Crashed(t.Context())
	t.Logf("1000 repeated traces in %v", time.Since(start))
	fresh := New()
	fresh.Connect(n)
	left, err := os.ReadDir(n.Folder)
	if err != nil || len(left) != 0 || q != nil || o != nil || len(*got) != 0 {
		t.Fatal("crashes left after refusal")
	}
	if q, o := fresh.Crashed(t.Context()); q != nil || o != nil {
		t.Fatal("crash repeated")
	}
}

func TestDuplicateTracesDuringDelivery(t *testing.T) {
	mode := "always"
	h, n, _ := connected(t, &mode)
	for _, file := range []string{"crash-1.trace", "crash-2.trace"} {
		if err := os.WriteFile(filepath.Join(n.Folder, file), []byte("panic: repeat\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) == 1 {
			other := New()
			other.Connect(n)
			other.Crashed(t.Context())
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	n.ReportAddress = server.URL
	h.Connect(n)
	h.Crashed(t.Context())
	if count.Load() != 1 {
		t.Fatal("another session sent the older duplicate")
	}
}

func TestRedirectNeverReceivesReport(t *testing.T) {
	h, n, got := connected(t, new(string))
	destination := n.ReportAddress
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	n.ReportAddress = server.URL
	h.Connect(n)
	d, _ := h.PrepareReportWithContact("private", "")
	if o := h.SendBugReport(t.Context(), d.ID); o.Sent || o.File == "" || len(*got) != 0 {
		t.Fatal(o)
	}
}

func TestNewWatcherSurvivesOldStop(t *testing.T) {
	h, n, _ := connected(t, new(string))
	stop, err := h.WatchCrashes()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	again, err := h.WatchCrashes()
	if err != nil {
		t.Fatal(err)
	}
	defer again()
	stop()
	entries, err := os.ReadDir(n.Folder)
	if err != nil || len(entries) != 1 {
		t.Fatal("no active recording")
	}
}

func TestCrashRetryHasStableDeliveryID(t *testing.T) {
	mode := "always"
	h, n, got := connected(t, &mode)
	leaveCrash(t, n.Folder)
	path := filepath.Join(n.Folder, "crash-1.trace")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h.Crashed(t.Context())
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	fresh := New()
	fresh.Connect(n)
	fresh.Crashed(t.Context())
	if len(*got) != 2 || (*got)[0].body != (*got)[1].body {
		t.Fatal("retry did not preserve the delivery identifier")
	}
}

func TestUnreadableChoiceStopsDelivery(t *testing.T) {
	h, n, got := connected(t, new(string))
	leaveCrash(t, n.Folder)
	h.reporter.Choice = func() (string, error) { return "always", os.ErrPermission }
	if q, o := h.Crashed(t.Context()); q != nil || o == nil || o.Sentence == "" || len(*got) != 0 {
		t.Fatal("missing preference warning")
	}
}

func TestConsentDoesNotMoveToAnotherServer(t *testing.T) {
	mode := ""
	h, n, got := connected(t, &mode)
	leaveCrash(t, n.Folder)
	q, _ := h.Crashed(t.Context())
	t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
	o := h.AnswerCrash(t.Context(), q.ID, "always")
	if mode != "" || o.File == "" || o.Sent || len(*got) != 0 {
		t.Fatal(o)
	}
}
