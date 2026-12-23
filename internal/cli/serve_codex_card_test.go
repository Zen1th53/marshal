//go:build linux

package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/settingscatalog"
	"github.com/Zen1th53/marshal/internal/webboard"
)

// signedInCodexHome is a Codex home with an account and its latest limits.
func signedInCodexHome(t *testing.T, dir, user string, used int) {
	t.Helper()
	now := time.Now().Add(-time.Minute).UTC()
	day := filepath.Join(dir, "sessions", now.Format("2006/01/02"))
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	claims := fmt.Sprintf(`{"email":"%s@example.invalid","sub":%q,"https://api.openai.com/auth":{"chatgpt_account_id":%q,"chatgpt_user_id":%q,"chatgpt_plan_type":"team"}}`, user, user, user, user)
	auth := fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":"fixture","refresh_token":"fixture","id_token":"fixture.%s.fixture"}}`,
		base64.RawURLEncoding.EncodeToString([]byte(claims)))
	limits := fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"limit_id":"codex","plan_type":"team","primary":{"used_percent":%d,"window_minutes":300,"resets_at":%d}}}}`+"\n",
		now.Format(time.RFC3339), used, now.Add(time.Hour).Unix())
	for path, body := range map[string]string{
		filepath.Join(dir, "auth.json"):                                             auth,
		filepath.Join(day, "rollout-"+now.Format("2006-01-02T15-04-05")+"-s.jsonl"): limits,
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// marshal serve has no window, so its Web Board is where the owner is asked
// about a used-up Codex account. The governed edition never asks.
func TestServeAsksAboutTheCodexAccountOnTheWeb(t *testing.T) {
	root, home := initProject(t), shortHome(t)
	signedInCodexHome(t, filepath.Join(home, ".codex"), "first", 100)
	signedInCodexHome(t, filepath.Join(home, ".codex-2"), "second", 20)
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	t.Setenv("MARSHAL_NO_USAGE_PROBES", "1")
	t.Setenv("MARSHAL_WEB_OPEN", "0")
	client := serveProject(t, root)

	link, err := client.OperatorBoardLink(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + u.Host
	browser := &http.Client{Timeout: 15 * time.Second}
	defer browser.CloseIdleConnections()
	ask := func(method, path, token string, out any) {
		t.Helper()
		request, err := http.NewRequestWithContext(t.Context(), method, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Origin", base)
		request.Header.Set("Authorization", "Bearer "+token)
		response, err := browser.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s %s: %d", method, path, response.StatusCode)
		}
		if err := json.NewDecoder(response.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
	var session struct{ Session string }
	ask("POST", "/api/session", u.Query().Get("t"), &session)
	var frame webboard.Frame
	account := func(label string) bool {
		for _, l := range frame.Limits {
			if l.Provider == "codex" && strings.Contains(l.Label, label) && len(l.Rows) > 0 {
				return true
			}
		}
		return false
	}
	for deadline := time.Now().Add(40 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		ask("GET", "/api/board", session.Session, &frame)
		if frame.Decision != nil || settingscatalog.EditionLabel == "governed" && account(".codex-2") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no question on the Web Board; limits %+v", frame.Limits)
		}
	}
	if settingscatalog.EditionLabel == "governed" {
		if frame.Decision != nil {
			t.Fatalf("the governed edition asks: %+v", frame.Decision)
		}
		return
	}
	shown, _ := json.Marshal(frame.Decision)
	if !strings.Contains(string(shown), "Codex") || !strings.Contains(string(shown), "Switch") || !strings.Contains(string(shown), "Wait") {
		t.Fatalf("the question is %s", shown)
	}
	if strings.Contains(string(shown), home) || strings.Contains(string(shown), "@example.invalid") {
		t.Fatalf("the question names a folder or an address: %s", shown)
	}
}
