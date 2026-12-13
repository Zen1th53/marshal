package usage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/workerenv"
)

const claudeUsageURL = "https://api.anthropic.com/api/oauth/usage"

// ReadClaudeLive reads subscription limits with the owner's current login.
// Claude Code remains responsible for renewing its login.
func ReadClaudeLive(ctx context.Context, now time.Time, file, events string) Quota {
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") != "" {
		return ReadClaude(now, file, events)
	}
	q := Quota{Provider: "claude", ReadAt: now}
	switch {
	case os.Getenv("ANTHROPIC_API_KEY") != "", os.Getenv("ANTHROPIC_AUTH_TOKEN") != "",
		os.Getenv("CLAUDE_CODE_USE_BEDROCK") != "", os.Getenv("CLAUDE_CODE_USE_VERTEX") != "",
		os.Getenv("CLAUDE_CODE_USE_FOUNDRY") != "", os.Getenv("ANTHROPIC_BASE_URL") != "",
		os.Getenv("ANTHROPIC_PROFILE") != "":
		q.Reason = NotExposed
		return q
	}
	dir := claudeCredentialOverride()
	token := strings.TrimSpace(os.Getenv("CLAUDE_CODE_OAUTH_TOKEN"))
	if token == "" {
		var err error
		token, err = claudeAccessToken(now, dir, runtime.GOOS, func(service string) ([]byte, error) {
			cmd := exec.CommandContext(ctx, "/usr/bin/security", "find-generic-password", "-s", service, "-w")
			cmd.Env = workerenv.ChildEnv(os.Environ()).Set
			cmd.WaitDelay = time.Second
			return cmd.Output()
		})
		switch {
		case errors.Is(err, os.ErrNotExist):
			q.Reason = ReasonNotSignedIn
			return q
		case errors.Is(err, errClaudeLoginExpired):
			q.Reason, q.Err = ReasonNotSignedIn, err.Error()
		case err != nil:
			q.Reason, q.Err = ReasonQuotaCredentials, err.Error()
		}
	}
	if q.Err == "" {
		q = fetchClaudeUsage(ctx, now, token)
	}
	if q.Err != "" && q.Reason != ReasonNotSignedIn && !q.Known && os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR") == "" && os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") == "" {
		if cached := ReadClaude(now, file, events); cached.Known {
			cached.Err = q.Err
			return cached
		}
	}
	if os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR") == "" && os.Getenv("CLAUDE_CODE_OAUTH_TOKEN") == "" {
		q.Email, q.Plan, q.PlanAsOf = readClaudeAccount(file)
	}
	return q
}

// ClaudeLimitsHome is the Claude state directory used for limit reads.
func ClaudeLimitsHome() string {
	if os.Getenv("MARSHAL_NO_USAGE_PROBES") == "" {
		if dir := claudeCredentialOverride(); dir != "" {
			if filepath.IsAbs(dir) {
				return dir
			}
			return ""
		}
	}
	dir, _, _ := providerspec.Must("claude").StateDir(nil)
	if !filepath.IsAbs(dir) {
		return ""
	}
	return dir
}

func claudeCredentialOverride() string {
	if dir := os.Getenv("CLAUDE_SECURESTORAGE_CONFIG_DIR"); dir != "" {
		return dir
	}
	return os.Getenv("CLAUDE_CONFIG_DIR")
}

var errClaudeLoginExpired = errors.New("Claude access token expired.")

func claudeAccessToken(now time.Time, override, platform string, keychain func(string) ([]byte, error)) (string, error) {
	dir := override
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("Could not find the Claude credential directory.")
		}
		dir = filepath.Join(home, ".claude")
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("Claude credential directory must be absolute.")
	}
	var keychainFailure bool
	if platform == "darwin" {
		service := "Claude Code-credentials"
		if override != "" {
			sum := sha256.Sum256([]byte(override))
			service += fmt.Sprintf("-%x", sum[:4])
		}
		data, err := keychain(service)
		if err == nil {
			return parseClaudeAccessToken(now, data)
		}
		exit, exited := errors.AsType[*exec.ExitError](err)
		keychainFailure = !errors.Is(err, os.ErrNotExist) && (!exited || exit.ExitCode() != 44)
	}
	data, err := readQuotaFile(filepath.Join(dir, ".credentials.json"), maxQuotaResponse)
	switch {
	case errors.Is(err, os.ErrNotExist) && keychainFailure:
		return "", errors.New("Could not read the Claude Keychain entry.")
	case errors.Is(err, os.ErrNotExist):
		return "", os.ErrNotExist
	case err != nil:
		return "", errors.New("Could not read the Claude credential file.")
	default:
		return parseClaudeAccessToken(now, data)
	}
}

func parseClaudeAccessToken(now time.Time, data []byte) (string, error) {
	var login struct {
		OAuth *struct {
			Token     string `json:"accessToken"`
			ExpiresAt int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(data, &login) != nil {
		return "", errors.New("Invalid Claude credential JSON.")
	}
	if login.OAuth == nil {
		return "", os.ErrNotExist
	}
	if login.OAuth.Token == "" {
		return "", errors.New("Claude credential is missing an access token.")
	}
	if login.OAuth.ExpiresAt > 0 && !time.UnixMilli(login.OAuth.ExpiresAt).After(now) {
		return "", errClaudeLoginExpired
	}
	return login.OAuth.Token, nil
}

func fetchClaudeUsage(ctx context.Context, now time.Time, token string) Quota {
	q := Quota{Provider: "claude", ReadAt: now, From: "Claude subscription"}
	data, status, err := quotaGET(ctx, claudeUsageURL, token, http.Header{
		"Anthropic-Beta": {"oauth-2025-04-20"},
	})
	if err != nil {
		q.Err = err.Error()
		switch status {
		case http.StatusUnauthorized:
			q.Reason = ReasonNotSignedIn
		case http.StatusForbidden:
			q.Reason = ReasonQuotaDenied
		default:
			q.Reason = ReasonQuotaFailed
		}
		return q
	}
	return parseClaudeUsage(q, data)
}

func parseClaudeUsage(q Quota, data []byte) Quota {
	type meter struct {
		Used  *float64  `json:"utilization"`
		Reset time.Time `json:"resets_at"`
	}
	var report *struct {
		FiveHour *meter `json:"five_hour"`
		SevenDay *meter `json:"seven_day"`
	}
	if json.Unmarshal(data, &report) != nil || report == nil {
		q.Reason, q.Err = ReasonMalformed, "Invalid Claude usage JSON."
		return q
	}
	if report.FiveHour != nil {
		appendUsageWindow(&q, q.ReadAt, "5h", report.FiveHour.Used, report.FiveHour.Reset)
	}
	if report.SevenDay != nil {
		appendUsageWindow(&q, q.ReadAt, "wk", report.SevenDay.Used, report.SevenDay.Reset)
	}
	return finishLiveQuota(q)
}
