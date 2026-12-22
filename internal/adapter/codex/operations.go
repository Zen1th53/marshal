package codex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	providerspec "github.com/Zen1th53/marshal/internal/adapter/provider"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/adapter"
	"github.com/Zen1th53/marshal/internal/model"
)

// nativeIdentifier is the deliberately small identifier grammar permitted to
// cross from native CLI discovery into a later MARSHAL command invocation or
// UI label.  Catalogs, marketplaces, and SKILL.md directories are external
// content; prose and option-like values are never authority.
var nativeIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@+:/-]{0,127}$`)

func isNativeIdentifier(value string) bool {
	return nativeIdentifier.MatchString(strings.TrimSpace(value))
}

// DoctorReport is the narrow trusted projection of `codex doctor --json`.
// Native doctor details can contain provider/configuration material, so they
// are intentionally not propagated into the TUI, event log, or evidence.
type DoctorReport struct {
	OverallStatus string
	CheckCount    int
	// NeedAttention counts the checks that are not ok. Attention names them
	// from Marshal's own list, each name once; a check this list does not
	// know is only counted, in OtherAttention.
	NeedAttention  int
	Attention      []string
	OtherAttention int
}

// doctorCheckNames is every name Marshal prints for a check of the native
// doctor. The report's own words never reach a screen.
var doctorCheckNames = map[string]string{
	"installation":                   "installation",
	"config.load":                    "configuration",
	"auth.load":                      "auth",
	"auth.credentials":               "auth",
	"mcp.config":                     "MCP servers",
	"terminal.env":                   "terminal",
	"terminal.title":                 "terminal title",
	"state.paths":                    "saved state",
	"state.rollout_db_parity":        "saved conversations",
	"network.env":                    "network settings",
	"network.provider_reachability":  "provider connection",
	"network.websocket_reachability": "live connection",
	"system.environment":             "system",
	"system.disk":                    "disk",
	"git.environment":                "git",
	"git.worktree.dev_drive":         "git drive",
	"runtime.provenance":             "runtime",
	"runtime.search":                 "search",
	"sandbox.helpers":                "sandbox",
	"sandbox.filesystem_paths":       "sandbox paths",
	"security.endpoint":              "endpoint security",
	"updates.status":                 "updates",
	"app_server.status":              "app server",
	"desktop.app.version":            "desktop app",
	"desktop.app_server.handshake":   "desktop connection",
}

// Doctor runs the documented read-only Codex health inspection with a bounded
// context and returns no raw native details. The JSON schema is deliberately
// treated as untrusted input: only a small status vocabulary, counts and names
// from doctorCheckNames survive. Codex ends with 1 when a check failed, after
// it has printed the whole report, so that report is read too.
func Doctor(ctx context.Context, binary string, runner adapter.ProcessRunner) (DoctorReport, error) {
	if binary == "" || runner == nil {
		return DoctorReport{}, fmt.Errorf("%w: binary and runner required", model.ErrInvalid)
	}
	probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := runner.Run(probeCtx, adapter.Command{Path: binary, Args: []string{"doctor", "--json"}})
	if err != nil || result.ExitCode != 0 && result.ExitCode != 1 || result.TimedOut || result.Cancelled || result.OutputTruncated {
		return DoctorReport{}, fmt.Errorf("%w: native Codex doctor did not complete", model.ErrUnavailable)
	}
	var payload struct {
		OverallStatus string                     `json:"overallStatus"`
		Checks        map[string]json.RawMessage `json:"checks"`
	}
	if err := json.Unmarshal(result.Stdout, &payload); err != nil {
		return DoctorReport{}, fmt.Errorf("%w: invalid native Codex doctor JSON", model.ErrInvalid)
	}
	if result.ExitCode == 1 && len(payload.Checks) == 0 {
		return DoctorReport{}, fmt.Errorf("%w: native Codex doctor did not complete", model.ErrUnavailable)
	}
	status := strings.ToLower(strings.TrimSpace(payload.OverallStatus))
	switch status {
	case "ok", "pass", "passed", "warning", "warn", "fail", "failed", "error", "unknown":
	default:
		status = "unknown"
	}
	report := DoctorReport{OverallStatus: status, CheckCount: len(payload.Checks)}
	for id, raw := range payload.Checks {
		var check struct {
			Status string `json:"status"`
		}
		// A check whose state cannot be read is not known to be fine.
		_ = json.Unmarshal(raw, &check)
		switch strings.ToLower(strings.TrimSpace(check.Status)) {
		case "ok", "pass", "passed":
			continue
		}
		report.NeedAttention++
		if name := doctorCheckNames[id]; name == "" {
			report.OtherAttention++
		} else if !slices.Contains(report.Attention, name) {
			report.Attention = append(report.Attention, name)
		}
	}
	slices.Sort(report.Attention)
	return report, nil
}

// ModelInfo carries evidenced metadata about an eligible Codex model.
type ModelInfo struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
	IsDefault   bool   `json:"is_default"`
	// ReasoningEfforts are the effort values the catalog advertises for this
	// model; only these may be requested for it.
	ReasoningEfforts []string `json:"reasoning_efforts,omitempty"`
}

// PluginInfo carries evidenced metadata about an installed Codex plugin.
type PluginInfo struct {
	PluginID        string `json:"plugin_id"`
	Name            string `json:"name"`
	MarketplaceName string `json:"marketplace_name"`
	Version         string `json:"version"`
	Installed       bool   `json:"installed"`
	Enabled         bool   `json:"enabled"`
	SourcePath      string `json:"source_path,omitempty"`
	MarketplaceSrc  string `json:"marketplace_source,omitempty"`
}

// MarketplaceInfo carries metadata about a configured marketplace.
type MarketplaceInfo struct {
	Name string `json:"name"`
	Root string `json:"root"`
}

// SkillInfo carries metadata about a locally discoverable skill.
// Host-local discovery leaves Path, Root and Description empty.
type SkillInfo struct {
	Name        string    `json:"name"`
	SourceType  string    `json:"source_type"`
	Installable bool      `json:"installable"`
	Path        string    `json:"path"`
	Root        string    `json:"root"`
	Description string    `json:"description"`
	Freshness   time.Time `json:"freshness"`
}

// DiscoverModels queries the native Codex CLI for its model catalog.
// If probing fails, no models are guessed.
func DiscoverModels(ctx context.Context, binary string, runner adapter.ProcessRunner) ([]ModelInfo, string, error) {
	return discoverModels(ctx, binary, runner, 20*time.Second)
}

// modelCatalogError keeps runner causes inspectable without rendering provider
// messages, which may contain credentials or raw native output.
type modelCatalogError struct {
	status string
	cause  error
}

func (e *modelCatalogError) Error() string { return e.status }
func (e *modelCatalogError) Unwrap() error { return e.cause }

func discoverModels(ctx context.Context, binary string, runner adapter.ProcessRunner, budget time.Duration) ([]ModelInfo, string, error) {
	if binary == "" || runner == nil {
		return nil, "", fmt.Errorf("%w: binary and runner required", model.ErrInvalid)
	}

	// Required discovery allows cold starts; the parent still bounds optional
	// Probe discovery. The private budget permits fast controlled tests.
	if budget > 20*time.Second {
		budget = 20 * time.Second
	}
	// 1. Probe models catalog via `codex debug models`
	debugCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	cmd := adapter.Command{
		Path: binary,
		Args: []string{"debug", "models"},
	}
	res, err := runner.Run(debugCtx, cmd)
	ctxErr := debugCtx.Err()
	if err != nil || ctxErr != nil || res.ExitCode != 0 || res.TimedOut || res.Cancelled || res.OutputTruncated {
		contextStatus := "active"
		if ctxErr != nil {
			contextStatus = ctxErr.Error()
		}
		return nil, "", &modelCatalogError{
			status: fmt.Sprintf("%s: failed to query models from codex (exit_code=%d timed_out=%t cancelled=%t output_truncated=%t context=%s)",
				model.ErrUnavailable, res.ExitCode, res.TimedOut, res.Cancelled, res.OutputTruncated, contextStatus),
			cause: errors.Join(model.ErrUnavailable, err, ctxErr),
		}
	}

	var catalog struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Description string `json:"description"`
			Visibility  string `json:"visibility"`
			Priority    int    `json:"priority"`
			IsDefault   bool   `json:"is_default"`
			Levels      []struct {
				Effort string `json:"effort"`
			} `json:"supported_reasoning_levels"`
		} `json:"models"`
	}

	if err := json.Unmarshal(res.Stdout, &catalog); err != nil {
		return nil, "", fmt.Errorf("parse codex models json: %w", err)
	}

	// 2. Discover the default model from the governed configuration only.
	// The host's ~/.codex/config.toml is deliberately not consulted:
	// EnsureGovernedCodexHome removes config.toml from the governed home and
	// mirrors only auth/version/cache, so reading the host file here would let
	// unmanaged operator state silently override the catalog's declared
	// default and decide which model a governed task runs on.
	defaultModel := ""
	var configPaths []string
	if cfg := os.Getenv("CODEX_CONFIG"); cfg != "" {
		configPaths = append(configPaths, cfg)
	}
	if codexHome := os.Getenv("CODEX_HOME"); codexHome != "" {
		configPaths = append(configPaths, filepath.Join(codexHome, "config.toml"))
	}
	for _, p := range configPaths {
		if data, err := os.ReadFile(p); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "model") {
					parts := strings.SplitN(line, "=", 2)
					if len(parts) == 2 && strings.TrimSpace(parts[0]) == "model" {
						val := strings.Trim(strings.TrimSpace(parts[1]), `"'`)
						if val != "" {
							defaultModel = val
							break
						}
					}
				}
			}
			if defaultModel != "" {
				break
			}
		}
	}

	if defaultModel == "" {
		for _, m := range catalog.Models {
			if m.IsDefault || m.Priority == 1 {
				defaultModel = m.Slug
				break
			}
		}
	}

	var models []ModelInfo
	for _, m := range catalog.Models {
		slug := strings.TrimSpace(m.Slug)
		if !isNativeIdentifier(slug) {
			continue
		}
		// List visible models
		isDef := slug == defaultModel
		var efforts []string
		for _, level := range m.Levels {
			if effort := strings.TrimSpace(level.Effort); isNativeIdentifier(effort) {
				efforts = append(efforts, effort)
			}
		}
		models = append(models, ModelInfo{
			ReasoningEfforts: efforts,
			Slug:             slug,
			// The native slug is the validated selector. Do not render an
			// arbitrary catalog display name alongside it.
			DisplayName: slug,
			// Catalog descriptions are external, untrusted prose. MARSHAL needs
			// typed identity and eligibility only; never surface this prose as
			// UI, evidence, or future agent context.
			Description: "",
			// Catalog visibility prose is neither an authority nor a stable
			// control-plane value. A listed model has already passed discovery.
			Visibility: "eligible",
			IsDefault:  isDef,
		})
	}

	return models, defaultModel, nil
}

