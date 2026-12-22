package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/cloud"
)

func TestTelemetryCommandsPersistAcrossProjects(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv(cloud.EnvEndpoint, "off")
	run := func(root string, args ...string) string {
		t.Helper()
		var out, errout bytes.Buffer
		if code := Execute(context.Background(), root, args, nil, &out, &errout); code != 0 {
			t.Fatalf("%v: %d %s", args, code, errout.String())
		}
		return out.String()
	}
	first, second := t.TempDir(), t.TempDir()
	if out := run(first, "telemetry", "status"); !strings.Contains(out, "off (MARSHAL_CLOUD_ENDPOINT=off; nothing is sent)") {
		t.Fatal(out)
	}
	store := cloud.NewStore(filepath.Join(config, "marshal"))
	before, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	run(first, "telemetry", "disable")
	var status struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal([]byte(run(second, "--json", "telemetry", "status")), &status); err != nil || status.Enabled {
		t.Fatal("choice did not persist", err)
	}
	run(second, "telemetry", "disable")
	disabled, _ := store.Load()
	if disabled.InstallationID != before.InstallationID {
		t.Fatal("repeat disable changed identity")
	}
	run(second, "telemetry", "enable")
	after, _ := store.Load()
	if after.InstallationID == before.InstallationID || after.TelemetryDisabled {
		t.Fatal("enable did not replace opted-out identity")
	}
}

func TestTelemetryStatus(t *testing.T) {
	for _, tc := range []struct {
		name     string
		endpoint string
		disabled bool
		want     string
		enabled  bool
	}{
		{"endpoint off", "off", false, "Anonymous telemetry: off (MARSHAL_CLOUD_ENDPOINT=off; nothing is sent).\n", false},
		{"user disabled", "https://cloud.example.test/private", true, "Anonymous telemetry: disabled.\n", false},
		{"user disabled and endpoint off", "off", true, "Anonymous telemetry: disabled.\n", false},
		{"enabled", "https://user:secret@cloud.example.test:8443/private?token=secret#fragment", false, "Anonymous telemetry: enabled (cloud.example.test:8443).\n", true},
		// A test binary is a development build: the production default is off.
		{"default endpoint", "", false, "Anonymous telemetry: off (development build; nothing is sent).\n", false},
		{"production endpoint", "https://marshal.blackhat.uz", false, "Anonymous telemetry: off (development build; nothing is sent).\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", config)
			t.Setenv(cloud.EnvEndpoint, tc.endpoint)
			if _, _, err := cloud.NewStore(filepath.Join(config, "marshal")).SetTelemetryEnabled(t.Context(), !tc.disabled); err != nil {
				t.Fatal(err)
			}
			for _, jsonOutput := range []bool{false, true} {
				var out, errout bytes.Buffer
				args := []string{"telemetry", "status"}
				if jsonOutput {
					args = append([]string{"--json"}, args...)
				}
				if code := Execute(t.Context(), t.TempDir(), args, nil, &out, &errout); code != 0 {
					t.Fatalf("%v: exit %d: %s", args, code, errout.String())
				}
				if jsonOutput {
					var status struct {
						Enabled bool `json:"enabled"`
					}
					if err := json.Unmarshal(out.Bytes(), &status); err != nil {
						t.Fatal(err)
					}
					if status.Enabled != tc.enabled {
						t.Fatalf("enabled = %v, want %v", status.Enabled, tc.enabled)
					}
				} else if out.String() != tc.want {
					t.Fatalf("status = %q, want %q", out.String(), tc.want)
				}
			}
		})
	}
}

