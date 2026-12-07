package cloud

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSendCrashReportOutcomes(t *testing.T) {
	cases := []struct {
		status     int
		retryAfter string
		want       CrashOutcome
		wantWait   time.Duration
		wantErr    bool
	}{
		{status: http.StatusAccepted, want: CrashAccepted},
		{status: http.StatusBadRequest, want: CrashRejected, wantErr: true},
		{status: http.StatusRequestEntityTooLarge, want: CrashRejected, wantErr: true},
		{status: http.StatusTooManyRequests, retryAfter: "120", want: CrashRateLimited, wantWait: 2 * time.Minute, wantErr: true},
		{status: http.StatusTooManyRequests, want: CrashRateLimited, wantErr: true},
		{status: http.StatusInternalServerError, want: CrashUnavailable, wantErr: true},
		{status: http.StatusBadGateway, want: CrashUnavailable, wantErr: true},
		{status: http.StatusNotFound, want: CrashUnavailable, wantErr: true},
		{status: http.StatusForbidden, want: CrashUnavailable, wantErr: true},
		{status: http.StatusFound, want: CrashUnavailable, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status), func(t *testing.T) {
			var seen *http.Request
			var body string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen = r.Clone(context.Background())
				raw, _ := io.ReadAll(r.Body)
				body = string(raw)
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				if tc.status == http.StatusFound {
					w.Header().Set("Location", "https://elsewhere.example/")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, `{"id":"MR-ABCDEFGH","status":"accepted"}`)
			}))
			defer srv.Close()
			client, err := NewClient(srv.URL, "1.2.3")
			if err != nil {
				t.Fatal(err)
			}
			result, err := client.SendCrashReport(context.Background(), []byte(`{"schema":1}`))
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, want error %v", err, tc.wantErr)
			}
			if result.Outcome != tc.want || result.StatusCode != tc.status || result.RetryAfter != tc.wantWait {
				t.Fatalf("result = %+v, want outcome %v status %d wait %v", result, tc.want, tc.status, tc.wantWait)
			}
			if seen == nil || seen.Method != http.MethodPost || seen.URL.Path != CrashReportPath {
				t.Fatalf("request = %+v", seen)
			}
			if body != `{"schema":1}` {
				t.Fatalf("body = %q", body)
			}
			if got := seen.Header.Get("Content-Type"); got != "application/json" {
				t.Fatalf("content type = %q", got)
			}
			for _, h := range []string{"Authorization", "Cookie", "MARSHAL-Client-Version"} {
				if seen.Header.Get(h) != "" {
					t.Fatalf("header %s sent: %q", h, seen.Header.Get(h))
				}
			}
		})
	}
}

func TestSendCrashReportUnreachableAndOversize(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	client, err := NewClient(url, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.SendCrashReport(context.Background(), []byte(`{}`))
	if err == nil || result.Outcome != CrashUnavailable || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("closed server: %+v %v", result, err)
	}
	result, err = client.SendCrashReport(context.Background(), []byte(strings.Repeat("x", maxCrashReportBytes+1)))
	if !errors.Is(err, ErrCrashReportTooLarge) || result.Outcome != CrashRejected {
		t.Fatalf("oversize: %+v %v", result, err)
	}
}

func TestSendCrashReportNeverReachesProductionFromTests(t *testing.T) {
	client, err := NewClient(DefaultEndpoint, "1.2.3")
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.SendCrashReport(context.Background(), []byte(`{}`))
	if !errors.Is(err, ErrDevelopmentBuild) || result.Outcome != CrashUnavailable {
		t.Fatalf("production from a test: %+v %v", result, err)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{
		"":       0,
		"junk":   0,
		"-5":     0,
		"30":     30 * time.Second,
		"999999": maxRetryAfter,
		now.Add(90 * time.Second).Format(http.TimeFormat): 90 * time.Second,
	} {
		if got := parseRetryAfter(value, now); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", value, got, want)
		}
	}
}