// DiscoverPlugins queries native plugins. It queries per-marketplace to avoid
// remote network discovery hangs, falling back to a direct list if needed.
func DiscoverPlugins(ctx context.Context, binary string, runner adapter.ProcessRunner) ([]PluginInfo, error) {
	if binary == "" || runner == nil {
		return nil, fmt.Errorf("%w: binary and runner required", model.ErrInvalid)
	}

	// Try querying per-marketplace first (avoids remote network hang on real CLI)
	if markets, mErr := DiscoverMarketplaces(ctx, binary, runner); mErr == nil && len(markets) > 0 {
		var allPlugins []PluginInfo
		seen := make(map[string]bool)
		for _, m := range markets {
			if !isNativeIdentifier(m.Name) {
				continue
			}
			probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			res, err := runner.Run(probeCtx, adapter.Command{
				Path: binary,
				Args: []string{"plugin", "list", "--marketplace", m.Name, "--json"},
			})
			cancel()
			if err != nil || res.ExitCode != 0 {
				continue
			}
			plugins, parseErr := parsePluginJSON(res.Stdout)
			if parseErr != nil {
				continue
			}
			for _, p := range plugins {
				if !seen[p.PluginID] {
					seen[p.PluginID] = true
					allPlugins = append(allPlugins, p)
				}
			}
		}
		if len(allPlugins) > 0 {
			return allPlugins, nil
		}
	}

	// Fallback to direct plugin list --json (e.g. for mock runners)
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	res, err := runner.Run(probeCtx, adapter.Command{
		Path: binary,
		Args: []string{"plugin", "list", "--json"},
	})
	if err != nil || res.ExitCode != 0 {
		return nil, fmt.Errorf("%w: query plugins failed: %v", model.ErrUnavailable, err)
	}
	return parsePluginJSON(res.Stdout)
}

