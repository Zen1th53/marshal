package usage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	_ "modernc.org/sqlite"
)

const (
	openCodeUsageURL          = "https://opencode.ai/inference/go/v1/usage"
	openCodeConsoleGoUsageURL = "https://opencode.ai/zen/go/v1/usage"
)

type openCodeUsageAuth struct {
	token     string
	workspace string // the selected Console workspace, used only for the request
}

// ReadOpenCodeGo reads the allowance for Go. OpenCode can also run models
// billed by Console or by other providers, which do not share this allowance.
func ReadOpenCodeGo(ctx context.Context, now time.Time, root string) Quota {
	q := Quota{Provider: "opencode", ReadAt: now, Reason: NotExposed}
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") != "" {
		return q
	}
	auth, err := openCodeGoAuth(ctx, root)
	if err != nil {
		q.Reason, q.Err = ReasonQuotaCredentials, err.Error()
		return q
	}
	if auth.token == "" {
		return q
	}
	endpoint, headers := openCodeUsageURL, make(http.Header)
	if auth.workspace != "" {
		endpoint = openCodeConsoleGoUsageURL
		headers.Set("X-Opencode-Org-Id", auth.workspace)
	}
	data, status, err := quotaGET(ctx, endpoint, auth.token, headers)
	if err != nil {
		q.Err = err.Error()
		switch status {
		case http.StatusUnauthorized:
			q.Reason = ReasonGoKeyRejected
		case http.StatusForbidden:
			q.Reason = NotExposed
		default:
			q.Reason = ReasonQuotaFailed
		}
		return q
	}
	q.Reason, q.From = "", "OpenCode Go"
	return parseOpenCodeUsage(q, data)
}

func openCodeGoAuth(ctx context.Context, root string) (openCodeUsageAuth, error) {
	if content := os.Getenv("OPENCODE_AUTH_CONTENT"); content != "" {
		key, err := openCodeLegacyKey([]byte(content))
		if key != "" || err != nil {
			return openCodeUsageAuth{token: key}, err
		}
		return openCodeUsageAuth{token: openCodeEnvKey()}, nil
	}
	dir, err := providerspec.Must("opencode").StateDirIn(nil, root)
	if err != nil {
		return openCodeUsageAuth{}, errors.New("Could not find OpenCode's data directory.")
	}
	dbPath := strings.TrimSpace(os.Getenv("OPENCODE_DB"))
	if dbPath != ":memory:" {
		if !filepath.IsAbs(dbPath) {
			if dbPath == "" {
				dbPath = "opencode.db"
			}
			dbPath = filepath.Join(dir, dbPath)
		}
		auth, v2, err := openCodeDBAuth(ctx, dbPath)
		if auth.token != "" || err != nil {
			return auth, err
		}
		if v2 {
			// A migrated auth.json can still hold a key the owner removed.
			return openCodeUsageAuth{token: openCodeEnvKey()}, nil
		}
	}
	data, err := readQuotaFile(filepath.Join(dir, "auth.json"), maxQuotaResponse)
	if errors.Is(err, os.ErrNotExist) {
		return openCodeUsageAuth{token: openCodeEnvKey()}, nil
	}
	if err != nil {
		return openCodeUsageAuth{}, errors.New("Could not read OpenCode auth.json.")
	}
	key, err := openCodeLegacyKey(data)
	if key == "" && err == nil {
		key = openCodeEnvKey()
	}
	return openCodeUsageAuth{token: key}, err
}

func openCodeEnvKey() string {
	if key := strings.TrimSpace(os.Getenv("OPENCODE_GO_API_KEY")); key != "" {
		return key
	}
	return strings.TrimSpace(os.Getenv("OPENCODE_API_KEY"))
}

type openCodeCredential struct {
	Type     string `json:"type"`
	Key      string `json:"key"`
	Access   string `json:"access"`
	Metadata struct {
		Server string `json:"server"`
		OrgID  string `json:"orgID"`
	} `json:"metadata"`
}

