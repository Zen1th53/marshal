package usage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type quotaTransport func(*http.Request) (*http.Response, error)

func (fn quotaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func stubUsageResponse(t *testing.T, endpoint, token string, status int, body string) {
	t.Helper()
	saved := quotaHTTP
	client := *quotaHTTP
	client.Transport = quotaTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.String() != endpoint || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("unexpected usage request")
		}
		if endpoint == claudeUsageURL && r.Header.Get("Anthropic-Beta") != "oauth-2025-04-20" {
			t.Error("missing Claude OAuth API header")
		}
		if endpoint == openCodeConsoleGoUsageURL && r.Header.Get("X-Opencode-Org-Id") != "fixture-workspace" {
			t.Error("missing selected OpenCode Console workspace")
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	quotaHTTP = &client
	t.Cleanup(func() { quotaHTTP = saved })
}

var liveQuotaAt = time.Date(2026, 11, 21, 11, 0, 0, 0, time.UTC)

func writeQuotaFixture(t *testing.T, path, payload string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLiveClaudeCredentialLocations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	const login = `{"claudeAiOauth":{"accessToken":"fixture-access","expiresAt":1795262400000,"scopes":["user:profile","user:inference"],"subscriptionType":"max"}}`
	writeQuotaFixture(t, filepath.Join(home, ".claude", ".credentials.json"), login)
	noKeychain := func(string) ([]byte, error) {
		t.Fatal("Linux used the Keychain")
		return nil, nil
	}
	token, err := claudeAccessToken(liveQuotaAt, "", "linux", noKeychain)
	if err != nil || token != "fixture-access" {
		t.Fatal("Linux did not read the default credentials file")
	}
	override := filepath.Join(home, "alternate")
	if _, err := claudeAccessToken(liveQuotaAt, override, "linux", noKeychain); !os.IsNotExist(err) {
		t.Fatal("alternate credentials unexpectedly fell back to the default")
	}
	writeQuotaFixture(t, filepath.Join(override, ".credentials.json"), login)
	token, err = claudeAccessToken(liveQuotaAt, override, "linux", noKeychain)
	if err != nil || token != "fixture-access" {
		t.Fatal("Linux did not use the alternate credentials file")
	}
	if _, err = claudeAccessToken(liveQuotaAt.Add(24*time.Hour), override, "linux", noKeychain); err != errClaudeLoginExpired {
		t.Fatalf("expired login: %v", err)
	}
	token, err = claudeAccessToken(liveQuotaAt, override, "darwin", func(service string) ([]byte, error) {
		digest := sha256.Sum256([]byte(override))
		if service != fmt.Sprintf("Claude Code-credentials-%x", digest[:4]) {
			t.Error("incorrect Keychain service")
		}
		return []byte(login), nil
	})
	if err != nil || token != "fixture-access" {
		t.Fatal("macOS did not read the Keychain fixture")
	}
	token, err = claudeAccessToken(liveQuotaAt, "", "darwin", func(string) ([]byte, error) { return nil, os.ErrNotExist })
	if err != nil || token != "fixture-access" {
		t.Fatal("macOS did not use the file fallback")
	}
}

func TestLiveClaudeUsage(t *testing.T) {
	for _, name := range []string{"MARSHAL_NO_USAGE_PROBES", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_BASE_URL", "ANTHROPIC_PROFILE", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
		t.Setenv(name, "")
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "fixture-access")
	t.Run("5-hour and weekly", func(t *testing.T) {
		stubUsageResponse(t, claudeUsageURL, "fixture-access", 200, `{"five_hour":{"utilization":0,"resets_at":"2026-11-21T15:00:00+00:00"},"seven_day":{"utilization":39.5,"resets_at":"2026-11-25T12:00:00Z"},"seven_day_sonnet":null,"extra_usage":{"is_enabled":true}}`)
		q := ReadClaudeLive(t.Context(), liveQuotaAt, "", "")
		if !q.Known || q.Err != "" || len(q.Windows) != 2 || q.Windows[0].LeftPercent != 100 || q.Windows[1].LeftPercent != 60.5 {
			t.Fatalf("usage = %+v", q)
		}
	})
	for _, tc := range []struct {
		name, body string
		status     int
		reason     string
		failed     bool
	}{
		{"no subscription meters", `{"five_hour":null,"seven_day":null,"extra_usage":{"is_enabled":true}}`, 200, ReasonNotReported, false},
		{"missing utilization", `{"five_hour":{"resets_at":"2026-11-21T15:00:00Z"}}`, 200, ReasonMalformed, true},
		{"bad JSON", `<html>`, 200, ReasonMalformed, true},
		{"expired authorization", `{"message":"fixture-access"}`, 401, ReasonNotSignedIn, true},
		{"organization denied", `{"message":"fixture-access"}`, 403, ReasonQuotaDenied, true},
		{"throttled", `{"message":"fixture-access"}`, 429, ReasonQuotaFailed, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubUsageResponse(t, claudeUsageURL, "fixture-access", tc.status, tc.body)
			q := ReadClaudeLive(t.Context(), liveQuotaAt, "", "")
			if q.Known || q.Reason != tc.reason || (q.Err != "") != tc.failed || strings.Contains(q.Err, "fixture-access") {
				t.Fatalf("usage = %+v", q)
			}
		})
	}
}

