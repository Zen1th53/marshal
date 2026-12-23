package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Zen1th53/marshal/internal/api"
	"github.com/Zen1th53/marshal/internal/app"
	"github.com/Zen1th53/marshal/internal/model"
	"github.com/Zen1th53/marshal/internal/processgroup"
	"github.com/Zen1th53/marshal/internal/project"
	"github.com/Zen1th53/marshal/internal/store"
	"github.com/Zen1th53/marshal/internal/update"
	"github.com/Zen1th53/marshal/internal/workerenv"
	"github.com/Zen1th53/marshal/internal/workerlaunch"
)

// hostWire is the operator protocol this program speaks.
const hostWire = 1

var (
	// errNewerHost means a newer Marshal runs the project. It is never
	// stopped or replaced by an older one.
	errNewerHost = errors.New("a newer Marshal is running this project")
	// errHostRefused means the host does not accept this account's credential.
	errHostRefused = errors.New("the Marshal running this project did not accept this terminal's credential")
	// errHostSilent means another process owns the project and does not answer.
	errHostSilent = errors.New("another Marshal is running this project but does not answer")
	// errHostIsWindow means that a window of an earlier version owns the
	// project; it is no background Marshal.
	errHostIsWindow = errors.New("the project's TUI owns its lifecycle")
)

// hostRequest is what the opening terminal asks of the host.
type hostRequest struct {
	Version string
	Schema  int
	// Homes are the provider folders a host started by this request uses. A
	// host that already runs keeps its own; the owner decides about a change.
	Homes workerenv.ProviderHomes
	// NewConversation: a host started by this request does not go on with the
	// saved conversation, because another program may still be in it.
	NewConversation bool
}

func currentHostRequest() hostRequest {
	return hostRequest{Version: Version, Schema: store.LatestSchemaVersion, Homes: workerenv.ReadProviderHomes(os.Getenv)}
}

// hostAttachment describes the host that answered.
type hostAttachment struct {
	PID     int    // zero when the host did not publish it
	Started bool   // this request started the host
	Version string // empty for a host from before 1.1.0 that did not say it
	Older   bool   // the host is known to be older than this program
	// ByHand: no terminal started that host, so it does not end by itself.
	ByHand bool
	// OlderState: that host keeps the project in an earlier format.
	OlderState bool
	Ending     bool // the host finishes its work and ends
	// Edition is set when the host is of the other edition than this program.
	Edition string
	// NotReached names settings of this terminal's environment that the host
	// was not started with.
	NotReached string
}

// hostProgram records which Marshal started a host. The process identity ties
// it to one process, so a reused process number is never mistaken for it.
type hostProgram struct {
	Version string                 `json:"version"`
	Schema  int                    `json:"schema"`
	Process processgroup.Reference `json:"process"`
	// Settings holds a digest of each hostSettingsEnv variable the host was
	// started with; nil in a record that does not tell.
	Settings map[string]string `json:"settings,omitempty"`
}

// hostSettingsEnv names the environment settings that work in the host, not in
// the terminal. A host keeps those it was started with.
var hostSettingsEnv = []string{
	"MARSHAL_CLOUD_ENDPOINT", "MARSHAL_CODEX_TRUST_PROFILE", "MARSHAL_NO_USAGE_PROBES",
	"MARSHAL_OPENCODE_DB", "MARSHAL_OPENCODE_MODEL", "MARSHAL_PROVIDER_PATH_ONLY",
	"MARSHAL_ROLE_TURN_TIMEOUT",
}

func readHostSettings() map[string]string {
	settings := map[string]string{}
	for _, name := range hostSettingsEnv {
		sum := sha256.Sum256([]byte(os.Getenv(name)))
		settings[name] = hex.EncodeToString(sum[:])
	}
	return settings
}

