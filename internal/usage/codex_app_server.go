package usage

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

const (
	codexAppServerTimeout = 5 * time.Second
	maxWindowMinutes      = int64((1<<63 - 1) / time.Minute)
)

// codexHomeDir is codexHome as an absolute path; an empty codexHome is the
// CLI's default home, CODEX_HOME included.
func codexHomeDir(codexHome string) (string, error) {
	home := strings.TrimSpace(codexHome)
	if home == "" {
		var err error
		if home, _, err = providerspec.Must("codex").StateDir(nil); err != nil {
			return "", errors.New("Codex home could not be found")
		}
	}
	home, err := filepath.Abs(home)
	if err != nil {
		return "", errors.New("Codex home could not be resolved")
	}
	return resolveCodexHome(home)
}

func resolveCodexHome(home string) (string, error) {
	resolved, err := filepath.EvalSymlinks(home)
	if err == nil {
		return resolved, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if target, readErr := os.Readlink(home); readErr == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(home), target)
			}
			return resolveCodexHome(target)
		}
		parent := filepath.Dir(home)
		if parent != home {
			resolvedParent, err := resolveCodexHome(parent)
			return filepath.Join(resolvedParent, filepath.Base(home)), err
		}
		return home, nil
	}
	return "", errors.New("Codex home could not be resolved")
}

// fetchCodexRateLimits starts `codex app-server` for one Codex home and asks
// it for its limits. It sends exactly two requests, initialize and
// account/rateLimits/read, then kills the server. Starting the server may
// create or update Codex's own state under the home (its SQLite databases,
// installation id, system skills). It runs at most every CodexAppServerEvery per home (RefreshCodexLimits).
func fetchCodexRateLimits(ctx context.Context, home string) (codexRateLimitsResponse, error) {
	var result codexRateLimitsResponse
	ctx, cancel := context.WithTimeout(ctx, codexAppServerTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "app-server")
	if cmd.Err != nil {
		return result, errors.New("Codex executable was not found on PATH")
	}
	cmd.Env = append(os.Environ(), "CODEX_HOME="+home)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 100 * time.Millisecond

	// Own both pipes so cancellation can unblock the protocol even if another
	// process inherited the server descriptors.
	serverInput, input, err := os.Pipe()
	if err != nil {
		return result, errors.New("Could not open Codex app-server pipes")
	}
	defer serverInput.Close()
	defer input.Close()
	output, serverOutput, err := os.Pipe()
	if err != nil {
		return result, errors.New("Could not open Codex app-server pipes")
	}
	defer output.Close()
	defer serverOutput.Close()
	cmd.Stdin, cmd.Stdout = serverInput, serverOutput
	cleanup, err := workerlaunch.Start(cmd)
	if err != nil {
		return result, errors.New("Could not start Codex app-server")
	}
	defer cleanup()
	_ = serverInput.Close()
	_ = serverOutput.Close()
	stop := context.AfterFunc(ctx, func() {
		_ = input.Close()
		_ = output.Close()
	})
	defer func() {
		_ = input.Close()
		_ = cmd.Cancel()
		_ = cmd.Wait()
		stop()
	}()

	data, err := readCodexRateLimits(input, output)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return result, errors.New("Codex app-server quota read timed out")
	case ctx.Err() != nil:
		return result, errors.New("Codex app-server quota read was canceled")
	case err != nil:
		return result, err
	}
	if json.Unmarshal(data, &result) != nil || (result.RateLimits == nil && len(result.ByLimitID) == 0) {
		return result, errors.New("Codex app-server returned an invalid quota report")
	}
	return result, nil
}

func readCodexRateLimits(input io.Writer, output io.Reader) (json.RawMessage, error) {
	const initialize = "{\"id\":1,\"method\":\"initialize\",\"params\":{\"clientInfo\":{\"name\":\"marshal\",\"version\":\"1\"}}}\n"
	const read = "{\"method\":\"initialized\"}\n" +
		"{\"id\":2,\"method\":\"account/rateLimits/read\",\"params\":{\"excludeResetCreditDetails\":true}}\n"
	scanner := bufio.NewScanner(output)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	if _, err := io.WriteString(input, initialize); err != nil {
		return nil, errors.New("Could not initialize Codex app-server")
	}
	if _, ok := codexRPCResult(scanner, "1"); !ok {
		return nil, errors.New("Could not initialize Codex app-server")
	}
	if _, err := io.WriteString(input, read); err != nil {
		return nil, errors.New("Codex app-server quota request failed")
	}
	if result, ok := codexRPCResult(scanner, "2"); ok {
		return result, nil
	}
	return nil, errors.New("Codex app-server quota request failed")
}

func codexRPCResult(scanner *bufio.Scanner, id string) (json.RawMessage, bool) {
	for scanner.Scan() {
		var reply struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &reply) != nil {
			return nil, false
		}
		if reply.Method == "" && string(reply.ID) == id {
			return reply.Result, len(reply.Result) > 0 && string(reply.Result) != "null" &&
				(len(reply.Error) == 0 || string(reply.Error) == "null")
		}
	}
	return nil, false
}

type codexRateLimitsResponse struct {
	RateLimits *codexRateLimitSnapshot           `json:"rateLimits"`
	ByLimitID  map[string]codexRateLimitSnapshot `json:"rateLimitsByLimitId"`
	// These two stay raw, so a value of another shape is unknown and does
	// not fail the whole report.
	ResetCredits json.RawMessage `json:"rateLimitResetCredits"`
	UsageAllowed json.RawMessage `json:"ordinaryUsageAllowed"`
}