func TestLiveOpenCodeGoUsage(t *testing.T) {
	for _, name := range []string{"MARSHAL_NO_USAGE_PROBES", "OPENCODE_AUTH_CONTENT", "OPENCODE_DB", "OPENCODE_GO_API_KEY", "OPENCODE_API_KEY"} {
		t.Setenv(name, "")
	}
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	if q := ReadOpenCodeGo(t.Context(), liveQuotaAt, ""); q.Known || q.Reason != NotExposed || q.Err != "" {
		t.Fatalf("no Go credentials = %+v", q)
	}
	path := filepath.Join(dir, "opencode", "auth.json")
	writeQuotaFixture(t, path, `{"opencode":{"type":"api","key":"fixture-zen"},"opencode-go":{"type":"api","key":"fixture-go"}}`)
	for _, tc := range []struct {
		name, body string
		status     int
		reason     string
		failed     bool
		left       []float64
	}{
		{"rolling weekly monthly", `{"usage":{"rolling":{"status":"ok","percent":30,"resetsAt":"2026-11-21T15:00:00.000Z"},"weekly":{"status":"rate-limited","percent":100,"resetsAt":"2026-11-23T00:00:00.000Z"},"monthly":{"status":"ok","percent":50,"resetsAt":"2026-12-01T00:00:00.000Z"}}}`, 200, "", false, []float64{70, 0, 50}},
		{"no meters", `{"usage":null}`, 200, ReasonNotReported, false, nil},
		{"bad format", `{"usage":{"rolling":{"percent":"thirty"}}}`, 200, ReasonMalformed, true, nil},
		{"invalid key", `{"message":"fixture-go"}`, 401, ReasonGoKeyRejected, true, nil},
		{"plan without Go", `{"error":{"type":"EntitlementError","message":"fixture-go"}}`, 403, NotExposed, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubUsageResponse(t, openCodeUsageURL, "fixture-go", tc.status, tc.body)
			q := ReadOpenCodeGo(t.Context(), liveQuotaAt, "")
			if q.Known != (len(tc.left) > 0) || q.Reason != tc.reason || (q.Err != "") != tc.failed || len(q.Windows) != len(tc.left) || strings.Contains(q.Err, "fixture-go") {
				t.Fatalf("usage = %+v", q)
			}
			for i, left := range tc.left {
				if q.Windows[i].LeftPercent != left {
					t.Errorf("window %d = %+v", i, q.Windows[i])
				}
			}
			if len(tc.left) > 0 {
				if _, ok := q.ModelBinding("ollama/local"); ok {
					t.Fatal("Go limits applied to an unrelated model")
				}
				if w, ok := q.ModelBinding("opencode-go/kimi-k3"); !ok || w.Label != "wk" {
					t.Fatalf("Go model binding = %+v, %t", w, ok)
				}
			}
		})
	}
	writeQuotaFixture(t, path, `{"opencode-go":`)
	if q := ReadOpenCodeGo(t.Context(), liveQuotaAt, ""); q.Known || q.Err == "" || q.Reason != ReasonQuotaCredentials {
		t.Fatalf("malformed auth = %+v", q)
	}
}

