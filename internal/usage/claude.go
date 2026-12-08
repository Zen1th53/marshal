package usage

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
)

// claudeMaxBytes is the largest .claude.json read; a larger file is
// malformed (its size is checked before it is read).
const claudeMaxBytes = 16 << 20

// claudeClockSkew allows minor differences between the reader and recorder.
const claudeClockSkew = 2 * time.Minute

// ClaudeConfigFile is where Claude Code writes .claude.json. CLAUDE_CONFIG_DIR
// overrides the home directory, but only when absolute: a relative override is
// unusable (""), and the home file is never used as a fallback for a set
// CLAUDE_CONFIG_DIR, which may be another account.
func ClaudeConfigFile() string {
	if dir, overridden, _ := providerspec.Must("claude").StateDir(nil); overridden {
		if !filepath.IsAbs(dir) {
			return ""
		}
		return filepath.Join(dir, ".claude.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude.json")
}

// readClaude reads the usage figures Claude Code last wrote to path from
// cachedUsageUtilization. The account's plan and masked email are read
// apart, by readClaudeAccount; no other account field is read.
func readClaude(now time.Time, path string) Quota {
	q := Quota{Provider: "claude", ReadAt: now}
	if path == "" {
		q.Reason = ReasonNoFile
		return q
	}
	data, err := readQuotaFile(path, claudeMaxBytes)
	if errors.Is(err, os.ErrNotExist) {
		q.Reason = ReasonNoFile
		return q
	}
	if err != nil {
		q.Reason, q.Err = ReasonMalformed, "Could not read Claude's local usage file."
		return q
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var top map[string]any
	if err := dec.Decode(&top); err != nil {
		q.Reason, q.Err = ReasonMalformed, "Invalid Claude config JSON."
		return q
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		q.Reason, q.Err = ReasonMalformed, "Unexpected data after Claude config JSON."
		return q
	}

	rawCached, present := top["cachedUsageUtilization"]
	if !present || rawCached == nil {
		q.Reason = ReasonNotReported
		return q
	}
	cached, ok := rawCached.(map[string]any)
	if !ok {
		q.Reason = ReasonMalformed
		return q
	}

	ms, ok, why := number(cached, "fetchedAtMs")
	if !ok {
		q.Reason = why
		return q
	}
	if ms != math.Trunc(ms) || ms <= 0 {
		q.Reason = ReasonMalformed
		return q
	}
	asOf := time.UnixMilli(int64(ms))
	age := now.Sub(asOf)
	if age < -claudeClockSkew {
		q.Reason = ReasonMalformed
		return q
	}
	if age >= staleAfter {
		q.Reason = ReasonStale
		return q
	}

	rawUtil, present := cached["utilization"]
	if !present || rawUtil == nil {
		q.Reason = ReasonNotReported
		return q
	}
	util, ok := rawUtil.(map[string]any)
	if !ok {
		q.Reason = ReasonMalformed
		return q
	}

	firstReason := ""
	for _, kl := range []struct{ key, label string }{{"five_hour", "5h"}, {"seven_day", "wk"}} {
		raw, present := util[kl.key]
		if !present || raw == nil {
			continue
		}
		win, why := claudeWindow(now, kl.label, raw)
		q.Windows = append(q.Windows, win)
		if win.Known() {
			q.Known = true
		} else if firstReason == "" {
			firstReason = why
		}
	}
	switch {
	case len(q.Windows) == 0:
		q.Reason = ReasonNotReported
	case !q.Known:
		q.Reason = firstReason
	}
	if firstReason != "" && firstReason != ReasonReset {
		q.Err = "Invalid Claude config usage window (" + firstReason + ")."
	}
	if q.Known {
		q.AsOf = asOf
		q.Stale = age >= FreshFor
		q.From = "claude config"
	}
	return q
}

// claudeWindow turns one utilization entry into a Window, unknown with a
// reason unless every field is present and in range.
func claudeWindow(now time.Time, label string, raw any) (Window, string) {
	win := Window{Label: label}
	obj, ok := raw.(map[string]any)
	if !ok {
		return win, ReasonMalformed
	}
	used, ok, why := number(obj, "utilization")
	if !ok {
		return win, why
	}
	if used < 0 || used > 100 {
		return win, ReasonOutOfRange
	}
	r, present := obj["resets_at"]
	if !present || r == nil {
		return win, ReasonMissing
	}
	s, ok := r.(string)
	if !ok {
		return win, ReasonMalformed
	}
	resets, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return win, ReasonMalformed
	}
	if !resets.After(now) {
		return win, ReasonReset
	}
	win.LeftPercent, win.ResetsAt = 100-used, resets
	return win, ""
}

// claudeAccountFile is the part of .claude.json readClaudeAccount reads:
// five oauthAccount fields and nothing else. No name, organization name or
// credential is read; the Keychain and the credentials file never are.
type claudeAccountFile struct {
	OAuth *struct {
		Email           string          `json:"emailAddress"`
		PlanDisplayName string          `json:"planDisplayName"`
		OrgType         string          `json:"organizationType"`
		Tier            string          `json:"organizationRateLimitTier"`
		FetchedAt       json.RawMessage `json:"profileFetchedAt"`
	} `json:"oauthAccount"`
}

// readClaudeAccount reads only oauthAccount's emailAddress, planDisplayName,
// organizationType, organizationRateLimitTier and profileFetchedAt. The
// email is masked here, at once; the plan is planDisplayName, else the
// organization type, else its rate-limit tier, as a label; planAt is
// profileFetchedAt (epoch ms), zero unknown.
func readClaudeAccount(path string) (email, plan string, planAt time.Time) {
	if path == "" {
		return "", "", time.Time{}
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > claudeMaxBytes {
		return "", "", time.Time{}
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > claudeMaxBytes {
		return "", "", time.Time{}
	}
	var f claudeAccountFile
	if json.Unmarshal(data, &f) != nil || f.OAuth == nil {
		return "", "", time.Time{}
	}
	email = MaskEmail(f.OAuth.Email)
	plan = sanitizePlan(f.OAuth.PlanDisplayName)
	if strings.EqualFold(plan, "unknown") {
		plan = ""
	}
	if plan == "" {
		plan = PlanLabel("claude", f.OAuth.OrgType)
	}
	if plan == "" {
		plan = PlanLabel("claude", f.OAuth.Tier)
	}
	if plan != "" {
		if ms, err := strconv.ParseFloat(strings.TrimSpace(string(f.OAuth.FetchedAt)), 64); err == nil && ms > 0 && ms < 1e14 {
			planAt = time.UnixMilli(int64(ms))
		}
	}
	return email, plan, planAt
}