func openCodeLegacyKey(data []byte) (string, error) {
	var auth map[string]json.RawMessage
	if json.Unmarshal(data, &auth) != nil || auth == nil {
		return "", errors.New("Invalid OpenCode auth.json.")
	}
	for _, integration := range []string{"opencode-go", "opencode"} {
		raw := auth[integration]
		if len(raw) == 0 {
			continue
		}
		var cred openCodeCredential
		if json.Unmarshal(raw, &cred) != nil || cred.Type == "api" && cred.Key == "" {
			return "", errors.New("Invalid OpenCode Go credential.")
		}
		if cred.Type == "api" {
			return cred.Key, nil
		}
	}
	return "", nil
}

// V2 owns the active credential in SQLite. Recognize V1's database by the
// absence of this table so it can still use its auth.json.
func openCodeDBAuth(ctx context.Context, path string) (auth openCodeUsageAuth, v2 bool, err error) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return openCodeUsageAuth{}, false, nil
	} else if err != nil {
		return openCodeUsageAuth{}, false, errors.New("Could not access OpenCode's credential database.")
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(100)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return openCodeUsageAuth{}, false, errors.New("Could not open OpenCode's credential database.")
	}
	defer db.Close()
	const hasTable = "SELECT EXISTS (SELECT 1 FROM sqlite_schema WHERE type = 'table' AND name = 'credential')"
	if db.QueryRowContext(ctx, hasTable).Scan(&v2) != nil {
		return openCodeUsageAuth{}, false, errors.New("Could not read OpenCode's credential database.")
	}
	if !v2 {
		return openCodeUsageAuth{}, false, nil
	}
	const query = `SELECT value FROM credential WHERE integration_id = ? AND
		(active = 1 OR (SELECT COUNT(*) FROM credential WHERE integration_id = ?) = 1)
		ORDER BY active DESC, time_updated DESC LIMIT 1`
	for _, integration := range []string{"opencode-go", "opencode"} {
		var raw string
		err := db.QueryRowContext(ctx, query, integration, integration).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		var cred openCodeCredential
		if err != nil {
			return openCodeUsageAuth{}, true, errors.New("Could not read OpenCode's active credential.")
		}
		if json.Unmarshal([]byte(raw), &cred) != nil || cred.Type == "key" && cred.Key == "" {
			return openCodeUsageAuth{}, true, errors.New("Invalid OpenCode credential database entry.")
		}
		if integration == "opencode-go" && cred.Type == "key" && cred.Metadata.Server == "" {
			return openCodeUsageAuth{token: cred.Key}, true, nil
		}
		if integration == "opencode" {
			// Console's own client uses the selected org ID with the
			// Go endpoint. Ignore other origins and never forward a
			// credential issued by a self-hosted Console.
			switch strings.TrimRight(cred.Metadata.Server, "/") {
			case "", "https://opencode.ai", "https://opencode.ai/console", "https://console.opencode.ai":
				switch {
				case cred.Type == "key":
					return openCodeUsageAuth{token: cred.Key, workspace: cred.Metadata.OrgID}, true, nil
				case cred.Type == "oauth" && cred.Metadata.OrgID != "":
					if cred.Access == "" {
						return openCodeUsageAuth{}, true, errors.New("OpenCode Console credential is missing an access token.")
					}
					return openCodeUsageAuth{token: cred.Access, workspace: cred.Metadata.OrgID}, true, nil
				}
			}
		}
	}
	return openCodeUsageAuth{}, true, nil
}

func parseOpenCodeUsage(q Quota, data []byte) Quota {
	type meter struct {
		Percent *float64  `json:"percent"`
		Reset   time.Time `json:"resetsAt"`
	}
	var report *struct {
		Usage *struct {
			Rolling *meter `json:"rolling"`
			Weekly  *meter `json:"weekly"`
			Monthly *meter `json:"monthly"`
		} `json:"usage"`
	}
	if json.Unmarshal(data, &report) != nil || report == nil {
		q.Reason, q.Err = ReasonMalformed, "Invalid OpenCode Go usage JSON."
		return q
	}
	if report.Usage != nil {
		for _, win := range []struct {
			label string
			meter *meter
		}{{"5h", report.Usage.Rolling}, {"wk", report.Usage.Weekly}, {"month", report.Usage.Monthly}} {
			if win.meter != nil {
				appendUsageWindow(&q, q.ReadAt, win.label, win.meter.Percent, win.meter.Reset)
			}
		}
	}
	for i := range q.Windows {
		q.Windows[i].LimitID = "opencode-go"
	}
	return finishLiveQuota(q)
}