func TestLiveOpenCodeUsesActiveV2Credential(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dir)
	for _, name := range []string{"MARSHAL_NO_USAGE_PROBES", "OPENCODE_AUTH_CONTENT", "OPENCODE_DB", "OPENCODE_GO_API_KEY", "OPENCODE_API_KEY"} {
		t.Setenv(name, "")
	}
	writeQuotaFixture(t, filepath.Join(dir, "opencode", "auth.json"), `{"opencode-go":{"type":"api","key":"fixture-legacy"}}`)
	db, err := sql.Open("sqlite", filepath.Join(dir, "opencode", "opencode.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE credential (integration_id text, active integer, time_updated integer, value text);
		INSERT INTO credential VALUES
			('opencode-go', 1, 1, '{"type":"key","key":"fixture-active"}'),
			('opencode-go', 0, 2, '{"type":"key","key":"fixture-old"}');`)
	if err != nil {
		t.Fatal(err)
	}
	readKey := func(want string) {
		t.Helper()
		auth, err := openCodeGoAuth(context.Background(), "")
		if err != nil || auth.token != want {
			t.Fatalf("unexpected credential selection: %v", err)
		}
	}
	readKey("fixture-active")
	if _, err := db.Exec("DELETE FROM credential"); err != nil {
		t.Fatal(err)
	}
	readKey("")
	if _, err := db.Exec(`INSERT INTO credential VALUES ('opencode', 1, 3,
		'{"type":"oauth","access":"fixture-console","metadata":{"server":"https://opencode.ai/console","orgID":"fixture-workspace"}}')`); err != nil {
		t.Fatal(err)
	}
	stubUsageResponse(t, openCodeConsoleGoUsageURL, "fixture-console", 200, `{"usage":{"weekly":{"status":"ok","percent":56,"resetsAt":"2026-11-23T00:00:00Z"}}}`)
	q := ReadOpenCodeGo(t.Context(), liveQuotaAt, "")
	if !q.Known || len(q.Windows) != 1 || q.Windows[0].LeftPercent != 44 {
		t.Fatalf("Console usage = %+v", q)
	}
	if _, err := db.Exec(`UPDATE credential SET value = json_set(value, '$.metadata.server', 'https://self-hosted.example')`); err != nil {
		t.Fatal(err)
	}
	readKey("")
}

func TestUsageRedirectDoesNotForwardCredentials(t *testing.T) {
	saved := quotaHTTP
	defer func() { quotaHTTP = saved }()
	client := *quotaHTTP
	calls := 0
	client.Transport = quotaTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: 302,
			Header:     http.Header{"Location": {"https://unexpected.example/usage"}},
			Body:       io.NopCloser(strings.NewReader("")),
		}, nil
	})
	quotaHTTP = &client
	if _, status, err := quotaGET(t.Context(), claudeUsageURL, "fixture", make(http.Header)); err == nil || status != 302 || calls != 1 {
		t.Fatalf("redirect result: calls %d, status %d, err %v", calls, status, err)
	}
}

func TestAuthenticatedQuotaUsesHTTP1Only(t *testing.T) {
	transport, ok := quotaHTTP.Transport.(*http.Transport)
	if !ok || transport == http.DefaultTransport {
		t.Fatal("authenticated quota requests must have a dedicated transport")
	}
	if p := transport.Protocols; p == nil || !p.HTTP1() || p.HTTP2() || p.UnencryptedHTTP2() {
		t.Fatalf("quota transport protocols = %v, want HTTP/1.1 only", p)
	}
}

func TestUsageTransportErrorsOmitCredentials(t *testing.T) {
	const secret = "fixture-private-bearer"
	saved := quotaHTTP
	t.Cleanup(func() { quotaHTTP = saved })
	client := *quotaHTTP
	client.Transport = quotaTransport(func(r *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("transport echoed %s", r.Header.Get("Authorization"))
	})
	quotaHTTP = &client
	if _, _, err := quotaGET(t.Context(), claudeUsageURL, secret, nil); err == nil || err.Error() != "could not reach usage endpoint" {
		t.Fatal("quota request did not return a redacted transport error")
	}
}