// resetCredits is the number of limit resets the account can use; nil when
// the answer gives no valid count.
func (r codexRateLimitsResponse) resetCredits() *int {
	var summary struct {
		Available *int `json:"availableCount"`
	}
	if json.Unmarshal(r.ResetCredits, &summary) != nil || summary.Available == nil || *summary.Available < 0 {
		return nil
	}
	return summary.Available
}

// usageAllowed is Codex's own word on ordinary plan usage; nil when the
// answer gives none.
func (r codexRateLimitsResponse) usageAllowed() *bool {
	var allowed *bool
	if json.Unmarshal(r.UsageAllowed, &allowed) != nil {
		return nil
	}
	return allowed
}

type codexRateLimitSnapshot struct {
	LimitID         string              `json:"limitId"`
	LimitName       string              `json:"limitName"`
	NormalModelSlug string              `json:"normalModelSlug"`
	Primary         *codexAppRateWindow `json:"primary"`
	Secondary       *codexAppRateWindow `json:"secondary"`
	// PlanType is the account's plan ("team", "plus"); nil when not sent.
	PlanType *string `json:"planType"`
}

// plan is the raw plan the answer names: the main limit's, else any
// bucket's, "" when none names one.
func (r codexRateLimitsResponse) plan() string {
	if r.RateLimits != nil && r.RateLimits.PlanType != nil && strings.TrimSpace(*r.RateLimits.PlanType) != "" {
		return strings.TrimSpace(*r.RateLimits.PlanType)
	}
	if b, ok := r.ByLimitID["codex"]; ok && b.PlanType != nil && strings.TrimSpace(*b.PlanType) != "" {
		return strings.TrimSpace(*b.PlanType)
	}
	for _, id := range slices.Sorted(maps.Keys(r.ByLimitID)) {
		if b := r.ByLimitID[id]; b.PlanType != nil && strings.TrimSpace(*b.PlanType) != "" {
			return strings.TrimSpace(*b.PlanType)
		}
	}
	return ""
}

type codexAppRateWindow struct {
	UsedPercent *float64 `json:"usedPercent"`
	Minutes     int64    `json:"windowDurationMins"`
	ResetsAt    int64    `json:"resetsAt"`
}

func (r codexRateLimitsResponse) windows(now time.Time) ([]Window, bool, string) {
	buckets := maps.Clone(r.ByLimitID)
	if buckets == nil {
		buckets = make(map[string]codexRateLimitSnapshot)
	}
	if legacy := r.RateLimits; legacy != nil {
		id := legacy.LimitID
		if id == "" {
			id = "codex"
		}
		bucket := buckets[id]
		if bucket.Primary == nil {
			bucket.Primary = legacy.Primary
		}
		if bucket.Secondary == nil {
			bucket.Secondary = legacy.Secondary
		}
		if bucket.NormalModelSlug == "" {
			bucket.NormalModelSlug = legacy.NormalModelSlug
		}
		buckets[id] = bucket
	}
	var windows []Window
	known := false
	reason := ReasonNotReported
	for _, id := range slices.Sorted(maps.Keys(buckets)) {
		bucket := buckets[id]

		for i, raw := range []*codexAppRateWindow{bucket.Primary, bucket.Secondary} {
			if raw == nil {
				continue
			}
			label := []string{"primary", "secondary"}[i]
			window, why := raw.window(now, label)
			if id != "codex" {
				window = codexNamedWindow(window, id, bucket.NormalModelSlug)
			}
			if why != "" {
				if reason == ReasonNotReported {
					reason = why
				}
				continue
			}
			windows = append(windows, window)
			known = true
		}
	}
	if known {
		reason = ""
	}
	return windows, known, reason
}

// Keep a safe identity for each bucket. Free-form names from the provider
// may contain account data and are never used for labels.
func codexNamedWindow(w Window, id, model string) Window {
	name := "Other Codex limit"
	if id == "codex_bengalfox" {
		name = "GPT-5.3-Codex-Spark"
		if model == "" {
			model = "gpt-5.3-codex-spark"
		}
	}
	id = CodexLimitID(id)
	if !safeCodexIdentifier(model) {
		model = ""
	}
	w.Label = name + windowLabelSeparator + w.Label
	w.LimitID, w.LimitModel = id, model
	return w
}

// CodexLimitID is the name of a limit that every reader uses. One that could
// carry something else than a name becomes a digest.
func CodexLimitID(id string) string {
	if safeCodexIdentifier(id) {
		return id
	}
	return "other-" + codexDigest(id)
}

func safeCodexIdentifier(value string) bool {
	if len(value) == 0 || len(value) > 64 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func (r codexAppRateWindow) window(now time.Time, label string) (Window, string) {
	w := Window{Label: label}
	if r.Minutes > 0 && r.Minutes <= maxWindowMinutes {
		w.Label = windowLabel(r.Minutes)
		w.Duration = time.Duration(r.Minutes) * time.Minute
	}
	if r.UsedPercent == nil || r.ResetsAt <= 0 {
		return w, ReasonMissing
	}
	if *r.UsedPercent < 0 || *r.UsedPercent > 100 {
		return w, ReasonOutOfRange
	}
	w.LeftPercent, w.ResetsAt = 100-*r.UsedPercent, time.Unix(r.ResetsAt, 0)
	return w.At(now), ""
}