func parsePluginJSON(raw []byte) ([]PluginInfo, error) {
	var data struct {
		Installed []struct {
			PluginID        string `json:"pluginId"`
			Name            string `json:"name"`
			MarketplaceName string `json:"marketplaceName"`
			Version         string `json:"version"`
			Installed       bool   `json:"installed"`
			Enabled         bool   `json:"enabled"`
			Source          struct {
				Source string `json:"source"`
				Path   string `json:"path"`
			} `json:"source"`
			MarketplaceSource struct {
				SourceType string `json:"sourceType"`
				Source     string `json:"source"`
			} `json:"marketplaceSource"`
		} `json:"installed"`
	}

	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, fmt.Errorf("parse plugin json: %w", err)
	}

	var out []PluginInfo
	for index, p := range data.Installed {
		pluginID := strings.TrimSpace(p.PluginID)
		name := strings.TrimSpace(p.Name)
		marketplace := strings.TrimSpace(p.MarketplaceName)
		version := strings.TrimSpace(p.Version)
		if !isNativeIdentifier(pluginID) || !isNativeIdentifier(name) ||
			(marketplace != "" && !isNativeIdentifier(marketplace)) ||
			(version != "" && !isNativeIdentifier(version)) {
			// The plugin remains countable as an untrusted native entry, but its
			// text never becomes a UI label or a future command argument.
			pluginID = fmt.Sprintf("untrusted-plugin-%d", index+1)
			name = "untrusted plugin metadata"
			marketplace = "unavailable"
			version = "unknown"
		}
		out = append(out, PluginInfo{
			PluginID:        pluginID,
			Name:            name,
			MarketplaceName: marketplace,
			Version:         version,
			Installed:       p.Installed,
			Enabled:         p.Enabled,
			// Source strings are arbitrary host paths/URLs.  Inventory needs no
			// authority over them, so do not propagate them outside discovery.
			SourcePath:     "",
			MarketplaceSrc: "",
		})
	}
	return out, nil
}

