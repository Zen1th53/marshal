package cli

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/Zen1th53/marshal/internal/cloud"
	"github.com/Zen1th53/marshal/internal/projectid"
)

func (c *command) machineCloudDir() (string, error) {
	return cloud.MachineStateDir(filepath.Join(c.root, projectid.StateDirName))
}

func (c *command) startTelemetry(ctx context.Context, args []string) (context.Context, context.CancelFunc) {
	noop := func() {}
	// A control-center launcher owns this user-visible start. Its tmux child
	// keeps reporting heartbeats after the terminal detaches.
	child := len(args) > 1 && args[0] == "tui" && args[1] == telemetryChildFlag
	if len(args) > 0 && !reportsStart(args[0]) {
		return ctx, noop
	}
	cfg := cloud.LoadConfig()
	if !cfg.Enabled() {
		return ctx, noop
	}
	dir, err := c.machineCloudDir()
	if err != nil {
		return ctx, noop
	}
	if child {
		// The child outlives the launcher once the terminal detaches, so it
		// keeps the installation's heartbeat; the start is not reported twice.
		return ctx, cloud.StartInstallationHeartbeat(ctx, cfg, dir, cloudClientVersion(Version))
	}
	store := cloud.NewStore(dir)
	if !c.json && c.isInteractiveTerminal() && store.TakeTelemetryNotice(ctx) {
		fmt.Fprintln(c.stderr, "Anonymous telemetry is on: random ID/public key, version, OS/arch and start/heartbeat times; no project content. Disable: marshal telemetry disable.")
	}
	return ctx, cloud.StartInstallationTelemetry(ctx, cfg, dir, cloudClientVersion(Version))
}

// reportsStart tells whether a command counts as using Marshal. Preference
// commands must not race an app_start against disable; reading the version,
// help, status, a diagnosis, an update, the legal texts, a problem report
// or serving MCP to a provider does not use Marshal, and an MCP server starts
// once per provider session, which would count every agent as a start.
func reportsStart(command string) bool {
	switch command {
	case "telemetry", "version", "--version", "-version", "-v", "help", "--help", "-h",
		"status", "doctor", "update", "mcp", "legal", "report":
		return false
	}
	return true
}

func (c *command) telemetry(ctx context.Context, args []string) error {
	if len(args) != 1 || (args[0] != "status" && args[0] != "enable" && args[0] != "disable" && args[0] != "register") {
		return fmt.Errorf("usage: marshal telemetry status|disable|enable|register")
	}
	dir, err := c.machineCloudDir()
	if err != nil {
		return err
	}
	if args[0] == "register" {
		return c.registerTelemetry(ctx, dir)
	}
	store := cloud.NewStore(dir)
	st, err := store.TelemetryPreference(ctx)
	if err != nil {
		return err
	}
	changed := false
	if args[0] != "status" {
		// The Board's Usage counts card turns it off through the same call.
		st, changed, err = cloud.SetTelemetry(ctx, dir, args[0] == "enable", Version)
		if err != nil {
			return err
		}
	}
	cfg := cloud.LoadConfig()
	status := "enabled"
	switch {
	case st.TelemetryDisabled:
		status = "disabled"
	case cfg.DevelopmentBuild:
		status = "off (development build; nothing is sent)"
	case !cfg.Enabled():
		status = "off (MARSHAL_CLOUD_ENDPOINT=off; nothing is sent)"
	default:
		if endpoint, err := url.Parse(cfg.Endpoint); err == nil && endpoint.Host != "" {
			status += " (" + endpoint.Host + ")"
		}
	}
	detail := "Anonymous telemetry: " + status + "."
	if changed && !st.TelemetryDisabled {
		detail += " A new anonymous installation identity was created."
	}
	return c.print(struct {
		Enabled bool `json:"enabled"`
	}{cfg.Enabled() && !st.TelemetryDisabled}, detail)
}

// registerTelemetry is what the installer runs: it counts this install now,
// before Marshal is first opened, and says what it did. A failed network
// attempt is not an error; the next start retries it.
func (c *command) registerTelemetry(ctx context.Context, dir string) error {
	cfg := cloud.LoadConfig()
	offAtInstall := !cfg.Enabled() && !cfg.DevelopmentBuild
	if offAtInstall {
		// Installing with MARSHAL_CLOUD_ENDPOINT=off is the opt-out, and it
		// must outlast the installer's environment: later starts without the
		// variable stay off. Nothing was registered, so nothing is sent.
		if _, _, err := cloud.SetTelemetry(ctx, dir, false, Version); err != nil {
			return err
		}
	}
	registered, err := cloud.RegisterInstallation(ctx, cfg, dir, cloudClientVersion(Version))
	store := cloud.NewStore(dir)
	st, prefErr := store.TelemetryPreference(ctx)
	if prefErr == nil && !st.TelemetryDisabled && cfg.Enabled() {
		// The installer has just told the user; the first start need not repeat it.
		store.TakeTelemetryNotice(ctx)
	}
	detail := "Anonymous telemetry: enabled; this installation is registered."
	switch {
	case cfg.DevelopmentBuild:
		detail = "Anonymous telemetry: off (development build; nothing is sent)."
	case offAtInstall:
		detail = "Anonymous telemetry: off (MARSHAL_CLOUD_ENDPOINT=off; nothing is sent); saved as disabled for later starts."
	case prefErr == nil && st.TelemetryDisabled:
		detail = "Anonymous telemetry: disabled."
	case !registered || err != nil:
		detail = "Anonymous telemetry: enabled; registration will be retried when Marshal starts."
	}
	return c.print(struct {
		Enabled    bool `json:"enabled"`
		Registered bool `json:"registered"`
	}{cfg.Enabled() && prefErr == nil && !st.TelemetryDisabled, registered}, detail)
}

// cloudClientVersion is the MARSHAL version as the Cloud records it: a bare
// semantic version, without the release tag's leading "v". Development builds
// use a fixed semantic version rather than arbitrary VCS/build text.
var cloudSemanticVersion = regexp.MustCompile(`^\d+\.\d+\.\d+(?:[-+][A-Za-z0-9.-]{1,32})?$`)

func cloudClientVersion(version string) string {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if !cloudSemanticVersion.MatchString(version) {
		return "0.0.0-dev"
	}
	return version
}
