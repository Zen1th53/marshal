package install

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// Whatever the server answers in place of "accepted", the user reads one true
// sentence, the report is in a file, and it goes out only once.
func TestRefusedReportIsKept(t *testing.T) {
	for _, c := range []struct {
		status      int
		after, want string
	}{
		{400, "", "The server did not accept the report, so Marshal kept the report in the file FILE."},
		{413, "", "The server found the report too large, so Marshal kept the report in the file FILE."},
		{429, "3600", "The server had too many reports and asked for a wait of 60 minutes, so Marshal kept the report in the file FILE."},
		{429, "1", "The server had too many reports and asked for a wait of 1 minute, so Marshal kept the report in the file FILE."},
		{429, "", "The server had too many reports, so Marshal kept the report in the file FILE."},
		{429, "soon", "The server had too many reports, so Marshal kept the report in the file FILE."},
		{429, "-5", "The server had too many reports, so Marshal kept the report in the file FILE."},
		{429, "99999999999999999", "The server had too many reports, so Marshal kept the report in the file FILE."},
		{503, "", "The server was not taking reports, so Marshal kept the report in the file FILE."},
		{503, "90", "The server was not taking reports and asked for a wait of 2 minutes, so Marshal kept the report in the file FILE."},
		{500, "", "The report could not be sent, so Marshal kept the report in the file FILE."},
	} {
		for _, kind := range []string{"written", "crash"} {
			t.Run(http.StatusText(c.status)+" "+c.after+" "+kind, func(t *testing.T) {
				h, n, _ := connected(t, new(string))
				requests := 0
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					requests++
					if c.after != "" {
						w.Header().Set("Retry-After", c.after)
					}
					w.WriteHeader(c.status)
					w.Write([]byte(`{"code":"a_code","message":"words of the server"}`))
				}))
				defer server.Close()
				n.ReportAddress = server.URL
				h.Connect(n)

				var o Outcome
				if kind == "crash" {
					leaveCrash(t, n.Folder)
					q, _ := h.Crashed(t.Context())
					o = h.AnswerCrash(t.Context(), q.ID, "once")
					h.Crashed(t.Context())
				} else {
					d, err := h.PrepareReportWithContact("It stops", "")
					if err != nil {
						t.Fatal(err)
					}
					o = h.SendBugReport(t.Context(), d.ID)
				}
				if o.Sent || o.File == "" || o.Sentence != strings.Replace(c.want, "FILE", o.File, 1) {
					t.Errorf("outcome %+v", o)
				}
				if data, err := os.ReadFile(o.File); err != nil || !json.Valid(data) {
					t.Errorf("the file: %v", err)
				}
				if all := h.EarlierReports(); len(all) != 1 || all[0].Sent || all[0].Sentence != o.Sentence {
					t.Errorf("earlier reports: %+v", all)
				}
				if requests != 1 {
					t.Errorf("%d requests", requests)
				}
			})
		}
	}
}

// Without an address, and with the switch off, there is no server for Marshal.
func TestNothingIsSentWithoutAServer(t *testing.T) {
	for _, off := range []string{"no address", "off"} {
		for _, choice := range []string{"", "always"} {
			t.Run(off+" "+choice, func(t *testing.T) {
				h, n, got := connected(t, &choice)
				if off == "off" {
					t.Setenv("MARSHAL_CLOUD_ENDPOINT", "off")
				} else {
					n.ReportAddress = ""
					h.Connect(n)
				}
				d, err := h.PrepareReportWithContact("It stops", "")
				if err != nil || d.Button != "Write to a file" {
					t.Fatalf("%+v %v", d, err)
				}
				written := h.SendBugReport(t.Context(), d.ID)
				leaveCrash(t, n.Folder)
				q, crash := h.Crashed(t.Context())
				if q != nil || crash == nil {
					t.Fatalf("question %+v, outcome %+v", q, crash)
				}
				for i, o := range []Outcome{written, *crash} {
					want := []string{"", "Marshal ended unexpectedly. "}[i] + "Nothing was sent, and Marshal kept the report in the file " + o.File + "."
					if _, err := os.Stat(o.File); err != nil || o.Sent || o.Sentence != want {
						t.Errorf("outcome %+v, %v", o, err)
					}
				}
				if len(*got) != 0 {
					t.Errorf("the server got %+v", *got)
				}
			})
		}
	}
}

func TestRefusedReportThatCannotBeKept(t *testing.T) {
	h, n, _ := connected(t, new(string))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	n.ReportAddress, n.Folder = server.URL, ""
	h.Connect(n)
	d, _ := h.PrepareReportWithContact("It stops", "")
	for range 2 { // the report stays open for another click
		if o := h.SendBugReport(t.Context(), d.ID); o.Sent || o.File != "" || o.Sentence != "The server was not taking reports, and there is no folder to write the report to." {
			t.Errorf("outcome %+v", o)
		}
	}
}