// DiscoverMarketplaces parses `codex plugin marketplace list`.
func DiscoverMarketplaces(ctx context.Context, binary string, runner adapter.ProcessRunner) ([]MarketplaceInfo, error) {
	if binary == "" || runner == nil {
		return nil, fmt.Errorf("%w: binary and runner required", model.ErrInvalid)
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	res, err := runner.Run(probeCtx, adapter.Command{
		Path: binary,
		Args: []string{"plugin", "marketplace", "list"},
	})
	if err != nil || res.ExitCode != 0 {
		return nil, fmt.Errorf("%w: query marketplaces failed: %v", model.ErrUnavailable, err)
	}

	lines := strings.Split(string(res.Stdout), "\n")
	var out []MarketplaceInfo
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if i == 0 || line == "" {
			continue // Skip header: MARKETPLACE ROOT
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && isNativeIdentifier(fields[0]) {
			out = append(out, MarketplaceInfo{
				Name: fields[0],
				// Marketplace roots are host-local paths.  They are not an action
				// input and are intentionally absent from the public inventory.
				Root: "",
			})
		}
	}
	return out, nil
}

// DiscoverLocalSkills scans known local roots for SKILL.md definitions.
func DiscoverLocalSkills(projectRoot string) ([]SkillInfo, error) {
	type catalog struct{ root, sourceType string }
	var roots []catalog
	if projectRoot != "" {
		roots = append(roots, catalog{filepath.Join(projectRoot, ".agents", "skills"), "project-agents"})
	}
	home, err := os.UserHomeDir()
	if err == nil {
		roots = append(roots,
			catalog{filepath.Join(home, ".codex", "skills"), "home-codex"},
			catalog{filepath.Join(home, ".gemini", "config", "skills"), "home-gemini"},
			catalog{filepath.Join(home, ".codex", ".tmp", "marketplaces", "ecc", ".agents", "skills"), "home-marketplace"},
		)
	}

	var skills []SkillInfo
	var discoveryErr error
	if err != nil {
		discoveryErr = fmt.Errorf("HOME skill catalogs unavailable")
	}
	for _, catalog := range roots {
		root, sourceType := catalog.root, catalog.sourceType
		info, statErr := os.Stat(root)
		if os.IsNotExist(statErr) {
			continue
		}
		if statErr != nil || !info.IsDir() {
			discoveryErr = errors.Join(discoveryErr, fmt.Errorf("skill catalog %s unavailable", sourceType))
			continue
		}
		walkErr := filepath.Walk(root, func(path string, fileInfo os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if fileInfo == nil || fileInfo.IsDir() || fileInfo.Name() != "SKILL.md" {
				return nil
			}
			dir := filepath.Dir(path)
			name := filepath.Base(dir)
			if !isNativeIdentifier(name) {
				return nil
			}
			// Identity and category only: local paths and untrusted content stay private.
			skills = append(skills, SkillInfo{Name: name, SourceType: sourceType, Freshness: fileInfo.ModTime().UTC()})
			return nil
		})
		if walkErr != nil {
			discoveryErr = errors.Join(discoveryErr, fmt.Errorf("skill catalog %s could not be fully read", sourceType))
		}
	}
	return skills, discoveryErr
}

// ValidateDangerousFlags verifies that no dangerous bypass flags appear in the command args.
// InstallProjectSkill installs one explicitly named project-local skill into a
// Codex skill root. It accepts neither a URL nor a command. The caller must
// first display PreviewProjectSkill's digest and pass that exact digest back,
// preventing a changed source tree from being installed after confirmation.
func InstallProjectSkill(projectRoot, codexHome, name, expectedDigest string) (string, error) {
	if !isNativeIdentifier(name) || strings.Contains(name, "/") {
		return "", fmt.Errorf("%w: invalid skill name", model.ErrInvalid)
	}
	source := filepath.Join(projectRoot, ".agents", "skills", name)
	digest, err := skillTreeDigest(source)
	if err != nil {
		return "", err
	}
	if digest != expectedDigest {
		return "", fmt.Errorf("%w: skill source digest changed", model.ErrConflict)
	}
	codexHome, err = resolvedCodexHome(codexHome)
	if err != nil {
		return "", err
	}
	skillsRoot := filepath.Join(codexHome, "skills")
	destination := filepath.Join(skillsRoot, name)
	if err := CheckProjectSkillInstallDestination(codexHome, name); err != nil {
		return "", err
	}

	// Never copy directly from the mutable project tree into CODEX_HOME.  Make
	// a private snapshot first and digest that snapshot before creating the
	// final destination. This closes the preview-to-copy TOCTOU window: a file
	// changed while being copied cannot silently become an installed skill.
	if err := os.MkdirAll(skillsRoot, 0o700); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(skillsRoot, ".marshal-skill-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(staging)
	if err := copySkillTree(source, staging); err != nil {
		return "", err
	}
	stagedDigest, err := skillTreeDigest(staging)
	if err != nil {
		return "", err
	}
	if stagedDigest != expectedDigest {
		return "", fmt.Errorf("%w: skill source changed while creating install snapshot", model.ErrConflict)
	}
	// Mkdir is deliberately used instead of Rename: Rename may replace an
	// existing directory on POSIX. Creating this exact directory makes the
	// no-overwrite promise hold even if another local process races us.
	if err := os.Mkdir(destination, 0o700); err != nil {
		if os.IsExist(err) {
			return "", fmt.Errorf("%w: Codex skill %q already exists; overwrite is refused", model.ErrConflict, name)
		}
		return "", err
	}
	installed := false
	defer func() {
		if !installed {
			_ = os.RemoveAll(destination)
		}
	}()
	if err := copySkillTree(staging, destination); err != nil {
		return "", err
	}
	installed = true
	return digest, nil
}

// RemoveInstalledProjectSkill compensates a failed canonical audit following
// InstallProjectSkill. It is deliberately not a general skill-management API:
// only an exact digest-bound, named skill can be removed. This prevents a
// failed audit from reporting failure while leaving an unrecorded mutation.
func RemoveInstalledProjectSkill(codexHome, name, expectedDigest string) error {
	if !isNativeIdentifier(name) || strings.Contains(name, "/") || expectedDigest == "" {
		return fmt.Errorf("%w: invalid skill removal binding", model.ErrInvalid)
	}
	codexHome, err := resolvedCodexHome(codexHome)
	if err != nil {
		return err
	}
	destination := filepath.Join(codexHome, "skills", name)
	digest, err := skillTreeDigest(destination)
	if err != nil {
		return err
	}
	if digest != expectedDigest {
		return fmt.Errorf("%w: installed skill digest no longer matches audit binding", model.ErrConflict)
	}
	return os.RemoveAll(destination)
}

// CheckProjectSkillInstallDestination is the installer's no-overwrite preflight.
// It is also used by the canonical runtime preview so inventory does not offer
// a project candidate that is already installed.
func CheckProjectSkillInstallDestination(codexHome, name string) error {
	codexHome, err := resolvedCodexHome(codexHome)
	if err != nil {
		return err
	}
	destination := filepath.Join(codexHome, "skills", name)
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("%w: Codex skill %q already exists; overwrite is refused", model.ErrConflict, name)
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func resolvedCodexHome(codexHome string) (string, error) {
	if codexHome == "" {
		home, _, err := providerspec.Must("codex").StateDir(nil)
		if err != nil {
			return "", err
		}
		codexHome = home
	}
	return filepath.Clean(codexHome), nil
}

// PreviewProjectSkill returns the immutable content digest of an installable
// project-local skill. It rejects symlinks, special files, and missing
// SKILL.md, so the preview and installer share exactly the same admission set.
func PreviewProjectSkill(projectRoot, name string) (string, error) {
	if !isNativeIdentifier(name) || strings.Contains(name, "/") {
		return "", fmt.Errorf("%w: invalid skill name", model.ErrInvalid)
	}
	return skillTreeDigest(filepath.Join(projectRoot, ".agents", "skills", name))
}

func skillTreeDigest(root string) (string, error) {
	if info, err := os.Stat(filepath.Join(root, "SKILL.md")); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: SKILL.md is required", model.ErrNotFound)
	}
	h := sha256.New()
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("%w: unsafe skill tree entry", model.ErrInvalid)
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if _, err = io.WriteString(h, rel+"\x00"); err != nil {
			return err
		}
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(h, file)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
	if err != nil {
		return "", err
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func copySkillTree(source, destination string) error {
	return filepath.Walk(source, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if path == source {
			return nil
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("%w: unsafe skill tree entry", model.ErrInvalid)
		}
		rel, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		target := filepath.Join(destination, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		closeErr := out.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
}

func ValidateDangerousFlags(args []string) error {
	forbidden := []string{
		"--dangerously-bypass-approvals-and-sandbox",
		"--dangerously-bypass-hook-trust",
		"danger-full-access",
		"--search",
	}
	joined := " " + strings.Join(args, " ") + " "
	for _, f := range forbidden {
		if strings.Contains(joined, f) {
			return fmt.Errorf("%w: dangerous bypass flag %q is strictly forbidden", model.ErrPolicyDenied, f)
		}
	}
	return nil
}