func TestTelemetryOfflineCommandDoesNotWait(t *testing.T) {
	for _, pending := range []bool{false, true} {
		config := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", config)
		t.Setenv(cloud.EnvEndpoint, "http://127.0.0.1:1")
		if pending {
			// An opt-out waiting for an unreachable Cloud is retried within
			// the start's own budget, not at the command's expense.
			store := cloud.NewStore(filepath.Join(config, "marshal"))
			st, err := store.TelemetryPreference(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			st.TelemetryDisabled, st.TelemetryOptOutPending = true, true
			st.RegisteredInstallationID, st.RegisteredEndpoint = st.InstallationID, "http://127.0.0.1:1"
			if err := store.Save(st); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		c := command{}
		_, stop := c.startTelemetry(context.Background(), []string{"tasks"})
		stop()
		if time.Since(start) > time.Second {
			t.Fatalf("offline telemetry delayed command (pending opt-out %v)", pending)
		}
	}
}

func TestShortCommandSendsInstallationStartBeforeExit(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if _, _, err := cloud.NewStore(filepath.Join(config, "marshal")).SetTelemetryEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	var events atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/telemetry/events" {
			var batch []struct {
				Kind string `json:"kind"`
			}
			if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
				t.Error(err)
			}
			for _, e := range batch {
				if e.Kind == "app_start" {
					events.Add(1)
				}
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	t.Setenv(cloud.EnvEndpoint, server.URL)
	// A one-shot project command: the start is sent before startTelemetry
	// returns, so it is not lost when the command exits at once.
	c := command{}
	_, stop := c.startTelemetry(context.Background(), []string{"tasks"})
	stop()
	if got := events.Load(); got != 1 {
		t.Fatalf("app_start events before command exit = %d, want 1", got)
	}
}

// Reading the version, help, status, a diagnosis, an update, the legal texts
// or serving MCP to a provider is not a use of Marshal: none of them registers
// or reports a start, and each still gets the mode for authorization.
func TestInformationalCommandsReportNoStart(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	t.Setenv(cloud.EnvEndpoint, server.URL)
	for _, args := range [][]string{
		{"version"}, {"--version"}, {"-version"}, {"-v"}, {"help"}, {"--help"}, {"-h"},
		{"status"}, {"doctor"}, {"update"}, {"mcp", "serve"}, {"legal"}, {"telemetry", "status"},
	} {
		c := command{}
		_, stop := c.startTelemetry(context.Background(), args)
		stop()
		if got := requests.Load(); got != 0 {
			t.Fatalf("%v contacted the Cloud %d times", args, got)
		}
	}
}

// Installing with MARSHAL_CLOUD_ENDPOINT=off is the opt-out: a later start
// without the variable must stay off and send nothing.
func TestTelemetryRegisterWithEndpointOffPersistsOptOut(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv(cloud.EnvEndpoint, "off")
	var out, errout bytes.Buffer
	if code := Execute(t.Context(), t.TempDir(), []string{"telemetry", "register"}, nil, &out, &errout); code != 0 {
		t.Fatalf("register: %s", errout.String())
	}
	st, err := cloud.NewStore(filepath.Join(config, "marshal")).Load()
	if err != nil || !st.TelemetryDisabled {
		t.Fatalf("install-time opt-out not saved: disabled=%v err=%v", st.TelemetryDisabled, err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	t.Setenv(cloud.EnvEndpoint, server.URL)
	c := command{}
	_, stop := c.startTelemetry(context.Background(), []string{"tasks"})
	stop()
	if got := requests.Load(); got != 0 {
		t.Fatalf("a start after an opted-out install contacted the Cloud %d times", got)
	}
}

func TestHostOfATerminalReportsNoSecondStart(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if _, _, err := cloud.NewStore(filepath.Join(config, "marshal")).SetTelemetryEnabled(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv(cloud.EnvEndpoint, server.URL)
	reopened := command{reopened: true}
	_, stop := reopened.startTelemetry(t.Context(), []string{"tui"})
	stop()
	t.Setenv(app.HostStartedByClientEnv, "1")
	host := command{}
	_, stop = host.startTelemetry(t.Context(), []string{"serve"})
	stop()
	if got := requests.Load(); got != 0 {
		t.Fatalf("%d startup requests beside the terminal's own", got)
	}
}

func TestTelemetryHelpDoesNotCreateIdentity(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv(cloud.EnvEndpoint, "http://127.0.0.1:1")
	for _, args := range [][]string{{"telemetry", "--help"}} {
		var out, errout bytes.Buffer
		if Execute(context.Background(), t.TempDir(), args, nil, &out, &errout) != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Fatalf("help failed %v: %s", args, errout.String())
		}
	}
	if _, err := cloud.NewStore(filepath.Join(config, "marshal")).Load(); err == nil {
		t.Fatal("help created an identity")
	}
}

func TestCloudClientVersionNeverSendsBuildText(t *testing.T) {
	for _, v := range []string{"dev", "dev-deadbeef-dirty", "/home/private/repo", "1.0.0 extra"} {
		if got := cloudClientVersion(v); got != "0.0.0-dev" {
			t.Fatalf("build version %q sent as %q", v, got)
		}
	}
}

func TestTelemetryRegisterCountsTheInstall(t *testing.T) {
	var registrations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/installations/register" {
			registrations.Add(1)
		}
		io.WriteString(w, `{}`)
	}))
	defer server.Close()
	for _, tc := range []struct {
		name, endpoint string
		disabled       bool
		want           string
		registered     int32
	}{
		{"registers", server.URL, false, "Anonymous telemetry: enabled; this installation is registered.\n", 1},
		{"unreachable", "http://127.0.0.1:1", false, "Anonymous telemetry: enabled; registration will be retried when Marshal starts.\n", 0},
		{"disabled", server.URL, true, "Anonymous telemetry: disabled.\n", 0},
		{"endpoint off", "off", false, "Anonymous telemetry: off (MARSHAL_CLOUD_ENDPOINT=off; nothing is sent); saved as disabled for later starts.\n", 0},
		{"development build default", "", false, "Anonymous telemetry: off (development build; nothing is sent).\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registrations.Store(0)
			config := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", config)
			t.Setenv(cloud.EnvEndpoint, tc.endpoint)
			if _, _, err := cloud.NewStore(filepath.Join(config, "marshal")).SetTelemetryEnabled(t.Context(), !tc.disabled); err != nil {
				t.Fatal(err)
			}
			var out, errout bytes.Buffer
			if code := Execute(t.Context(), t.TempDir(), []string{"telemetry", "register"}, nil, &out, &errout); code != 0 {
				t.Fatalf("exit %d: %s", code, errout.String())
			}
			if out.String() != tc.want {
				t.Fatalf("output = %q, want %q", out.String(), tc.want)
			}
			if got := registrations.Load(); got != tc.registered {
				t.Fatalf("registrations = %d, want %d", got, tc.registered)
			}
		})
	}
}
