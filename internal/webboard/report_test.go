package webboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Zen1th53/marshal/internal/bugreport"
	"github.com/Zen1th53/marshal/internal/crashsend"
)

func goodReportView() ReportView {
	return ReportView{
		ID:       "MR-ABCDEFGH",
		FileName: "marshal-report-MR-ABCDEFGH.md",
		Summary:  []ReportField{{Name: "Report id", Value: "MR-ABCDEFGH"}},
		Text:     "# Marshal problem report MR-ABCDEFGH\n",
		Public:   true,
	}
}

func TestReportRequiresBearerAndConfiguration(t *testing.T) {
	s := startTest(t, nil)
	if r := get(t, s, http.MethodGet, "/api/report", "", ""); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("without bearer: %d", r.StatusCode)
	}
	if r := get(t, s, http.MethodGet, "/api/report", "", "wrong"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong bearer: %d", r.StatusCode)
	}
	if r := get(t, s, http.MethodGet, "/api/report", "evil.example:80", s.token); r.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("foreign Host: %d", r.StatusCode)
	}
	if r := get(t, s, http.MethodPost, "/api/report", "", s.token); r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", r.StatusCode)
	}
	r := get(t, s, http.MethodGet, "/api/report", "", s.token)
	if r.StatusCode != http.StatusServiceUnavailable || !strings.Contains(readBody(t, r), "marshal report") {
		t.Fatalf("before ConfigureReport: %d", r.StatusCode)
	}
}

func TestReportServesTheBuiltView(t *testing.T) {
	s := startTest(t, nil)
	calls := 0
	s.ConfigureReport(func(context.Context) (ReportView, error) { calls++; return goodReportView(), nil })
	r := get(t, s, http.MethodGet, "/api/report", "", s.token)
	checkHeaders(t, "report", r)
	if r.StatusCode != http.StatusOK || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("status %d type %q", r.StatusCode, r.Header.Get("Content-Type"))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(readBody(t, r)), &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"id", "fileName", "summary", "text", "check", "public"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("response lacks %q: %v", key, got)
		}
	}
	if got["id"] != "MR-ABCDEFGH" || got["public"] != true || calls != 1 {
		t.Fatalf("view %v after %d builds", got, calls)
	}

	// A view with a foreign file name, a bad id or no text never reaches
	// the page.
	for name, mutate := range map[string]func(*ReportView){
		"file name": func(v *ReportView) { v.FileName = "../../evil.html" },
		"id":        func(v *ReportView) { v.ID = "MR-abc" },
		"mismatch":  func(v *ReportView) { v.FileName = "marshal-report-MR-ZZZZZZZZ.md" },
		"empty":     func(v *ReportView) { v.Text = "" },
		"huge":      func(v *ReportView) { v.Text = strings.Repeat("x", reportMaxText+1) },
		"utf8":      func(v *ReportView) { v.Text = "\xff" },
		"check":     func(v *ReportView) { v.Check = make([]string, 33) },
	} {
		s.ConfigureReport(func(context.Context) (ReportView, error) { v := goodReportView(); mutate(&v); return v, nil })
		if r := get(t, s, http.MethodGet, "/api/report", "", s.token); r.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("%s: %d", name, r.StatusCode)
		}
	}
	s.ConfigureReport(func(context.Context) (ReportView, error) { return ReportView{}, errors.New("boom") })
	if r := get(t, s, http.MethodGet, "/api/report", "", s.token); r.StatusCode != http.StatusServiceUnavailable || strings.Contains(readBody(t, r), "boom") {
		t.Fatalf("failed build: %d", r.StatusCode)
	}
	s.ConfigureReport(nil)
	if r := get(t, s, http.MethodGet, "/api/report", "", s.token); r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("after ConfigureReport(nil): %d", r.StatusCode)
	}
}

func TestReportRefusesAForeignOrigin(t *testing.T) {
	s := startTest(t, nil)
	s.ConfigureReport(func(context.Context) (ReportView, error) {
		t.Fatal("built for a foreign origin")
		return ReportView{}, nil
	})
	q, _ := http.NewRequest(http.MethodGet, "http://"+s.Addr()+"/api/report", nil)
	q.Header.Set("Authorization", "Bearer "+s.token)
	q.Header.Set("Origin", "https://evil.example")
	r, err := noRedirect.Do(q)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", r.StatusCode)
	}
}

func TestReportBuildsOneAtATime(t *testing.T) {
	s := startTest(t, nil)
	started, release := make(chan struct{}), make(chan struct{})
	s.ConfigureReport(func(context.Context) (ReportView, error) {
		close(started)
		<-release
		return goodReportView(), nil
	})
	first := make(chan int, 1)
	go func() {
		q, _ := http.NewRequest(http.MethodGet, "http://"+s.Addr()+"/api/report", nil)
		q.Header.Set("Authorization", "Bearer "+s.token)
		r, err := noRedirect.Do(q)
		if err != nil {
			first <- 0
			return
		}
		r.Body.Close()
		first <- r.StatusCode
	}()
	<-started
	if r := get(t, s, http.MethodGet, "/api/report", "", s.token); r.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("second build while one runs: %d", r.StatusCode)
	}
	close(release)
	if code := <-first; code != http.StatusOK {
		t.Fatalf("first build: %d", code)
	}
}

func TestReportPanelInteractions(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is needed for page interaction checks")
	}
	if out, err := exec.Command(node, "testdata/report.cjs").CombinedOutput(); err != nil {
		t.Fatalf("report panel: %v\n%s", err, out)
	}
}

func TestReportDropAcknowledgement(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	dir, err := bugreport.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := `{"web_drops":["MR-AAAAAAAA","MR-BBBBBBBB"],"report_drops":["MR-AAAAAAAA"]}`
	if err := os.WriteFile(filepath.Join(dir, "crash-send.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s := startTest(t, nil)
	ack := []byte(`{"action":"ack-crash-drops","value":"MR-AAAAAAAA"}`)
	if r, _ := post(t, s, ack, func(h http.Header) { h.Del("Origin") }); r.StatusCode != http.StatusForbidden {
		t.Fatal(r.Status)
	}
	if r, _ := post(t, s, []byte(`{"action":"ack-crash-drops","value":"MR-AAAAAAAA invalid"}`), nil); r.StatusCode != http.StatusBadRequest {
		t.Fatal(r.Status)
	}
	if len(crashsend.New(dir, "").Undelivered(true)) != 2 {
		t.Fatal("refused action consumed a notice")
	}
	for range 2 {
		if r, _ := post(t, s, ack, nil); r.StatusCode != http.StatusOK {
			t.Fatal(r.Status)
		}
	}
	sender := crashsend.New(dir, "")
	if strings.Join(sender.Undelivered(true), " ") != "MR-BBBBBBBB" || strings.Join(sender.Undelivered(false), " ") != "MR-AAAAAAAA" {
		t.Fatal("acknowledgement did not preserve newer and CLI notices")
	}
}