// notReached names what is set here and differs from what the host has.
func notReached(host map[string]string) string {
	var names []string
	for name, digest := range readHostSettings() {
		if had, told := host[name]; told && had != digest && os.Getenv(name) != "" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

// hostRestartedEnv tells a host that it replaced its own program.
const hostRestartedEnv = "MARSHAL_HOST_RESTARTED"

// renewHostProgram corrects the record of a host that replaced its own
// program: the program file can be a newer one by then.
func renewHostProgram(root string) {
	if os.Getenv(hostRestartedEnv) == "" {
		return
	}
	_ = os.Unsetenv(hostRestartedEnv)
	layout, err := project.Discover(root)
	if err != nil {
		return
	}
	if program, recorded := runningHostProgram(layout, os.Getpid()); recorded {
		program.Version, program.Schema = Version, store.LatestSchemaVersion
		_ = writeHostProgram(hostProgramPath(layout, os.Getpid()), program)
	}
}

func hostProgramPath(layout project.Layout, pid int) string {
	return filepath.Join(layout.RuntimeDir, "runtime", fmt.Sprintf("host-%d.json", pid))
}

// recordHostProgram is called by the terminal that started the host, before
// the host answers anyone. Records of hosts that ended are removed.
func recordHostProgram(layout project.Layout, program hostProgram) error {
	path := hostProgramPath(layout, program.Process.PID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	old, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "host-*.json"))
	for _, name := range old {
		if previous, err := loadHostProgram(name); err == nil {
			if running, err := processgroup.RunningReference(previous.Process); err != nil || running {
				continue
			}
		}
		_ = os.Remove(name)
	}
	return writeHostProgram(path, program)
}

func writeHostProgram(path string, program hostProgram) error {
	data, err := json.Marshal(program)
	if err != nil {
		return err
	}
	temp := path + ".new"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func loadHostProgram(path string) (hostProgram, error) {
	var program hostProgram
	data, err := os.ReadFile(path)
	if err != nil {
		return program, err
	}
	err = json.Unmarshal(data, &program)
	return program, err
}

// runningHostPID is the process number the host published before it listened.
func runningHostPID(layout project.Layout) int {
	data, err := os.ReadFile(layout.PID)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func runningHostProgram(layout project.Layout, pid int) (hostProgram, bool) {
	program, err := loadHostProgram(hostProgramPath(layout, pid))
	if err != nil || program.Process.PID != pid {
		return hostProgram{}, false
	}
	running, err := processgroup.RunningReference(program.Process)
	return program, err == nil && running
}

// findHost asks the project's host who it is. It starts, stops and changes
// nothing. api.ErrRuntimeNotRunning means that no host answered.
func findHost(ctx context.Context, client *api.Client, layout project.Layout, request hostRequest) (hostAttachment, error) {
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	reply, err := client.OperatorVersion(probe)
	if err != nil {
		return hostAttachment{}, err
	}
	if reply.Version == api.OperatorBoardOnlyVersion {
		return hostAttachment{}, fmt.Errorf("%w. Use `marshal board` for a fresh Web Board link", errHostIsWindow)
	}
	if wire, err := strconv.Atoi(strings.TrimPrefix(reply.Version, "v")); err != nil || wire < hostWire || reply.ProjectID == "" {
		return hostAttachment{}, fmt.Errorf("incompatible serve endpoint")
	} else if wire > hostWire {
		return hostAttachment{}, newerHost("", request.Version)
	}
	found := hostAttachment{PID: runningHostPID(layout), Ending: reply.Draining}
	if reply.Edition != api.Edition() {
		found.Edition = reply.Edition
	}
	program, recorded := runningHostProgram(layout, found.PID)
	if !recorded {
		// Nobody recorded a host that was started by hand; it says it itself.
		found.ByHand = true
		program = hostProgram{Version: reply.Build, Schema: reply.StateFormat}
	}
	found.NotReached = notReached(program.Settings)
	if program.Version == "" && program.Schema == 0 {
		found.Older = true // only a version before 1.1.0 does not say it
	} else {
		if program.Schema > request.Schema || update.Newer(request.Version, program.Version) {
			return hostAttachment{}, newerHost(program.Version, request.Version)
		}
		found.Version = program.Version
		found.OlderState = program.Schema < request.Schema
		found.Older = found.OlderState || update.Newer(program.Version, request.Version)
	}
	// Reading the provider homes needs the owner's credential and changes
	// nothing. A host that does not offer them is an older one.
	_, err = client.OperatorProviderHomes(probe)
	switch {
	case errors.Is(err, api.ErrRuntimeNotRunning):
		return hostAttachment{}, err
	case errors.Is(err, model.ErrPolicyDenied) && !strings.Contains(err.Error(), workerlaunch.ExclusionUnavailable):
		// A host without proven worker exclusion refuses every change but can
		// still be watched, so only a wrong credential ends the attempt.
		return hostAttachment{}, fmt.Errorf("%w. It was left running. Open Marshal from the account and home folder that started it", errHostRefused)
	}
	return found, nil
}

func newerHost(host, own string) error {
	if host != "" {
		host = " (" + host + ")"
	}
	return fmt.Errorf("%w%s; this program is %s. It was left running and nothing was changed. Run `marshal update install`, then open the project again", errNewerHost, host, own)
}

// centreInstanceEnv names a window of an earlier version. A terminal opened from
// inside one still has it.
const centreInstanceEnv = "MARSHAL_TUI_INSTANCE"

// hostLaunchOnlyEnv names what belongs to the terminal that starts the host.
// The host outlives that terminal. With its tmux variables a program under
// the host could reach the owner's panes, with the markers of a Claude
// Code session a provider would act as that session's child, and with those of
// a service manager it would answer for that service.
var hostLaunchOnlyEnv = []string{
	centreInstanceEnv,
	"TMUX", "TMUX_PANE",
	"CLAUDECODE", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ID",
	"CLAUDE_CODE_SESSION_ATTENDED", "CLAUDE_CODE_CHILD_NOTES_DIR",
	"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_BRIDGE_SESSION_ID", "CLAUDE_PID",
	"INVOCATION_ID", "JOURNAL_STREAM", "NOTIFY_SOCKET", "XPC_SERVICE_NAME",
	"PWD", "OLDPWD",
}

// hostEnvironment is the environment of a host started for root. The folder
// the terminal was opened in may be deleted while the host runs, so the host
// knows only the project's own. Of the tmux server around the terminal the
// host learns only the socket's path, which it denies to its workers. The host
// also learns that a terminal started it, so it ends when nobody needs it.
func hostEnvironment(environ []string, root string, homes workerenv.ProviderHomes) []string {
	drop := make(map[string]bool, len(hostLaunchOnlyEnv))
	for _, name := range hostLaunchOnlyEnv {
		drop[name] = true
	}
	env := make([]string, 0, len(environ)+3)
	deniedSocket := ""
	for _, entry := range environ {
		name, value, _ := strings.Cut(entry, "=")
		if name == "TMUX" {
			if socket, _, ok := strings.Cut(value, ","); ok && filepath.IsAbs(socket) {
				deniedSocket = socket
			}
		}
		if !drop[name] {
			env = append(env, entry)
		}
	}
	if deniedSocket != "" {
		env = slices.DeleteFunc(env, func(entry string) bool {
			return strings.HasPrefix(entry, workerlaunch.DeniedTmuxSocketEnv+"=")
		})
		env = append(env, workerlaunch.DeniedTmuxSocketEnv+"="+deniedSocket)
	}
	return append(homes.Apply(env), "PWD="+root, app.HostStartedByClientEnv+"=1")
}
